package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ThreadSummary 是 thread/list 返回的一条 Thread 摘要（只保留导入与缺失检测用到的字段）。
//
// 协议里的 archived 不是每条记录的字段，而是 thread/list 的查询条件；由 ListThreads
// 在返回时按本次查询的 archived 参数补上。
type ThreadSummary struct {
	ID              string          `json:"id"`
	SessionID       string          `json:"sessionId"`
	Cwd             string          `json:"cwd"`
	Name            string          `json:"name"`
	Preview         string          `json:"preview"`
	CreatedAt       int64           `json:"createdAt"`
	UpdatedAt       int64           `json:"updatedAt"`
	Source          json.RawMessage `json:"source"`
	ModelProvider   string          `json:"modelProvider"`
	Model           string          `json:"model"`
	ReasoningEffort string          `json:"reasoningEffort"`
	ParentThreadID  string          `json:"parentThreadId"`
	Ephemeral       bool            `json:"ephemeral"`
	ForkedFromID    string          `json:"forkedFromId"`
	Path            string          `json:"path"`
	Originator      string          `json:"originator"`
	Archived        bool            `json:"-"`
}

// SourceKind 把协议里的 source 折成字符串：它可能是字符串（cli / vscode / exec /
// appServer / unknown），也可能是 {custom: ...} 或 {subAgent: ...} 对象。
func (t ThreadSummary) SourceKind() string {
	raw := strings.TrimSpace(string(t.Source))
	if raw == "" || raw == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(t.Source, &s) == nil {
		return s
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(t.Source, &obj) == nil {
		for _, key := range []string{"subAgent", "custom"} {
			if _, ok := obj[key]; ok {
				return key
			}
		}
	}
	return ""
}

// ThreadTurn 是 thread/turns/list 返回的一轮摘要（用于按轮取 items 时的顺序与时间兜底）。
type ThreadTurn struct {
	ID          string          `json:"id"`
	Status      string          `json:"status"`
	StartedAt   *int64          `json:"startedAt"`
	CompletedAt *int64          `json:"completedAt"`
	Error       json.RawMessage `json:"error"`
}

// ThreadItemEntry 是 thread/items/list 返回的一条条目及其所属轮次与时间戳。
type ThreadItemEntry struct {
	TurnID        string          `json:"turnId"`
	Item          json.RawMessage `json:"item"`
	StartedAtMs   *int64          `json:"startedAtMs"`
	CompletedAtMs *int64          `json:"completedAtMs"`
}

// threadListSourceKinds 显式包含所有非子代理来源，供导入筛选与缺失检测共用：
//   - 导入侧会再按 ADR 0008 排除 exec / unknown；
//   - 缺失检测必须能看到**所有**由 CodexUI 映射的 Thread（含 exec 等），否则会把
//     不该标记的记录误标成「Codex 侧已不存在」。
var threadListSourceKinds = []string{"cli", "vscode", "exec", "appServer", "unknown"}

const (
	threadListPageLimit  = 100
	threadListMaxPages   = 500
	threadItemsPageLimit = 100
)

// ListThreads 列出某个归档筛选下的全部 Thread（自动翻页）。
// archived=true 只返回归档的；false 只返回未归档的。
func (s *Service) ListThreads(ctx context.Context, archived bool) ([]ThreadSummary, error) {
	return listThreads(ctx, s.request, archived)
}

func listThreads(ctx context.Context, req func(context.Context, string, any) (json.RawMessage, error), archived bool) ([]ThreadSummary, error) {
	var out []ThreadSummary
	cursor := ""
	seenCursor := map[string]bool{}
	for page := 0; page < threadListMaxPages; page++ {
		params := map[string]any{
			"archived":       archived,
			"limit":          threadListPageLimit,
			"useStateDbOnly": true,
			"sourceKinds":    threadListSourceKinds,
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := req(ctx, "thread/list", params)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Data       []ThreadSummary `json:"data"`
			NextCursor string          `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("codex: 解析 thread/list 响应: %w", err)
		}
		for _, t := range resp.Data {
			t.Archived = archived
			out = append(out, t)
		}
		next := strings.TrimSpace(resp.NextCursor)
		if next == "" {
			return out, nil
		}
		if seenCursor[next] {
			return nil, errors.New("codex: thread/list 游标重复")
		}
		seenCursor[next] = true
		cursor = next
	}
	return nil, errors.New("codex: thread/list 分页过多")
}

// ListThreadTurns 列出某条 Thread 的全部轮次（按时间升序，自动翻页）。
func (s *Service) ListThreadTurns(ctx context.Context, threadID string) ([]ThreadTurn, error) {
	return listThreadTurns(ctx, s.request, threadID)
}

func listThreadTurns(ctx context.Context, req func(context.Context, string, any) (json.RawMessage, error), threadID string) ([]ThreadTurn, error) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return nil, errors.New("codex: threadId 不能为空")
	}
	var out []ThreadTurn
	cursor := ""
	seenCursor := map[string]bool{}
	for page := 0; page < threadListMaxPages; page++ {
		params := map[string]any{
			"threadId":      threadID,
			"limit":         50,
			"sortDirection": "asc",
			"itemsView":     "notLoaded",
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := req(ctx, "thread/turns/list", params)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Data       []ThreadTurn `json:"data"`
			NextCursor string       `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("codex: 解析 thread/turns/list 响应: %w", err)
		}
		out = append(out, resp.Data...)
		next := strings.TrimSpace(resp.NextCursor)
		if next == "" {
			return out, nil
		}
		if seenCursor[next] {
			return nil, errors.New("codex: thread/turns/list 游标重复")
		}
		seenCursor[next] = true
		cursor = next
	}
	return nil, errors.New("codex: thread/turns/list 分页过多")
}

// ThreadExists 用 thread/read 确认某个 thread 在 Codex 侧是否仍存在。
//
// 为什么不能只看 thread/list：新建（还没消息或刚发第一条消息、尚未落 state DB 索引）的
// Thread 不会出现在 thread/list 里，但 thread/read 能读到它。缺失检测用它确认后再标记，
// 避免把刚创建的活跃会话误标成「Codex 侧已不存在」。
func (s *Service) ThreadExists(ctx context.Context, threadID string) (bool, error) {
	return threadExists(ctx, s.request, threadID)
}

func threadExists(ctx context.Context, req func(context.Context, string, any) (json.RawMessage, error), threadID string) (bool, error) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return false, nil
	}
	_, err := req(ctx, "thread/read", map[string]any{"threadId": threadID})
	if err == nil {
		return true, nil
	}
	if isThreadNotFoundError(err) {
		return false, nil
	}
	return false, err
}

