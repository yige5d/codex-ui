package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"codexui/backend/internal/atomicfile"
	"codexui/backend/internal/history"
)

// Service 管理一个常驻 app-server 连接，并对外提供状态快照。
//
// 懒启动：第一份快照请求到来时才拉起进程并握手；失败后下一次请求会重试。
type Service struct {
	bin        string
	binFn      func() string
	home       string
	model      string
	historyDir string
	shared     *SharedServer

	mu      sync.Mutex
	client  *Client
	init    InitializeResponse
	started bool
	lastErr error
}

// NewService 构造服务。bin 为空或不存在时快照会报 not_installed。
func NewService(bin, home string) *Service {
	return &Service{bin: bin, home: home}
}

// SetBinResolver 让服务每次确保连接时现取 Codex 二进制（部署页切换版本后生效）。
func (s *Service) SetBinResolver(fn func() string) {
	s.mu.Lock()
	s.binFn = fn
	s.mu.Unlock()
}

// SetSharedServer 让服务改连主进程托管的共享 app-server；状态/插件/账号查询与
// 共享模式的会话共用同一进程。未设置时保持原来的每服务 stdio app-server。
func (s *Service) SetSharedServer(shared *SharedServer) {
	s.mu.Lock()
	s.shared = shared
	s.mu.Unlock()
}

func (s *Service) currentBin() string {
	if s.binFn != nil {
		if b := s.binFn(); b != "" {
			return b
		}
	}
	return s.bin
}

// SetHistoryDir 设置转录目录（$HOME/.claude/projects）。分叉时用它从旧转录前缀
// 里恢复 codex_turn_id，以便 thread/fork 只复制到指定回复所在的轮次。
func (s *Service) SetHistoryDir(dir string) {
	s.mu.Lock()
	s.historyDir = strings.TrimSpace(dir)
	s.mu.Unlock()
}

// Status 是 GET /api/codex/status 的快照。
type Status struct {
	State     string          `json:"state"` // ready | not_installed | error
	Bin       string          `json:"bin,omitempty"`
	Home      string          `json:"home,omitempty"`
	Version   string          `json:"version,omitempty"`
	UserAgent string          `json:"user_agent,omitempty"`
	Platform  string          `json:"platform,omitempty"`
	Account   json.RawMessage `json:"account,omitempty"`
	// RequiresOpenAIAuth 为 true 表示当前没有可用认证，需要登录或配 API key。
	RequiresOpenAIAuth *bool        `json:"requires_openai_auth,omitempty"`
	Models             []ModelBrief `json:"models,omitempty"`
	Error              string       `json:"error,omitempty"`
}

// ModelBrief 是 model/list 的摘要。
type ModelBrief struct {
	ID            string `json:"id"`
	DisplayName   string `json:"display_name,omitempty"`
	IsDefault     bool   `json:"is_default,omitempty"`
	DefaultEffort string `json:"default_reasoning_effort,omitempty"`
}

