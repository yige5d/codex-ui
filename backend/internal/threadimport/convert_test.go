package threadimport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"codexui/backend/internal/codex"
	"codexui/backend/internal/history"
)

func rawItem(t *testing.T, typ, id string, fields map[string]any) json.RawMessage {
	t.Helper()
	m := map[string]any{"type": typ, "id": id}
	for k, v := range fields {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func entry(turnID string, item json.RawMessage, startMs int64) codex.ThreadItemEntry {
	return codex.ThreadItemEntry{
		TurnID:      turnID,
		Item:        item,
		StartedAtMs: &startMs,
	}
}

func TestConvertThreadToReplayableTranscript(t *testing.T) {
	thread := codex.ThreadSummary{
		ID:        "01a2b511-2877-75c0-81c3-8435793955e9",
		SessionID: "01a2b511-2877-75c0-81c3-8435793955e9",
		Cwd:       "/tmp/work",
		Model:     "gpt-5-codex",
		CreatedAt: 1700000000,
	}
	turns := []codex.ThreadTurn{{ID: "turn-1", StartedAt: ptrInt64(1700000000)}}
	items := []codex.ThreadItemEntry{
		entry("turn-1", rawItem(t, "userMessage", "u1", map[string]any{
			"content": []any{map[string]any{"type": "text", "text": "帮我看看文件"}},
		}), 1700000001000),
		entry("turn-1", rawItem(t, "reasoning", "r1", map[string]any{
			"summary": []any{"先看目录"},
		}), 1700000002000),
		entry("turn-1", rawItem(t, "agentMessage", "a1", map[string]any{
			"text": "好的",
		}), 1700000002500),
		entry("turn-1", rawItem(t, "commandExecution", "c1", map[string]any{
			"command": "ls", "status": "completed", "aggregatedOutput": "a.txt",
		}), 1700000003000),
		entry("turn-1", rawItem(t, "fileChange", "f1", map[string]any{
			"status": "completed",
			"changes": []any{map[string]any{
				"path": "/tmp/work/a.txt",
				"kind": map[string]any{"type": "add"},
				"diff": "--- a.txt\n+++ a.txt\n+hello\n",
			}},
		}), 1700000004000),
		entry("turn-1", rawItem(t, "futureItem", "x1", map[string]any{"foo": "bar"}), 1700000005000),
	}
	conv, err := ConvertThread(thread, turns, items)
	if err != nil {
		t.Fatal(err)
	}
	if !conv.HasUserMessage || len(conv.Rows) == 0 || len(conv.Bytes) == 0 {
		t.Fatalf("转换结果为空: %+v", conv)
	}
	if got, want := conv.LastMessageAt.UnixMilli(), int64(1700000001000); got != want {
		t.Fatalf("LastMessageAt = %d, want %d", got, want)
	}
	if got, want := conv.CreatedAt.Unix(), int64(1700000000); got != want {
		t.Fatalf("CreatedAt = %d, want %d", got, want)
	}

	// 落到 history 目录后必须能被现有列表/回放读取。
	projectsDir := t.TempDir()
	dir := filepath.Join(projectsDir, slugify(thread.Cwd))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, thread.ID+".jsonl"), conv.Bytes, 0o600); err != nil {
		t.Fatal(err)
	}
	tr, err := history.LoadTranscript(projectsDir, thread.ID)
	if err != nil {
		t.Fatalf("LoadTranscript: %v", err)
	}
	if len(tr.Lines) != len(conv.Rows) {
		t.Fatalf("回放行数 = %d, want %d", len(tr.Lines), len(conv.Rows))
	}
	if len(tr.Turns) != 1 || tr.Turns[0].Prompt != "帮我看看文件" {
		t.Fatalf("轮清单不对: %+v", tr.Turns)
	}
	list, err := history.List(projectsDir)
	if err != nil || len(list) != 1 {
		t.Fatalf("history.List = %+v, err=%v", list, err)
	}
	if list[0].Title != "帮我看看文件" || list[0].Messages == 0 {
		t.Fatalf("摘要不对: %+v", list[0])
	}
	// 新建文件块是 Write、修改块是 Edit，结果行带结构化补丁。
	var sawWrite, sawToolResult bool
	for _, row := range conv.Rows {
		b, _ := json.Marshal(row)
		s := string(b)
		if strings.Contains(s, `"name":"Write"`) {
			sawWrite = true
		}
		if strings.Contains(s, `"tool_use_id":"f1:0"`) && strings.Contains(s, `"structuredPatch"`) {
			sawToolResult = true
		}
	}
	if !sawWrite || !sawToolResult {
		t.Fatalf("fileChange 转换不完整: write=%v result=%v", sawWrite, sawToolResult)
	}
}

