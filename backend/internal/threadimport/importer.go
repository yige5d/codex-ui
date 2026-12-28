// Package threadimport 把外部 Codex Thread 导入为 CodexUI 侧栏对话（ADR 0008）。
//
// 导入是一次性快照：读取协议里的 Thread 列表与历史、物化 claude 格式转录、
// 写映射文件与 conversations.json 记录；之后按普通对话对待，不持续镜像外部变化。
package threadimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"codexui/backend/internal/atomicfile"
	"codexui/backend/internal/codex"
	"codexui/backend/internal/conversation"
	"codexui/backend/internal/history"
	"codexui/backend/internal/settings"
)

// Client 是导入器需要的 Codex 协议面；*codex.Service 实现它。
type Client interface {
	ListThreads(ctx context.Context, archived bool) ([]codex.ThreadSummary, error)
	ListThreadTurns(ctx context.Context, threadID string) ([]codex.ThreadTurn, error)
	ListThreadItems(ctx context.Context, threadID string) ([]codex.ThreadItemEntry, error)
	ThreadExists(ctx context.Context, threadID string) (bool, error)
}

// Options 是 Importer 的依赖。
type Options struct {
	// Home 是 CODEX_HOME（映射文件落在 <Home>/codexui/threads/<id>.json）。
	Home          string
	HistoryDir    string
	Conversations *conversation.Store
	Client        Client
	// AuthorizedCwd 回答这条 Thread 的 cwd 是否在授权目录内；nil 表示一律不导入。
	AuthorizedCwd func(cwd string) bool
	// Settings 用于判断 Thread 的 modelProvider 在 CodexUI 里是否有对应提供商；
	// 没有对应项时导入记录标为 NativeProvider（沿用 Codex 原生配置）。
	Settings *settings.Store
	// IsLive 回答某个对话此刻是否有存活进程。存活会话不参与「缺失」判定：
	// thread/list 只列 state DB 索引里的 Thread，新建会话在首轮结束/索引前不会出现；
	// 另外即便 list 缺席，ThreadExists（thread/read）也会再确认一次。
	IsLive func(conversationID string) bool
	Log    *log.Logger
	Now    func() time.Time
}

// Result 汇总一次扫描的结果。
type Result struct {
	Imported       []string
	MarkedMissing  []string
	ClearedMissing []string
	Skipped        bool
}

// Importer 串行执行扫描（同一时刻只有一次扫描在跑）。
type Importer struct {
	opts Options
	mu   sync.Mutex
	// failed 记录每个 Thread/扫描阶段最近一次错误，只有错误变化时才写日志：
	// 坏 Thread 会每轮扫描都失败，不抑制的话日志会反复刷同一条。
	failed map[string]string
}

// New 构造 Importer。
func New(opts Options) *Importer {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Importer{opts: opts, failed: make(map[string]string)}
}

type mappingEntry struct {
	ThreadID string `json:"thread_id"`
	Cwd      string `json:"cwd"`
}

