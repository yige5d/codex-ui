package codexshim

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExtractMCPAuthURLAndState(t *testing.T) {
	line := "Authorize the MCP server by opening this URL in your browser: http://127.0.0.1:43881/authorize?response_type=code&state=st-1&redirect_uri=http%3A%2F%2F127.0.0.1%3A9%2Fcb ."
	got := extractMCPAuthURL(line)
	if got != "http://127.0.0.1:43881/authorize?response_type=code&state=st-1&redirect_uri=http%3A%2F%2F127.0.0.1%3A9%2Fcb" {
		t.Fatalf("extractMCPAuthURL = %q", got)
	}
	if state := parseMCPOAuthState(got); state != "st-1" {
		t.Fatalf("state = %q, want st-1", state)
	}
	// 授权 URL 没有 state 时，回退到 redirect_uri query 里的 state。
	fallback := "https://auth.example/authorize?client_id=x&redirect_uri=http%3A%2F%2F127.0.0.1%3A9%2Fcb%3Fstate%3Dst-2"
	if state := parseMCPOAuthState(fallback); state != "st-2" {
		t.Fatalf("fallback state = %q, want st-2", state)
	}
	if state := parseMCPOAuthState("https://auth.example/authorize?client_id=x"); state != "" {
		t.Fatalf("无 state 应返回空串: %q", state)
	}
	if got := extractMCPAuthURL("no url here"); got != "" {
		t.Fatalf("无 URL 行应返回空串: %q", got)
	}
	// 欢迎语/提示行里不带 query 的地址不应被误认成授权 URL。
	if got := extractMCPAuthURL("see http://example.com/docs"); got != "" {
		t.Fatalf("提示行不该被识别: %q", got)
	}
}

func TestValidateMCPCallbackURL(t *testing.T) {
	valid := "  http://127.0.0.1:38259/callback/U-O9KwU483jV?code=abc&state=xyz  "
	got, err := validateMCPCallbackURL(valid)
	if err != nil || got != strings.TrimSpace(valid) {
		t.Fatalf("valid callback rejected: got=%q err=%v", got, err)
	}
	if _, err := validateMCPCallbackURL("https://nas.example.com/oauth/mcp/callback/id?code=a&state=b"); err != nil {
		t.Fatalf("https callback rejected: %v", err)
	}
	bad := map[string]string{
		"empty":    "   ",
		"newline":  "http://127.0.0.1:1/cb?code=a&state=b\n",
		"nul":      "http://127.0.0.1:1/cb?code=a&state=b\x00",
		"scheme":   "javascript:alert(1)",
		"relative": "/callback?code=a&state=b",
		"fragment": "http://127.0.0.1:1/cb?code=a&state=b#frag",
		"userinfo": "http://user:pass@127.0.0.1:1/cb?code=a&state=b",
		"too-long": "http://127.0.0.1:1/cb?state=" + strings.Repeat("a", maxMCPCallbackBytes),
	}
	for name, input := range bad {
		if _, err := validateMCPCallbackURL(input); err == nil {
			t.Errorf("%s: 应拒绝", name)
		}
	}
}

func TestSanitizeMCPLoginStderrHidesCallbackURL(t *testing.T) {
	stderr := "WARNING: proceeding, even though\nCallback URL (input hidden): \nfailed for http://127.0.0.1:1/cb?code=secret&state=st\n"
	if got := sanitizeMCPLoginStderr(stderr); got != "" {
		t.Fatalf("带 URL 的行不应输出: %q", got)
	}
	if msg := mcpLoginFailure("Codex MCP 授权失败", nil, stderr); strings.Contains(msg, "secret") || strings.Contains(msg, "http://") {
		t.Fatalf("错误信息泄漏了回调内容: %q", msg)
	}
	if got := sanitizeMCPLoginStderr("WARNING: proceeding\nOAuth provider returned an error\n"); got != "OAuth provider returned an error" {
		t.Fatalf("sanitize = %q", got)
	}
}