// isThreadNotFoundError 识别 thread/read 对不存在 Thread 的显式错误。
// 其它错误（连接断开、超时、方法不支持）必须当作「未知」返回给调用方，
// 不能据此把会话标成永久缺失。
func isThreadNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"thread not loaded", "thread not found", "no rollout found",
		"does not exist", "unknown thread", "no such thread",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// ListThreadItems 列出某条 Thread 的全部条目（按时间升序，自动翻页）。
func (s *Service) ListThreadItems(ctx context.Context, threadID string) ([]ThreadItemEntry, error) {
	return listThreadItems(ctx, s.request, threadID)
}

func listThreadItems(ctx context.Context, req func(context.Context, string, any) (json.RawMessage, error), threadID string) ([]ThreadItemEntry, error) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return nil, errors.New("codex: threadId 不能为空")
	}
	var out []ThreadItemEntry
	cursor := ""
	seenCursor := map[string]bool{}
	for page := 0; page < threadListMaxPages; page++ {
		params := map[string]any{
			"threadId":      threadID,
			"limit":         threadItemsPageLimit,
			"sortDirection": "asc",
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := req(ctx, "thread/items/list", params)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Data       []ThreadItemEntry `json:"data"`
			NextCursor string            `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("codex: 解析 thread/items/list 响应: %w", err)
		}
		out = append(out, resp.Data...)
		next := strings.TrimSpace(resp.NextCursor)
		if next == "" {
			return out, nil
		}
		if seenCursor[next] {
			return nil, errors.New("codex: thread/items/list 游标重复")
		}
		seenCursor[next] = true
		cursor = next
	}
	return nil, errors.New("codex: thread/items/list 分页过多")
}
