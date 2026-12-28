package threadimport

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"codexui/backend/internal/codex"
	"codexui/backend/internal/conversation"
	"codexui/backend/internal/settings"
)

type fakeClient struct {
	active   []codex.ThreadSummary
	archived []codex.ThreadSummary
	turns    map[string][]codex.ThreadTurn
	items    map[string][]codex.ThreadItemEntry
	err      error
	// threadExists 回答 thread/read 的结果；nil 时按「不存在」处理（用于缺失标记测试）。
	threadExists func(id string) (bool, error)
}

func (f *fakeClient) ListThreads(_ context.Context, archived bool) ([]codex.ThreadSummary, error) {
	if f.err != nil {
		return nil, f.err
	}
	if archived {
		return append([]codex.ThreadSummary(nil), f.archived...), nil
	}
	return append([]codex.ThreadSummary(nil), f.active...), nil
}

func (f *fakeClient) ListThreadTurns(_ context.Context, id string) ([]codex.ThreadTurn, error) {
	if f.err != nil {
		return nil, f.err
	}
	return append([]codex.ThreadTurn(nil), f.turns[id]...), nil
}

func (f *fakeClient) ListThreadItems(_ context.Context, id string) ([]codex.ThreadItemEntry, error) {
	if f.err != nil {
		return nil, f.err
	}
	return append([]codex.ThreadItemEntry(nil), f.items[id]...), nil
}

func (f *fakeClient) ThreadExists(_ context.Context, id string) (bool, error) {
	if f.threadExists != nil {
		return f.threadExists(id)
	}
	return false, nil
}

func userItem(t *testing.T, text string, ms int64) codex.ThreadItemEntry {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"type":    "userMessage",
		"id":      "u-" + text,
		"content": []any{map[string]any{"type": "text", "text": text}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return codex.ThreadItemEntry{
		TurnID:      "turn-1",
		Item:        raw,
		StartedAtMs: &ms,
	}
}

func testThread(id, cwd, source, name string) codex.ThreadSummary {
	return codex.ThreadSummary{
		ID: id, SessionID: id, Cwd: cwd, Source: json.RawMessage(`"` + source + `"`),
		Name: name, CreatedAt: 1700000000, ModelProvider: "openai", Model: "gpt-5",
	}
}

func newTestImporter(t *testing.T, opts Options) (*Importer, *conversation.Store) {
	t.Helper()
	if opts.Home == "" {
		opts.Home = t.TempDir()
	}
	if opts.HistoryDir == "" {
		opts.HistoryDir = t.TempDir()
	}
	if opts.Conversations == nil {
		conv, err := conversation.Open(filepath.Join(t.TempDir(), "conversations.json"))
		if err != nil {
			t.Fatal(err)
		}
		opts.Conversations = conv
	}
	if opts.AuthorizedCwd == nil {
		opts.AuthorizedCwd = func(string) bool { return true }
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Unix(1700000100, 0).UTC() }
	}
	return New(opts), opts.Conversations
}

