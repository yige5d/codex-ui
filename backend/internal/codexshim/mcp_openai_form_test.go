package codexshim

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

func captureShimEmit(t *testing.T, fn func()) map[string]any {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()
	fn()
	_ = w.Close()
	b, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) == 0 || lines[0] == "" {
		t.Fatalf("没有捕获到事件")
	}
	var ev map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &ev); err != nil {
		t.Fatalf("事件不是 JSON: %q (%v)", lines[0], err)
	}
	return ev
}

func newElicitationTestShim() *shim {
	return &shim{
		permPending: map[string]pendingPerm{},
		emitted:     map[string]bool{},
		agentBuf:    map[string]*strings.Builder{},
		reasonBuf:   map[string]*strings.Builder{},
	}
}

func TestOpenAIFormElicitationStructuredAndRaw(t *testing.T) {
	// 可转换的 schema 仍走 AskUserQuestion。
	s := newElicitationTestShim()
	ev := captureShimEmit(t, func() {
		s.onMCPElicitation(json.RawMessage(`"req-1"`), json.RawMessage(`{
			"serverName":"demo","mode":"openai/form","message":"填写名称",
			"requestedSchema":{"type":"object","properties":{"name":{"type":"string","title":"名称"}}}
		}`))
	})
	if ev["type"] != "control_request" {
		t.Fatalf("event = %#v", ev)
	}
	req, _ := ev["request"].(map[string]any)
	if req["tool_name"] != "AskUserQuestion" {
		t.Fatalf("可转换 schema 应走 AskUserQuestion: %#v", req)
	}

	// 复杂 schema（嵌套对象）无法转成结构化表单 → 回落 McpForm。
	s2 := newElicitationTestShim()
	ev2 := captureShimEmit(t, func() {
		s2.onMCPElicitation(json.RawMessage(`"req-2"`), json.RawMessage(`{
			"serverName":"demo","mode":"openaiForm","message":"填写嵌套对象",
			"requestedSchema":{"type":"object","properties":{"nested":{"type":"object","properties":{"x":{"type":"string"}}}}}
		}`))
	})
	if ev2["type"] != "control_request" {
		t.Fatalf("raw event = %#v", ev2)
	}
	req2, _ := ev2["request"].(map[string]any)
	if req2["tool_name"] != "McpForm" {
		t.Fatalf("复杂 schema 应走 McpForm: %#v", req2)
	}
	in, _ := req2["input"].(map[string]any)
	if in["server"] != "demo" || in["schema"] == nil {
		t.Fatalf("raw input = %#v", in)
	}
}

func TestMCPRawFormContent(t *testing.T) {
	got, err := mcpRawFormContent(json.RawMessage(`{"content":{"a":"b","n":2}}`))
	if err != nil || got["a"] != "b" || got["n"].(float64) != 2 {
		t.Fatalf("content = %#v err=%v", got, err)
	}
	for _, raw := range []string{``, `{}`, `{"content":null}`, `{"content":[]}`, `{"content":"x"}`, `not-json`} {
		if _, err := mcpRawFormContent(json.RawMessage(raw)); err == nil {
			t.Fatalf("应拒绝无效 updatedInput: %s", raw)
		}
	}
}