// Snapshot 返回当前状态。首次调用会拉起进程并握手；握手成功后再查询账户与模型列表。
func (s *Service) Snapshot(ctx context.Context) Status {
	s.mu.Lock()
	bin := s.currentBin()
	s.mu.Unlock()
	st := Status{Bin: bin, Home: s.home}
	if bin == "" {
		st.State = "not_installed"
		st.Error = "未配置 codex 二进制（CODEXUI_CODEX_BIN 或 CODEXUI_CODEX_VERSIONS）"
		return st
	}
	// 快速判断文件存在，避免在锁里等失败。
	if _, err := statExec(bin); err != nil {
		st.State = "not_installed"
		st.Error = fmt.Sprintf("codex 二进制不存在: %s", bin)
		return st
	}

	if err := s.ensure(ctx); err != nil {
		st.State = "error"
		st.Error = err.Error()
		return st
	}

	s.mu.Lock()
	init := s.init
	client := s.client
	s.mu.Unlock()

	st.State = "ready"
	st.Version = VersionFromUserAgent(init.UserAgent)
	st.UserAgent = init.UserAgent
	st.Platform = init.PlatformOS
	if init.CodexHome != "" {
		st.Home = init.CodexHome
	}

	// 账户与模型查询失败不影响「握手成功」这个结论，只是字段留空并带上错误。
	acctCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var acct struct {
		Account            json.RawMessage `json:"account"`
		RequiresOpenAIAuth bool            `json:"requiresOpenaiAuth"`
	}
	if raw, err := client.Request(acctCtx, "account/read", map[string]any{"refreshToken": false}); err == nil {
		if json.Unmarshal(raw, &acct) == nil {
			st.Account = acct.Account
			req := acct.RequiresOpenAIAuth
			st.RequiresOpenAIAuth = &req
		}
	} else {
		st.Error = "account/read: " + err.Error()
	}

	modelCtx, cancel2 := context.WithTimeout(ctx, 8*time.Second)
	defer cancel2()
	if raw, err := client.Request(modelCtx, "model/list", map[string]any{"limit": 100}); err == nil {
		var list struct {
			Data []struct {
				ID            string `json:"id"`
				DisplayName   string `json:"displayName"`
				IsDefault     bool   `json:"isDefault"`
				DefaultEffort string `json:"defaultReasoningEffort"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &list) == nil {
			for _, m := range list.Data {
				st.Models = append(st.Models, ModelBrief{
					ID:            m.ID,
					DisplayName:   m.DisplayName,
					IsDefault:     m.IsDefault,
					DefaultEffort: m.DefaultEffort,
				})
			}
		}
	} else if st.Error == "" {
		st.Error = "model/list: " + err.Error()
	}
	return st
}

// ensure 保证有一个握手完成的连接。调用方在 Snapshot 内串行等待。
func (s *Service) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil && s.client.Alive() {
		return nil
	}
	// 旧连接已死，清掉再重连。
	if s.client != nil {
		_ = s.client.Close()
		s.client = nil
		s.started = false
	}
	startCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var client *Client
	if s.shared != nil {
		if err := s.shared.Ensure(startCtx); err != nil {
			s.lastErr = err
			s.started = false
			return err
		}
		client = NewUnixClient(s.shared.SocketPath())
		// 共享连接上审批等 thread 级服务端请求可能广播到所有客户端；管理连接不是
		// 这些 thread 的所有者，必须静默忽略，由对应 shim 按 threadId 回包，
		// 否则会抢先回 unsupported 把审批打断。
		client.SetRequestHandler(func(id json.RawMessage, method string, params json.RawMessage) {
			var route struct {
				ThreadID string `json:"threadId"`
			}
			_ = json.Unmarshal(params, &route)
			if route.ThreadID != "" {
				return
			}
			_ = client.RespondError(id, -32601, "unsupported request method: "+method)
		})
	} else {
		client = NewClient(s.currentBin(), s.home)
	}
	init, err := client.Start(startCtx)
	if err != nil && s.shared != nil {
		// 共享 daemon 刚崩/刚重启时，第一次拨号可能撞上旧 socket 已拒绝的窗口；
		// 再 Ensure 一次（会等新进程就绪）后重试，不把瞬态窗口暴露成管理接口失败。
		_ = client.Close()
		if err2 := s.shared.Ensure(startCtx); err2 == nil {
			client = NewUnixClient(s.shared.SocketPath())
			client.SetRequestHandler(func(id json.RawMessage, method string, params json.RawMessage) {
				var route struct {
					ThreadID string `json:"threadId"`
				}
				_ = json.Unmarshal(params, &route)
				if route.ThreadID != "" {
					return
				}
				_ = client.RespondError(id, -32601, "unsupported request method: "+method)
			})
			init, err = client.Start(startCtx)
		}
	}
	if err != nil {
		s.lastErr = err
		s.started = false
		return err
	}
	s.client = client
	s.init = init
	s.started = true
	s.lastErr = nil
	return nil
}

// request 是账号相关控制请求的共用入口：先懒启动共享 app-server，再发一条
// JSON-RPC 请求。超时由调用方通过 ctx 给出。
func (s *Service) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, fmt.Errorf("codex: %s: %w", method, err)
	}
	s.mu.Lock()
	client := s.client
	s.mu.Unlock()
	if client == nil {
		return nil, fmt.Errorf("codex: %s: app-server 未启动", method)
	}
	raw, err := client.Request(ctx, method, params)
	if err != nil {
		return nil, fmt.Errorf("codex: %s: %w", method, err)
	}
	return raw, nil
}

// Account 调 account/read {refreshToken:false}，返回 app-server 原始响应 JSON。
func (s *Service) Account(ctx context.Context) (json.RawMessage, error) {
	return s.request(ctx, "account/read", map[string]any{"refreshToken": false})
}

// ReloadMCPServers 让常驻/共享 app-server 重新读取 config.toml 里的 MCP 配置。
//
// 面板保存/删除/启停 MCP 服务后调用；走既有 request 路径（懒启动共享 app-server）。
// 调用方负责给 ctx 超时并决定失败是否只记日志。
func (s *Service) ReloadMCPServers(ctx context.Context) error {
	_, err := s.request(ctx, "config/mcpServer/reload", nil)
	return err
}

// deviceLogin 是 account/login/start 的 chatgptDeviceCode 结果（wire 字段名）。
type deviceLogin struct {
	loginID         string
	verificationURL string
	userCode        string
}

// parseDeviceLogin 解析 account/login/start 的响应；类型不对或缺字段都算失败。
// 错误信息只报类型/字段名，不回显原始响应（避免把凭据类内容带进日志）。
func parseDeviceLogin(raw json.RawMessage) (deviceLogin, error) {
	var wire struct {
		Type            string `json:"type"`
		LoginID         string `json:"loginId"`
		VerificationURL string `json:"verificationUrl"`
		UserCode        string `json:"userCode"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return deviceLogin{}, fmt.Errorf("codex: 解析 account/login/start 响应: %w", err)
	}
	if wire.Type != "chatgptDeviceCode" {
		return deviceLogin{}, fmt.Errorf("codex: account/login/start 未返回设备码登录（type=%q）", wire.Type)
	}
	if strings.TrimSpace(wire.LoginID) == "" {
		return deviceLogin{}, errors.New("codex: account/login/start 响应缺少 loginId")
	}
	if strings.TrimSpace(wire.VerificationURL) == "" {
		return deviceLogin{}, errors.New("codex: account/login/start 响应缺少 verificationUrl")
	}
	if strings.TrimSpace(wire.UserCode) == "" {
		return deviceLogin{}, errors.New("codex: account/login/start 响应缺少 userCode")
	}
	return deviceLogin{
		loginID:         wire.LoginID,
		verificationURL: wire.VerificationURL,
		userCode:        wire.UserCode,
	}, nil
}

// StartDeviceLogin 发起 ChatGPT 设备码登录：用户打开 verificationURL 输入 userCode，
// 无需本机回调，适合远程 NAS 浏览器。
func (s *Service) StartDeviceLogin(ctx context.Context) (loginID, verificationURL, userCode string, err error) {
	raw, err := s.request(ctx, "account/login/start", map[string]any{"type": "chatgptDeviceCode"})
	if err != nil {
		return "", "", "", err
	}
	login, perr := parseDeviceLogin(raw)
	if perr != nil {
		return "", "", "", perr
	}
	return login.loginID, login.verificationURL, login.userCode, nil
}

// CancelLogin 取消进行中的设备码登录。
func (s *Service) CancelLogin(ctx context.Context, loginID string) error {
	loginID = strings.TrimSpace(loginID)
	if loginID == "" {
		return errors.New("codex: 取消登录缺少 loginID")
	}
	_, err := s.request(ctx, "account/login/cancel", map[string]any{"loginId": loginID})
	return err
}

// Logout 退出当前 Codex 账号（由 app-server 清理 CODEX_HOME 里的凭据）。
func (s *Service) Logout(ctx context.Context) error {
	_, err := s.request(ctx, "account/logout", nil)
	return err
}

// RateLimits 读取账号额度；第三方端点或未登录时可能报错，调用方按可选信息处理。
func (s *Service) RateLimits(ctx context.Context) (json.RawMessage, error) {
	return s.request(ctx, "account/rateLimits/read", nil)
}

// threadIDForSession 读取 shim 留下的 session → thread 映射；不存在返回空串。
func (s *Service) threadIDForSession(sessionID string) string {
	if s.home == "" || sessionID == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(s.home, "codexui", "threads", sessionID+".json"))
	if err != nil {
		return ""
	}
	var v struct {
		ThreadID string `json:"thread_id"`
	}
	if json.Unmarshal(b, &v) != nil {
		return ""
	}
	return v.ThreadID
}

// RenameThreadForSession 把会话重命名同步到对应的 Codex Thread（thread/name/set）。
// 没有 Codex 映射（老对话 / 还没启动过）时静默返回 nil，由调用方决定是否记日志。
func (s *Service) RenameThreadForSession(ctx context.Context, sessionID, name string) error {
	threadID := s.threadIDForSession(sessionID)
	name = strings.TrimSpace(name)
	if threadID == "" || name == "" {
		return nil
	}
	_, err := s.request(ctx, "thread/name/set", map[string]any{"threadId": threadID, "name": name})
	return err
}

// SetThreadArchivedForSession 把会话归档/取消归档同步到 Codex Thread。
func (s *Service) SetThreadArchivedForSession(ctx context.Context, sessionID string, archived bool) error {
	threadID := s.threadIDForSession(sessionID)
	if threadID == "" {
		return nil
	}
	method := "thread/unarchive"
	if archived {
		method = "thread/archive"
	}
	_, err := s.request(ctx, method, map[string]any{"threadId": threadID})
	return err
}

// DeleteThreadForSession 删除某个对话对应的 Codex Thread：先按 shim 落的映射
// 文件找到 thread id，在共享 app-server 上调 thread/delete（会清掉 Codex 的
// rollout 记录），最后删映射文件。失败只返回错误，调用方按「记日志不阻塞删除」处理。
func (s *Service) DeleteThreadForSession(ctx context.Context, sessionID string) error {
	if sessionID == "" || s.home == "" {
		return nil
	}
	mapPath := filepath.Join(s.home, "codexui", "threads", sessionID+".json")
	b, err := os.ReadFile(mapPath)
	if err != nil {
		return nil
	}
	var v struct {
		ThreadID string `json:"thread_id"`
	}
	_ = json.Unmarshal(b, &v)
	_ = os.Remove(mapPath)
	if v.ThreadID == "" {
		return nil
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	client := s.client
	s.mu.Unlock()
	if client == nil {
		return nil
	}
	dctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_, err = client.Request(dctx, "thread/delete", map[string]any{"threadId": v.ThreadID})
	return err
}

// PrepareForkThread 为即将分叉出来的新对话写一条「fork」映射：指向旧对话的
// Codex thread，并标记 fork=true。shim 在 openThread 里看到它就会发 thread/fork
// （复制出一条独立的 Codex thread），而不是 resume 同一条或另起空 thread。
//
// 旧对话没有 Codex 映射（例如 Claude 时代的旧对话）不算错误，返回 nil 让分叉
// 照常进行（shim 会退化成新建 thread）。
func (s *Service) PrepareForkThread(oldSessionID, newSessionID string, atSeq int) error {
	if s.home == "" || oldSessionID == "" || newSessionID == "" || oldSessionID == newSessionID {
		return nil
	}
	dir := filepath.Join(s.home, "codexui", "threads")
	b, err := os.ReadFile(filepath.Join(dir, oldSessionID+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var v struct {
		ThreadID string `json:"thread_id"`
	}
	if json.Unmarshal(b, &v) != nil || v.ThreadID == "" {
		return nil
	}
	// atSeq 是复制到旧转录的物理行数（含被点击的那行）。Codex thread/fork 支持
	// lastTurnId 截断；从这批行里找最后一个 codex_turn_id（shim 在本轮转录行上打的
	// 标记），有就只 fork 到那一轮，没有（旧对话 / 老版本）退回整条 fork。
	lastTurnID := ""
	if atSeq > 0 {
		s.mu.Lock()
		hdir := s.historyDir
		s.mu.Unlock()
		if hdir != "" {
			if path, err := history.TranscriptPath(hdir, oldSessionID); err == nil {
				lastTurnID = scanForkTurnID(path, atSeq)
			}
		}
	}
	marker := map[string]any{
		"thread_id":   v.ThreadID,
		"fork":        true,
		"fork_from":   oldSessionID,
		"fork_at_seq": atSeq,
	}
	if lastTurnID != "" {
		marker["fork_last_turn_id"] = lastTurnID
	}
	return atomicfile.WriteJSON(filepath.Join(dir, newSessionID+".json"), marker, atomicfile.Options{Perm: 0o600, MkdirPerm: 0o700, Prefix: ".thread-"})
}

// scanForkTurnID 在前 limit 行转录里找最后一个 codex_turn_id。
//
// 不做整行 JSON 解析：转录行里可能带内联 base64 图片/文件，单行可达数 MB；
// 这里只需要我们 shim 写进去的 `"codex_turn_id":"…"` 标量。
func scanForkTurnID(path string, limit int) string {
	if limit <= 0 {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 64<<10)
	last := ""
	for i := 0; i < limit; i++ {
		line, err := br.ReadBytes('\n')
		if id := extractCodexTurnID(line); id != "" {
			last = id
		}
		if err != nil {
			break
		}
	}
	return last
}

// extractCodexTurnID 从一行转录里取 `"codex_turn_id":"<id>"`；值只允许常见标识符字符，
// 防止损坏的转录把任意长字符串带进 thread/fork 参数。
func extractCodexTurnID(line []byte) string {
	const marker = `"codex_turn_id":"`
	i := bytes.Index(line, []byte(marker))
	if i < 0 {
		return ""
	}
	rest := line[i+len(marker):]
	j := bytes.IndexByte(rest, '"')
	if j <= 0 {
		return ""
	}
	id := string(rest[:j])
	if len(id) > 128 {
		return ""
	}
	for k := 0; k < len(id); k++ {
		c := id[k]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			continue
		}
		return ""
	}
	return id
}

// Close 停止底层 app-server。
func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil {
		_ = s.client.Close()
		s.client = nil
		s.started = false
	}
}

// VersionFromUserAgent 从 `codex-ui/0.180.0 (...)` 里取 codex 版本。
func VersionFromUserAgent(userAgent string) string {
	for i := 0; i < len(userAgent); i++ {
		if userAgent[i] == '/' {
			j := i + 1
			for j < len(userAgent) && userAgent[j] != ' ' && userAgent[j] != '(' {
				j++
			}
			if j > i+1 {
				return userAgent[i+1 : j]
			}
		}
	}
	return ""
}

// ResolveBin 确定 codex 二进制：显式给了就用它；否则在托管版本目录里取
// 字典序最大的一个版本（目录布局 `<versions>/<版本>/codex`）。
func ResolveBin(explicit, versionsDir string) string {
	if explicit != "" {
		return explicit
	}
	if versionsDir == "" {
		return ""
	}
	entries, err := os.ReadDir(versionsDir)
	if err != nil {
		return ""
	}
	best := ""
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if e.Name() > best {
			best = e.Name()
		}
	}
	if best == "" {
		return ""
	}
	return fmt.Sprintf("%s/%s/codex", versionsDir, best)
}

func statExec(path string) (os.FileInfo, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.IsDir() || st.Mode().Perm()&0o111 == 0 {
		return nil, fmt.Errorf("不是可执行文件")
	}
	return st, nil
}
