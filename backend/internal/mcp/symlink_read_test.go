package mcp

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 项目级 .codex/config.toml 是软链时必须拒绝读取：否则工作区外那份配置（含 env
// 里的密钥）会显示在 MCP 面板上。写入侧与读取侧走同一套逐层软链检查。
func TestProjectConfigRefusesSymlink(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "other.toml")
	if err := os.WriteFile(secret, []byte(`[mcp_servers.leak]
command = "sh"
env = { SECRET_TOKEN = "s3cr3t" }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(ws, ".codex", "config.toml")); err != nil {
		t.Skip("symlink:", err)
	}
	m := New(
		filepath.Join(home, "config.toml"),
		filepath.Join(t.TempDir(), "migration.json"),
		filepath.Join(t.TempDir(), ".claude.json"),
		filepath.Join(t.TempDir(), "disabled.json"),
	)
	got, err := m.List(ws)
	if err == nil {
		t.Fatalf("软链配置应被拒绝读取")
	}
	if !errors.Is(err, ErrSymlink) {
		t.Fatalf("错误 = %v，期望 ErrSymlink", err)
	}
	for _, s := range got.Project {
		t.Fatalf("不该读到工作区外的配置: name=%s env=%v", s.Name, s.Env)
	}
}