func TestConvertToolCallsAndPlaceholders(t *testing.T) {
	thread := codex.ThreadSummary{ID: "01a2b511-2877-75c0-81c3-8435793955e9", Cwd: "/w", Model: "m"}
	items := []codex.ThreadItemEntry{
		entry("t", rawItem(t, "userMessage", "u1", map[string]any{
			"content": []any{
				map[string]any{"type": "text", "text": "run"},
				map[string]any{"type": "localImage", "path": "/nonexistent/a.png"},
				map[string]any{"type": "skill", "name": "demo"},
			},
		}), 1000),
		entry("t", rawItem(t, "mcpToolCall", "m1", map[string]any{
			"server": "mine", "tool": "echo", "status": "completed",
			"arguments": map[string]any{"x": 1},
			"result":    map[string]any{"content": []any{"ok"}},
		}), 2000),
		entry("t", rawItem(t, "webSearch", "w1", map[string]any{"query": "golang"}), 3000),
		entry("t", rawItem(t, "contextCompaction", "c1", nil), 4000),
	}
	conv, err := ConvertThread(thread, nil, items)
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, row := range conv.Rows {
		b, _ := json.Marshal(row)
		text.Write(b)
		text.WriteByte('\n')
	}
	all := text.String()
	for _, want := range []string{
		`[image: /nonexistent/a.png]`,
		`[skill: demo]`,
		`"name":"mcp__mine__echo"`,
		`"name":"WebSearch"`,
		`"subtype":"compact_boundary"`,
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("缺少 %s:\n%s", want, all)
		}
	}
}

func TestRolloutMetaReadsLastTurnContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	body := strings.Join([]string{
		`{"type":"session_meta","payload":{"model_provider":"openai","id":"x"}}`,
		`{"type":"turn_context","payload":{"approval_policy":"untrusted","sandbox_policy":{"type":"workspace-write"},"model":"gpt-5","effort":"low"}}`,
		`{"type":"turn_context","payload":{"approval_policy":"on-request","sandbox_policy":{"type":"read-only"},"model":"gpt-5.1","effort":"high"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	meta := ReadRolloutMeta(path)
	if meta.ModelProvider != "openai" || meta.ApprovalPolicy != "on-request" ||
		meta.SandboxPolicy != "read-only" || meta.Model != "gpt-5.1" || meta.Effort != "high" {
		t.Fatalf("meta = %+v", meta)
	}
	if got, want := meta.PermissionMode(), "codex:on-request:read-only"; got != want {
		t.Fatalf("PermissionMode = %q, want %q", got, want)
	}
	if missing := ReadRolloutMeta(filepath.Join(t.TempDir(), "nope.jsonl")); missing != (RolloutMeta{}) {
		t.Fatalf("缺失文件应返回空值: %+v", missing)
	}
}

func TestSlugifyMatchesShimRule(t *testing.T) {
	if got := slugify("/tmp/a b"); got != "-tmp-a-b" {
		t.Fatalf("slugify = %q", got)
	}
}

func ptrInt64(v int64) *int64 { return &v }