// Scan 同步执行一次导入扫描与缺失检测。已有扫描在跑时返回 Result{Skipped:true}。
func (i *Importer) Scan(ctx context.Context) (Result, error) {
	if !i.mu.TryLock() {
		return Result{Skipped: true}, nil
	}
	defer i.mu.Unlock()
	var res Result
	if i.opts.Conversations == nil || i.opts.Client == nil {
		return res, errors.New("threadimport: 缺少 Conversations 或 Client")
	}
	if strings.TrimSpace(i.opts.Home) == "" || strings.TrimSpace(i.opts.HistoryDir) == "" {
		return res, errors.New("threadimport: 缺少 CODEX_HOME 或 HistoryDir")
	}

	mappings, err := i.readMappings()
	if err != nil {
		i.logOnce("scan", err)
		return res, err
	}
	ownedThreads := make(map[string]bool, len(mappings)*2)
	reverse := make(map[string]string, len(mappings))
	for convID, threadID := range mappings {
		ownedThreads[convID] = true
		if strings.TrimSpace(threadID) != "" {
			ownedThreads[threadID] = true
			reverse[threadID] = convID
		}
	}
	seenConv := make(map[string]bool)
	for _, rec := range i.opts.Conversations.List() {
		seenConv[rec.ID] = true
	}

	active, err := i.opts.Client.ListThreads(ctx, false)
	if err != nil {
		i.logOnce("scan", err)
		return res, err
	}
	archivedList, err := i.opts.Client.ListThreads(ctx, true)
	if err != nil {
		i.logOnce("scan", err)
		return res, err
	}
	all := make([]codex.ThreadSummary, 0, len(active)+len(archivedList))
	all = append(all, active...)
	all = append(all, archivedList...)
	// 同一 id 理论上不会跨两页重复；去重防御坏后端。
	seenThread := make(map[string]bool, len(all))
	unique := all[:0]
	for _, t := range all {
		if t.ID == "" || seenThread[t.ID] {
			continue
		}
		seenThread[t.ID] = true
		unique = append(unique, t)
	}
	all = unique

	// 缺失检测：所有 listed（未归档 + 归档）里的 id 都算存在。
	present := make(map[string]bool, len(all))
	for _, t := range all {
		present[t.ID] = true
	}
	for convID, threadID := range mappings {
		threadID = strings.TrimSpace(threadID)
		if threadID == "" {
			continue
		}
		rec, ok := i.opts.Conversations.Get(convID)
		if !ok || rec.Deleted || rec.SupersededBy != "" {
			continue
		}
		missing := !present[threadID]
		if missing && i.opts.IsLive != nil && i.opts.IsLive(convID) {
			missing = false
		}
		if missing {
			// thread/list 只覆盖 state DB 已索引的 Thread：新建/运行中的会话可能暂时
			// 不在里面。标缺失前必须用 thread/read 再确认；不能确认（连接错误等）就
			// 保持原状，绝不把一个活会话误标成永久缺失。
			exists, err := i.opts.Client.ThreadExists(ctx, threadID)
			if err != nil {
				i.logOnce("missing:"+convID, err)
				continue
			}
			if exists {
				missing = false
			}
		}
		if rec.ThreadMissing == missing {
			continue
		}
		changed, err := i.opts.Conversations.SetThreadMissing(convID, missing)
		if err != nil {
			i.logOnce("missing:"+convID, err)
			continue
		}
		if changed {
			if missing {
				res.MarkedMissing = append(res.MarkedMissing, convID)
			} else {
				res.ClearedMissing = append(res.ClearedMissing, convID)
			}
		}
	}

	// 筛候选：按协议顺序；先筛出全部候选，用于解析 forkedFromId。
	candidates := make([]codex.ThreadSummary, 0, len(all))
	candidateSet := make(map[string]bool)
	for _, t := range all {
		if !i.eligible(t) || ownedThreads[t.ID] || seenConv[t.ID] {
			continue
		}
		if history.TranscriptExists(i.opts.HistoryDir, t.ID) {
			continue
		}
		candidates = append(candidates, t)
		candidateSet[t.ID] = true
	}
	var cfg settings.Settings
	if i.opts.Settings != nil {
		cfg = i.opts.Settings.Get()
	}
	for _, t := range candidates {
		ok, err := i.importThread(ctx, t, cfg, reverse, candidateSet)
		if err != nil {
			i.logOnce(t.ID, err)
			continue
		}
		if ok {
			delete(i.failed, t.ID)
			res.Imported = append(res.Imported, t.ID)
		}
	}
	return res, nil
}

func (i *Importer) eligible(t codex.ThreadSummary) bool {
	if t.Ephemeral || strings.TrimSpace(t.ParentThreadID) != "" {
		return false
	}
	if !history.ValidSessionID(t.ID) {
		return false
	}
	switch t.SourceKind() {
	case "cli", "vscode", "appServer":
	default:
		return false
	}
	cwd := strings.TrimSpace(t.Cwd)
	if cwd == "" || !filepath.IsAbs(cwd) {
		return false
	}
	if i.opts.AuthorizedCwd == nil || !i.opts.AuthorizedCwd(cwd) {
		return false
	}
	return true
}

