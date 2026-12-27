package codex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareForkThreadWritesMarker(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "codexui", "threads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := "11111111-1111-4111-8111-111111111111"
	next := "22222222-2222-4222-8222-222222222222"
	if err := os.WriteFile(filepath.Join(dir, old+".json"), []byte(`{"thread_id":"thread-old","cwd":"/w"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := NewService("", home)
	if err := svc.PrepareForkThread(old, next, 12); err != nil {
		t.Fatalf("PrepareForkThread: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, next+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ThreadID  string `json:"thread_id"`
		Fork      bool   `json:"fork"`
		ForkFrom  string `json:"fork_from"`
		ForkAtSeq int    `json:"fork_at_seq"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.ThreadID != "thread-old" || !got.Fork || got.ForkFrom != old || got.ForkAtSeq != 12 {
		t.Fatalf("fork marker = %+v", got)
	}
}

func TestPrepareForkThreadSkipsMissingOld(t *testing.T) {
	home := t.TempDir()
	svc := NewService("", home)
	old := "11111111-1111-4111-8111-111111111111"
	next := "22222222-2222-4222-8222-222222222222"
	if err := svc.PrepareForkThread(old, next, 0); err != nil {
		t.Fatalf("缺少旧映射不应报错: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "codexui", "threads", next+".json")); !os.IsNotExist(err) {
		t.Fatalf("不应写出新映射: %v", err)
	}
	// 参数不合法也不应报错/写文件
	if err := svc.PrepareForkThread("", next, 0); err != nil {
		t.Fatal(err)
	}
	if err := svc.PrepareForkThread(old, old, 0); err != nil {
		t.Fatal(err)
	}
}

func TestParseDeviceLogin(t *testing.T) {
	raw := json.RawMessage(`{"type":"chatgptDeviceCode","loginId":"login-1","verificationUrl":"https://auth.example/device","userCode":"ABCD-EFGH"}`)
	got, err := parseDeviceLogin(raw)
	if err != nil {
		t.Fatalf("parseDeviceLogin: %v", err)
	}
	if got.loginID != "login-1" || got.verificationURL != "https://auth.example/device" || got.userCode != "ABCD-EFGH" {
		t.Fatalf("parsed = %+v", got)
	}
}

func TestParseDeviceLoginRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"wrong type", `{"type":"chatgpt","loginId":"l","verificationUrl":"https://x","userCode":"c"}`},
		{"missing loginId", `{"type":"chatgptDeviceCode","verificationUrl":"https://x","userCode":"c"}`},
		{"missing verificationUrl", `{"type":"chatgptDeviceCode","loginId":"l","userCode":"c"}`},
		{"missing userCode", `{"type":"chatgptDeviceCode","loginId":"l","verificationUrl":"https://x"}`},
		{"blank userCode", `{"type":"chatgptDeviceCode","loginId":"l","verificationUrl":"https://x","userCode":"   "}`},
		{"invalid json", `{`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseDeviceLogin(json.RawMessage(tc.raw)); err == nil {
				t.Fatalf("期望报错，实际成功: %s", tc.raw)
			}
		})
	}
}

func TestCancelLoginRejectsEmptyLoginID(t *testing.T) {
	svc := NewService("", t.TempDir())
	if err := svc.CancelLogin(context.Background(), "  "); err == nil {
		t.Fatal("空 loginID 应报错")
	}
}

func TestPrepareForkThreadResolvesLastTurnID(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "codexui", "threads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := "11111111-1111-4111-8111-111111111111"
	next := "22222222-2222-4222-8222-222222222222"
	if err := os.WriteFile(filepath.Join(dir, old+".json"), []byte(`{"thread_id":"thread-old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	historyDir := filepath.Join(t.TempDir(), "projects")
	if err := os.MkdirAll(filepath.Join(historyDir, "proj"), 0o700); err != nil {
		t.Fatal(err)
	}
	lines := strings.Join([]string{
		`{"type":"user","message":{"role":"user","content":"第一问"}}`,
		`{"type":"assistant","codex_turn_id":"turn-1","message":{"role":"assistant","content":[]}}`,
		`{"type":"assistant","codex_turn_id":"turn-2","message":{"role":"assistant","content":[]}}`,
		`{"type":"assistant","codex_turn_id":"turn-3","message":{"role":"assistant","content":[]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(historyDir, "proj", old+".jsonl"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := NewService("", home)
	svc.SetHistoryDir(historyDir)
	// atSeq=3 → 复制前 3 行（索引 0..2），最后一个 turn 标记是 turn-2。
	if err := svc.PrepareForkThread(old, next, 3); err != nil {
		t.Fatalf("PrepareForkThread: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, next+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ForkLastTurnID string `json:"fork_last_turn_id"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.ForkLastTurnID != "turn-2" {
		t.Fatalf("fork_last_turn_id = %q, want turn-2", got.ForkLastTurnID)
	}
}

func TestScanForkTurnIDIgnoresCorruptMarker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	body := strings.Join([]string{
		`{"codex_turn_id":"turn-ok"}`,
		`{"codex_turn_id":"bad/../value"}`,
		`{"codex_turn_id":"` + strings.Repeat("x", 200) + `"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := scanForkTurnID(path, 3); got != "turn-ok" {
		t.Fatalf("scanForkTurnID = %q, want turn-ok", got)
	}
	if got := scanForkTurnID(path, 0); got != "" {
		t.Fatalf("limit=0 应返回空，实际 %q", got)
	}
}