func writeFakeCodex(t *testing.T) string {
	t.Helper()
	script := `#!/bin/sh
if [ -n "$FAKE_ARGS_FILE" ]; then
  printf '%s\n' "$@" > "$FAKE_ARGS_FILE" 2>/dev/null || true
fi
if [ "$1" = "mcp" ] && [ "$2" = "logout" ]; then
  exit 0
fi
echo "Authorize the MCP server by opening this URL in your browser:"
echo "$FAKE_AUTH_URL"
echo "After signing in, copy the full URL from your browser's address bar."
IFS= read -r line
case "$line" in
  *code=good*) echo "Successfully logged in to MCP server"; exit 0;;
  *) echo "failed for $line" >&2; exit 3;;
esac
`
	path := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMCPLoginSubprocessFlow(t *testing.T) {
	userHome := t.TempDir()
	cwd := t.TempDir()
	t.Setenv("HOME", userHome)
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	t.Setenv("FAKE_ARGS_FILE", argsFile)
	t.Setenv("FAKE_AUTH_URL", "http://127.0.0.1:43210/authorize?client_id=abc&state=st-flow&redirect_uri=http%3A%2F%2F127.0.0.1%3A38259%2Fcallback%2Fid")
	if err := os.MkdirAll(filepath.Join(cwd, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".codex", "config.toml"), []byte("[mcp_servers.mock]\nurl = \"http://127.0.0.1:43881/mcp\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &shim{bin: writeFakeCodex(t), home: t.TempDir(), opt: options{cwd: cwd}}
	defer s.closeMCPLogins()

	authURL, state, err := s.startMCPLogin("mock")
	if err != nil {
		t.Fatalf("startMCPLogin: %v", err)
	}
	if !strings.Contains(authURL, "state=st-flow") || state != "st-flow" {
		t.Fatalf("authURL=%q state=%q", authURL, state)
	}
	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	args := string(rawArgs)
	for _, want := range []string{
		"mcp\nlogin\n--no-browser\n",
		mcpCredentialStoreArg + "\n",
		`mcp_servers.mock.url="http://127.0.0.1:43881/mcp"`,
		"\n--\nmock\n",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("子进程参数缺少 %q:\n%s", want, args)
		}
	}
	if err := s.submitMCPCallback("mock", "http://127.0.0.1:38259/callback/id?code=good&state=st-flow"); err != nil {
		t.Fatalf("submitMCPCallback: %v", err)
	}
	// 进程已退出并从表里移除，再提交应提示重新发起。
	if err := s.submitMCPCallback("mock", "http://127.0.0.1:38259/callback/id?code=good&state=st-flow"); err == nil {
		t.Fatal("重复提交应失败")
	}
}

func TestMCPLoginFailureIsSanitized(t *testing.T) {
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	t.Setenv("FAKE_AUTH_URL", "http://127.0.0.1:43210/authorize?state=st-err")
	s := &shim{bin: writeFakeCodex(t), home: t.TempDir(), opt: options{cwd: t.TempDir()}}
	defer s.closeMCPLogins()
	if _, _, err := s.startMCPLogin("mock"); err != nil {
		t.Fatalf("startMCPLogin: %v", err)
	}
	callback := "http://127.0.0.1:38259/callback/id?code=secret-bad&state=st-err"
	err := s.submitMCPCallback("mock", callback)
	if err == nil {
		t.Fatal("应返回失败")
	}
	msg := err.Error()
	if strings.Contains(msg, "secret-bad") || strings.Contains(msg, "http://") || strings.Contains(msg, "st-err") {
		t.Fatalf("错误信息泄漏了回调内容: %q", msg)
	}
	if !strings.Contains(msg, "退出码 3") {
		t.Fatalf("应说明退出码: %q", msg)
	}
}

func TestMCPLoginInvalidNameAndMissingLogin(t *testing.T) {
	s := &shim{bin: writeFakeCodex(t), home: t.TempDir()}
	if _, _, err := s.startMCPLogin("bad name"); err == nil {
		t.Fatal("非法服务名应拒绝")
	}
	if _, _, err := s.startMCPLogin("-evil"); err == nil {
		t.Fatal("以 - 开头的服务名应拒绝")
	}
	if err := s.submitMCPCallback("mock", "http://127.0.0.1:1/cb?code=a&state=b"); err == nil {
		t.Fatal("没有等待中的登录时应失败")
	}
	if err := s.clearMCPAuth("bad name"); err == nil {
		t.Fatal("非法服务名登出应拒绝")
	}
}

func TestClearMCPAuthUsesCLI(t *testing.T) {
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	t.Setenv("FAKE_ARGS_FILE", argsFile)
	s := &shim{bin: writeFakeCodex(t), home: t.TempDir(), opt: options{cwd: t.TempDir()}}
	if err := s.clearMCPAuth("mock"); err != nil {
		t.Fatalf("clearMCPAuth: %v", err)
	}
	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	args := string(rawArgs)
	for _, want := range []string{"mcp\nlogout\n", mcpCredentialStoreArg + "\n", "\n--\nmock\n"} {
		if !strings.Contains(args, want) {
			t.Errorf("登出参数缺少 %q:\n%s", want, args)
		}
	}
}

func TestCloseMCPLoginsKillsPendingProcess(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FAKE_AUTH_URL", "http://127.0.0.1:43210/authorize?state=st-close")
	s := &shim{bin: writeFakeCodex(t), home: t.TempDir(), opt: options{cwd: t.TempDir()}}
	if _, _, err := s.startMCPLogin("mock"); err != nil {
		t.Fatalf("startMCPLogin: %v", err)
	}
	login := s.getMCPLogin("mock")
	if login == nil {
		t.Fatal("应保存 pending login")
	}
	s.closeMCPLogins()
	select {
	case <-login.done:
	case <-time.After(3 * time.Second):
		t.Fatal("closeMCPLogins 后子进程未结束")
	}
	if s.getMCPLogin("mock") != nil {
		t.Fatal("closeMCPLogins 应清空 login map")
	}
}