func TestScanImportsExternalThreadsAndDeduplicates(t *testing.T) {
	home := t.TempDir()
	historyDir := t.TempDir()
	wsFile := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(wsFile, []byte(`{"providers":[{"id":"custom","name":"Custom","base_url":"http://x","models":["m1"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := settings.Open(wsFile)
	if err != nil {
		t.Fatal(err)
	}
	// rollout 元数据：只用来读权限。
	rollout := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(rollout, []byte(
		`{"type":"session_meta","payload":{"model_provider":"openai"}}`+"\n"+
			`{"type":"turn_context","payload":{"approval_policy":"on-request","sandbox_policy":{"type":"workspace-write"},"model":"gpt-5","effort":"high"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	extCLI := "01a2b511-2877-75c0-81c3-8435793955e1"
	extArchived := "01a2b511-2877-75c0-81c3-8435793955e2"
	extMapped := "01a2b511-2877-75c0-81c3-8435793955e3"
	extExec := "01a2b511-2877-75c0-81c3-8435793955e4"
	extSub := "01a2b511-2877-75c0-81c3-8435793955e5"
	extEmpty := "01a2b511-2877-75c0-81c3-8435793955e6"
	extUnauth := "01a2b511-2877-75c0-81c3-8435793955e7"
	extProvider := "01a2b511-2877-75c0-81c3-8435793955e8"

	cli := testThread(extCLI, "/ws/a", "cli", "外部一问")
	cli.Path = rollout
	cli.Archived = false
	arch := testThread(extArchived, "/ws/b", "cli", "")
	arch.Archived = true
	extProviderThread := testThread(extProvider, "/ws/a", "appServer", "带提供商")
	extProviderThread.ModelProvider = "custom"
	extProviderThread.Model = "m1"
	extProviderThread.ReasoningEffort = "high"

	fc := &fakeClient{
		active: []codex.ThreadSummary{
			cli,
			testThread(extMapped, "/ws/a", "cli", "已映射"),
			testThread(extExec, "/ws/a", "exec", "批处理"),
			testThread(extSub, "/ws/a", "cli", "子代理"),
			testThread(extEmpty, "/ws/a", "cli", "空线程"),
			testThread(extUnauth, "/forbidden", "cli", "未授权"),
			extProviderThread,
		},
		archived: []codex.ThreadSummary{arch},
		items: map[string][]codex.ThreadItemEntry{
			extCLI:      {userItem(t, "你好", 1700000001000)},
			extArchived: {userItem(t, "归档的对话", 1700000002000)},
			extMapped:   {userItem(t, "不该导入", 1700000003000)},
			extExec:     {userItem(t, "exec", 1700000004000)},
			extProvider: {userItem(t, "看看模型", 1700000005000)},
		},
	}
	// 子代理标记。
	for i := range fc.active {
		if fc.active[i].ID == extSub {
			fc.active[i].ParentThreadID = "parent-1"
		}
	}
	// 已映射的 Thread：由 CodexUI 已有会话的映射文件占用（文件名是会话 id）。
	mapDir := filepath.Join(home, "codexui", "threads")
	if err := os.MkdirAll(mapDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mapDir, "11111111-1111-4111-8111-111111111111.json"),
		[]byte(`{"thread_id":"`+extMapped+`","cwd":"/ws/a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	imp, conv := newTestImporter(t, Options{
		Home: home, HistoryDir: historyDir, Client: fc, Settings: st,
		AuthorizedCwd: func(cwd string) bool { return cwd == "/ws/a" || cwd == "/ws/b" },
	})
	res, err := imp.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Imported) != 3 {
		t.Fatalf("Imported = %v, want 3", res.Imported)
	}
	// 校验记录字段。
	rec, ok := conv.Get(extCLI)
	if !ok {
		t.Fatal("导入记录不存在")
	}
	if rec.Title != "外部一问" || rec.TitleSource != conversation.TitleSourceUser ||
		rec.NativeProvider != true || rec.Provider != "" || rec.Model != "gpt-5" ||
		rec.PermissionMode != "codex:on-request:workspace-write" || rec.Mode != "standard" ||
		rec.LastMessageAt.UnixMilli() != 1700000001000 || rec.CreatedAt.Unix() != 1700000000 {
		t.Fatalf("extCLI 记录 = %+v", rec)
	}
	if recArch, _ := conv.Get(extArchived); !recArch.Archived || recArch.Title != "" {
		t.Fatalf("归档导入记录 = %+v", recArch)
	}
	if recProv, _ := conv.Get(extProvider); recProv.NativeProvider || recProv.Provider != "custom" ||
		recProv.Model != "m1" || recProv.Effort != "high" {
		t.Fatalf("带提供商记录 = %+v", recProv)
	}
	for _, id := range []string{extCLI, extArchived, extProvider} {
		if _, err := os.Stat(filepath.Join(mapDir, id+".json")); err != nil {
			t.Fatalf("缺少映射文件 %s: %v", id, err)
		}
	}
	if _, ok := conv.Get(extExec); ok {
		t.Fatal("exec 来源不应导入")
	}
	if _, ok := conv.Get(extSub); ok {
		t.Fatal("子代理不应导入")
	}
	if _, ok := conv.Get(extEmpty); ok {
		t.Fatal("没有用户消息的线程不应导入")
	}
	if _, ok := conv.Get(extUnauth); ok {
		t.Fatal("未授权 cwd 不应导入")
	}
	if _, ok := conv.Get(extMapped); ok {
		t.Fatal("已有映射占用的线程不应导入")
	}

	// 第二次扫描：全部已占用，不重复导入。
	res2, err := imp.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Imported) != 0 {
		t.Fatalf("第二次扫描不应导入任何东西: %v", res2.Imported)
	}

	// 用户删除后的墓碑不能被外部仍存在的 Thread 复活。
	if err := conv.Delete(extCLI); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(mapDir, extCLI+".json"))
	_ = os.Remove(filepath.Join(historyDir, slugify("/ws/a"), extCLI+".jsonl"))
	res3, err := imp.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res3.Imported) != 0 {
		t.Fatalf("墓碑应阻止再次导入: %v", res3.Imported)
	}
	if rec, _ := conv.Get(extCLI); !rec.Deleted {
		t.Fatalf("墓碑被改掉了: %+v", rec)
	}
}

func TestScanDoesNotMarkNewThreadAbsentFromThreadList(t *testing.T) {
	// 新建会话的 Thread 在落 state DB 索引前不会出现在 thread/list 里（实测
	// thread/start 后立刻 thread/list 返回空），但 thread/read 能读到它。
	// 缺失标记必须用 thread/read 复核，不能只看 list 缺席。
	home := t.TempDir()
	conv, err := conversation.Open(filepath.Join(t.TempDir(), "conversations.json"))
	if err != nil {
		t.Fatal(err)
	}
	convID := "55555555-6666-4777-8888-999999999999"
	threadID := "01a2b511-2877-75c0-81c3-8435793955a1"
	if _, err := conv.InsertIfAbsent(conversation.Record{ID: convID, Cwd: "/ws/a", Title: "新会话"}); err != nil {
		t.Fatal(err)
	}
	mapDir := filepath.Join(home, "codexui", "threads")
	if err := os.MkdirAll(mapDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mapDir, convID+".json"),
		[]byte(`{"thread_id":"`+threadID+`","cwd":"/ws/a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fc := &fakeClient{
		// thread/list 里看不到（新建/运行中尚未进 state DB 索引）
		threadExists: func(id string) (bool, error) { return id == threadID, nil },
	}
	imp, _ := newTestImporter(t, Options{Home: home, HistoryDir: t.TempDir(), Conversations: conv, Client: fc})
	res, err := imp.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.MarkedMissing) != 0 {
		t.Fatalf("thread/read 能读到的 Thread 不应被标记缺失: %v", res.MarkedMissing)
	}
	if rec, _ := conv.Get(convID); rec.ThreadMissing {
		t.Fatal("新建会话被误标成 ThreadMissing")
	}

	// 即使之前被误标过，下一轮 thread/read 确认存在后也要清掉。
	if _, err := conv.SetThreadMissing(convID, true); err != nil {
		t.Fatal(err)
	}
	res, err = imp.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ClearedMissing) != 1 || res.ClearedMissing[0] != convID {
		t.Fatalf("应清除误标: %v", res.ClearedMissing)
	}
	if rec, _ := conv.Get(convID); rec.ThreadMissing {
		t.Fatal("ThreadMissing 应被清除")
	}
}

func TestScanSkipsMissingCheckForLiveConversation(t *testing.T) {
	home := t.TempDir()
	conv, err := conversation.Open(filepath.Join(t.TempDir(), "conversations.json"))
	if err != nil {
		t.Fatal(err)
	}
	convID := "66666666-7777-4888-8999-aaaaaaaaaaaa"
	threadID := "01a2b511-2877-75c0-81c3-8435793955a2"
	if _, err := conv.InsertIfAbsent(conversation.Record{ID: convID, Cwd: "/ws/a", Title: "运行中"}); err != nil {
		t.Fatal(err)
	}
	if _, err := conv.SetThreadMissing(convID, true); err != nil {
		t.Fatal(err)
	}
	mapDir := filepath.Join(home, "codexui", "threads")
	if err := os.MkdirAll(mapDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mapDir, convID+".json"),
		[]byte(`{"thread_id":"`+threadID+`","cwd":"/ws/a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fc := &fakeClient{}
	imp, _ := newTestImporter(t, Options{
		Home: home, HistoryDir: t.TempDir(), Conversations: conv, Client: fc,
		IsLive: func(id string) bool { return id == convID },
	})
	res, err := imp.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ClearedMissing) != 1 || res.ClearedMissing[0] != convID {
		t.Fatalf("存活会话应清除/不标记缺失: %+v", res)
	}
}

func TestScanMarksAndClearsMissingThreads(t *testing.T) {
	home := t.TempDir()
	conv, err := conversation.Open(filepath.Join(t.TempDir(), "conversations.json"))
	if err != nil {
		t.Fatal(err)
	}
	convID := "22222222-2222-4222-8222-222222222222"
	threadID := "01a2b511-2877-75c0-81c3-8435793955f1"
	if _, err := conv.InsertIfAbsent(conversation.Record{ID: convID, Cwd: "/ws/a", Title: "旧对话"}); err != nil {
		t.Fatal(err)
	}
	mapDir := filepath.Join(home, "codexui", "threads")
	if err := os.MkdirAll(mapDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mapDir, convID+".json"),
		[]byte(`{"thread_id":"`+threadID+`","cwd":"/ws/a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fc := &fakeClient{}
	imp, _ := newTestImporter(t, Options{Home: home, HistoryDir: t.TempDir(), Conversations: conv, Client: fc})
	res, err := imp.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.MarkedMissing) != 1 || res.MarkedMissing[0] != convID {
		t.Fatalf("MarkedMissing = %v", res.MarkedMissing)
	}
	if rec, _ := conv.Get(convID); !rec.ThreadMissing {
		t.Fatal("应标记 ThreadMissing")
	}
	// 再次扫描：状态未变不重复上报。
	res2, _ := imp.Scan(context.Background())
	if len(res2.MarkedMissing) != 0 {
		t.Fatalf("状态未变不应重复标记: %v", res2.MarkedMissing)
	}
	// Thread 重新出现（例如状态库修复）：清除标记。
	fc.active = []codex.ThreadSummary{testThread(threadID, "/ws/a", "cli", "")}
	res3, err := imp.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res3.ClearedMissing) != 1 || res3.ClearedMissing[0] != convID {
		t.Fatalf("ClearedMissing = %v", res3.ClearedMissing)
	}
	if rec, _ := conv.Get(convID); rec.ThreadMissing {
		t.Fatal("ThreadMissing 应被清除")
	}
}