// importThread 导入单条 Thread。返回 ok=false 表示「跳过」（例如没有用户消息），
// 不是错误；错误会由调用方只记一次日志并在下一次扫描重试。
func (i *Importer) importThread(ctx context.Context, t codex.ThreadSummary, cfg settings.Settings,
	reverse map[string]string, candidateSet map[string]bool) (bool, error) {
	turns, err := i.opts.Client.ListThreadTurns(ctx, t.ID)
	if err != nil {
		return false, fmt.Errorf("读取 turns 失败: %w", err)
	}
	items, err := i.opts.Client.ListThreadItems(ctx, t.ID)
	if err != nil {
		return false, fmt.Errorf("读取 items 失败: %w", err)
	}
	conv, err := ConvertThread(t, turns, items)
	if err != nil {
		return false, err
	}
	if !conv.HasUserMessage || len(conv.Bytes) == 0 {
		return false, nil
	}

	meta := ReadRolloutMeta(t.Path)
	model := strings.TrimSpace(t.Model)
	effort := strings.TrimSpace(t.ReasoningEffort)
	providerID := strings.TrimSpace(t.ModelProvider)
	if model == "" {
		model = meta.Model
	}
	if effort == "" {
		effort = meta.Effort
	}
	if providerID == "" {
		providerID = meta.ModelProvider
	}
	provider := ""
	native := true
	if model != "" && providerID != "" {
		if _, ok := cfg.Provider(providerID); ok {
			provider = providerID
			native = false
		}
	}
	if native {
		provider = ""
	}
	permission := meta.PermissionMode()

	created := conv.CreatedAt
	if t.CreatedAt > 0 {
		threadCreated := time.Unix(t.CreatedAt, 0).UTC()
		if created.IsZero() || threadCreated.Before(created) {
			created = threadCreated
		}
	}
	if created.IsZero() {
		created = i.opts.Now()
	}
	lastActive := created
	title := strings.TrimSpace(t.Name)
	titleSource := ""
	if title != "" {
		titleSource = conversation.TitleSourceUser
	}
	forked := ""
	if parent := strings.TrimSpace(t.ForkedFromID); parent != "" {
		switch {
		case reverse[parent] != "":
			forked = reverse[parent]
		default:
			if _, ok := i.opts.Conversations.Get(parent); ok {
				forked = parent
			} else if candidateSet[parent] {
				forked = parent
			}
		}
	}

	transcriptPath := filepath.Join(i.opts.HistoryDir, slugify(t.Cwd), t.ID+".jsonl")
	if err := atomicfile.Write(transcriptPath, conv.Bytes, atomicfile.Options{
		MkdirPerm: 0o700, Perm: 0o600, Prefix: ".thread-import-",
	}); err != nil {
		return false, fmt.Errorf("写转录失败: %w", err)
	}
	mapPath := filepath.Join(i.opts.Home, "codexui", "threads", t.ID+".json")
	if err := atomicfile.WriteJSON(mapPath, mappingEntry{ThreadID: t.ID, Cwd: t.Cwd}, atomicfile.Options{
		MkdirPerm: 0o700, Perm: 0o600, Prefix: ".thread-",
	}); err != nil {
		_ = os.Remove(transcriptPath)
		return false, fmt.Errorf("写映射失败: %w", err)
	}
	rec := conversation.Record{
		ID:             t.ID,
		Cwd:            t.Cwd,
		Title:          title,
		TitleSource:    titleSource,
		Archived:       t.Archived,
		CreatedAt:      created,
		LastActive:     lastActive,
		LastMessageAt:  conv.LastMessageAt,
		Provider:       provider,
		Model:          model,
		Effort:         effort,
		NativeProvider: native,
		PermissionMode: permission,
		Mode:           "standard",
		ForkedFrom:     forked,
	}
	inserted, err := i.opts.Conversations.InsertIfAbsent(rec)
	if err != nil {
		_ = os.Remove(mapPath)
		_ = os.Remove(transcriptPath)
		return false, fmt.Errorf("写对话记录失败: %w", err)
	}
	if !inserted {
		// 扫描期间被用户删除/创建了同 id 记录（例如墓碑），清理刚写的文件。
		_ = os.Remove(mapPath)
		_ = os.Remove(transcriptPath)
		return false, nil
	}
	return true, nil
}

func (i *Importer) readMappings() (map[string]string, error) {
	out := map[string]string{}
	dir := filepath.Join(i.opts.Home, "codexui", "threads")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取线程映射目录失败: %w", err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			i.logOnce("mapping:"+name, err)
			continue
		}
		var m mappingEntry
		if err := json.Unmarshal(b, &m); err != nil {
			i.logOnce("mapping:"+name, err)
			continue
		}
		out[strings.TrimSuffix(name, ".json")] = strings.TrimSpace(m.ThreadID)
	}
	return out, nil
}

func (i *Importer) logOnce(key string, err error) {
	if err == nil || i.opts.Log == nil {
		return
	}
	msg := err.Error()
	if i.failed[key] == msg {
		return
	}
	i.failed[key] = msg
	i.opts.Log.Printf("外部 Thread 导入（%s）: %v", key, err)
}

// slugify 必须与 codexshim.shim 的 slugify 完全一致：导入后的转录落点与
// shim 后续追加新回合时的路径是同一个，否则同一会话会被写成两份。
func slugify(cwd string) string {
	var b strings.Builder
	for _, r := range cwd {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}
