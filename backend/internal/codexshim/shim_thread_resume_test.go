package codexshim

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenThreadResumeFailureDoesNotCreateNewThread(t *testing.T) {
	home := t.TempDir()
	sessionID := "11111111-1111-4111-8111-111111111111"
	dir := filepath.Join(home, "codexui", "threads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	mapPath := filepath.Join(dir, sessionID+".json")
	if err := os.WriteFile(mapPath, []byte(`{"thread_id":"thread-old","cwd":"/ws"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var methods []string
	s := &shim{
		opt:  options{resumeID: sessionID, sessionID: sessionID, cwd: "/ws", permissionMode: "codex:on-request:workspace-write"},
		home: home,
		rpcRequest: func(_ context.Context, method string, _ any) (json.RawMessage, error) {
			methods = append(methods, method)
			if method == "thread/resume" {
				return nil, errors.New("thread not found")
			}
			return nil, errors.New("unexpected rpc: " + method)
		},
	}
	err := s.openThread()
	if err == nil {
		t.Fatal("resume 失败必须报错，不能新建 Thread")
	}
	if len(methods) != 1 || methods[0] != "thread/resume" {
		t.Fatalf("只应尝试 thread/resume，实际调用: %v", methods)
	}
	if got := s.lookupThread(sessionID); got != "thread-old" {
		t.Fatalf("映射被覆盖成了 %q", got)
	}
}

func TestOpenThreadResumeSuccessAdoptsExistingThread(t *testing.T) {
	home := t.TempDir()
	sessionID := "11111111-1111-4111-8111-111111111111"
	dir := filepath.Join(home, "codexui", "threads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sessionID+".json"), []byte(`{"thread_id":"thread-old","cwd":"/ws"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &shim{
		opt:  options{resumeID: sessionID, sessionID: sessionID, cwd: "/ws"},
		home: home,
		rpcRequest: func(_ context.Context, method string, _ any) (json.RawMessage, error) {
			if method != "thread/resume" {
				t.Fatalf("unexpected rpc: %s", method)
			}
			return json.RawMessage(`{"thread":{"id":"thread-old","model":"gpt-5"}}`), nil
		},
	}
	if err := s.openThread(); err != nil {
		t.Fatalf("openThread: %v", err)
	}
	if got := s.currentThreadID(); got != "thread-old" {
		t.Fatalf("thread id = %q", got)
	}
	if got := s.lookupThread(sessionID); got != "thread-old" {
		t.Fatalf("映射 = %q", got)
	}
}
