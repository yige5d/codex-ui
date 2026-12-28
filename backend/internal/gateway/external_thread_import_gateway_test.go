package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"codexui/backend/internal/codex"
	"codexui/backend/internal/conversation"
	"codexui/backend/internal/threadimport"
)

func TestConversationListExposesThreadMissingAndBlocksResume(t *testing.T) {
	srv, mgr := newTestServer(t, "")
	store := withConversationStore(t, srv)
	root := srv.d.ProjectsRoot
	id := "33333333-4444-4555-8666-777777777777"
	writeTranscript(t, srv.d.HistoryDir, id, root)
	if _, err := store.InsertIfAbsent(conversation.Record{
		ID: id, Cwd: root, Title: "失效的对话", ThreadMissing: true,
	}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/conversations", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list code = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Conversations []struct {
			ID            string `json:"id"`
			ThreadMissing bool   `json:"thread_missing"`
		} `json:"conversations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range body.Conversations {
		if c.ID == id {
			found = true
			if !c.ThreadMissing {
				t.Fatal("列表应带 thread_missing=true")
			}
		}
	}
	if !found {
		t.Fatal("失效对话不在列表里")
	}

	req := httptest.NewRequest(http.MethodPost, "/api/session",
		strings.NewReader(`{"cwd":"`+root+`","resume":"`+id+`"}`))
	resp := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resp, req)
	if resp.Code != http.StatusConflict {
		t.Fatalf("Codex Thread 缺失时 resume 应 409，实际 %d: %s", resp.Code, resp.Body.String())
	}
	if len(mgr.resumed) != 0 || len(mgr.fresh) != 0 {
		t.Fatalf("缺失对话不应起进程: resumed=%v fresh=%v", mgr.resumed, mgr.fresh)
	}
}

func TestResumeNativeProviderDoesNotUseGlobalSelection(t *testing.T) {
	srv, mgr := newTestServer(t, "")
	store := withConversationStore(t, srv)
	root := srv.d.ProjectsRoot
	id := "44444444-5555-4666-8777-888888888888"
	writeTranscript(t, srv.d.HistoryDir, id, root)
	if _, err := store.InsertIfAbsent(conversation.Record{
		ID: id, Cwd: root, Title: "原生配置", Model: "gpt-5", Effort: "high", NativeProvider: true,
	}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/session",
		strings.NewReader(`{"cwd":"`+root+`","resume":"`+id+`","provider":"other","model":"m"}`))
	resp := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("resume code = %d: %s", resp.Code, resp.Body.String())
	}
	if len(mgr.resumed) != 1 {
		t.Fatalf("resumed = %v", mgr.resumed)
	}
	ref := mgr.lastModelRef
	if !ref.Set || !ref.Native || ref.Provider != "" || ref.Model != "gpt-5" || ref.Effort != "high" {
		t.Fatalf("Native ModelRef 不对: %+v", ref)
	}
}

type fakeImportClient struct {
	threads []codex.ThreadSummary
	items   map[string][]codex.ThreadItemEntry
	lists   atomic.Int32
}

func (f *fakeImportClient) ListThreads(_ context.Context, archived bool) ([]codex.ThreadSummary, error) {
	f.lists.Add(1)
	if archived {
		return nil, nil
	}
	return append([]codex.ThreadSummary(nil), f.threads...), nil
}

func (f *fakeImportClient) ListThreadTurns(context.Context, string) ([]codex.ThreadTurn, error) {
	return []codex.ThreadTurn{{ID: "turn-1"}}, nil
}

func (f *fakeImportClient) ListThreadItems(_ context.Context, id string) ([]codex.ThreadItemEntry, error) {
	return append([]codex.ThreadItemEntry(nil), f.items[id]...), nil
}

func (f *fakeImportClient) ThreadExists(_ context.Context, id string) (bool, error) {
	for _, t := range f.threads {
		if t.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func TestListConversationsTriggersExternalImportOnce(t *testing.T) {
	srv, _ := newTestServer(t, "")
	store := withConversationStore(t, srv)
	home := t.TempDir()
	historyDir := t.TempDir()
	threadID := "01a2b511-2877-75c0-81c3-8435793955f9"
	raw, _ := json.Marshal(map[string]any{
		"type": "userMessage", "id": "u1",
		"content": []any{map[string]any{"type": "text", "text": "来自 CLI"}},
	})
	ms := int64(1700000001000)
	fc := &fakeImportClient{
		threads: []codex.ThreadSummary{{
			ID: threadID, SessionID: threadID, Cwd: "/ws/x", Source: json.RawMessage(`"cli"`),
			CreatedAt: 1700000000,
		}},
		items: map[string][]codex.ThreadItemEntry{
			threadID: {{TurnID: "turn-1", Item: raw, StartedAtMs: &ms}},
		},
	}
	srv.externalImporter = threadimport.New(threadimport.Options{
		Home: home, HistoryDir: historyDir, Conversations: store, Client: fc,
		AuthorizedCwd: func(string) bool { return true },
	})

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/conversations", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list code = %d: %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok := store.Get(threadID); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("列表请求没有触发外部 Thread 导入")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := fc.lists.Load(); got < 2 {
		t.Fatalf("一次扫描应分别查询未归档/已归档，实际 %d", got)
	}
	// 30 秒内再触发一次列表请求不应重复扫描。
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/conversations", nil))
	time.Sleep(50 * time.Millisecond)
	if got := fc.lists.Load(); got != 2 {
		t.Fatalf("节流期内不应再扫，实际 ListThreads 调用 %d 次", got)
	}
}
