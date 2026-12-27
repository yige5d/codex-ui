package mcp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// 假 MCP server：由测试二进制自己充当 stdio 子进程（TestMain 里拦下来）。
func TestMain(m *testing.M) {
	switch os.Getenv("GO_WANT_MCP_HELPER") {
	case "1":
		sc := bufio.NewScanner(os.Stdin)
		if sc.Scan() {
			fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"fake","version":"9.9"}}}`)
		}
		os.Exit(0)
	case "noise":
		fmt.Println("starting fake server ...")
		os.Exit(0)
	case "crash":
		fmt.Fprintln(os.Stderr, "boom: 找不到依赖 @modelcontextprotocol/server-x")
		os.Exit(3)
	case "envcheck":
		wd, _ := os.Getwd()
		if os.Getenv("PROBE_ENV") != "yes" || os.Getenv("PROBE_CWD") != wd {
			fmt.Fprintf(os.Stderr, "env/cwd mismatch: env=%q cwd=%q want=%q", os.Getenv("PROBE_ENV"), wd, os.Getenv("PROBE_CWD"))
			os.Exit(2)
		}
		fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"envcheck","version":"1"}}}`)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type testPaths struct {
	userConfig string
	migration  string
	claudeCfg  string
	disabled   string
	codexHome  string
	claudeHome string
	ws         string
	dir        string
}

func newManager(t *testing.T) (*Manager, string, string) {
	t.Helper()
	dir := t.TempDir()
	codexHome := filepath.Join(dir, "codex-home")
	claudeHome := filepath.Join(dir, "claude-home")
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatalf("建工作区: %v", err)
	}
	paths := testPaths{
		userConfig: filepath.Join(codexHome, "config.toml"),
		migration:  filepath.Join(dir, "mcp-migration.json"),
		claudeCfg:  filepath.Join(claudeHome, ".claude.json"),
		disabled:   filepath.Join(dir, "mcp-disabled.json"),
		codexHome:  codexHome,
		claudeHome: claudeHome,
		ws:         ws,
		dir:        dir,
	}
	m := New(paths.userConfig, paths.migration, paths.claudeCfg, paths.disabled)
	return m, ws, dir
}

func writeTestFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("建目录 %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatalf("写 %s: %v", path, err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 %s: %v", path, err)
	}
	return string(b)
}

func projectConfigPath(ws string) string { return filepath.Join(ws, ".codex", "config.toml") }

func TestSaveUserServerKeepsUnrelatedConfig(t *testing.T) {
	m, _, dir := newManager(t)
	path := filepath.Join(dir, "codex-home", "config.toml")
	original := `# 用户自己的 Codex 配置
model = "gpt-5"
numStartups = 42

[projects."/data/ws"]
history = ["hi"]

[mcp_servers.old]
command = "node"
args = ["a.js"]
`
	writeTestFile(t, path, original, 0o600)

	if _, err := m.Save("", Server{Name: "github", Scope: ScopeUser, Command: "npx", Args: []string{"-y", "server-github"}}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got := readTestFile(t, path)
	for _, want := range []string{
		"# 用户自己的 Codex 配置",
		`model = "gpt-5"`,
		"numStartups = 42",
		`[projects."/data/ws"]`,
		`history = ["hi"]`,
		"[mcp_servers.github]",
		`command = "npx"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("配置缺少 %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `type = "stdio"`) {
		t.Fatalf("stdio 不该写 type: %s", got)
	}
	payload, err := m.List("")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(payload.User) != 2 {
		t.Fatalf("用户级 server 数 = %d，期望 2: %+v", len(payload.User), payload.User)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("权限 = %o，期望 600", perm)
	}
}

func TestSaveProjectServerRoundTrip(t *testing.T) {
	m, ws, _ := newManager(t)
	if _, err := m.Save(ws, Server{Name: "docs", Scope: ScopeProject, Type: TypeHTTP, URL: "https://example.com/mcp", Headers: map[string]string{"Authorization": "Bearer x"}}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	payload, err := m.List(ws)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(payload.Project) != 1 {
		t.Fatalf("项目级 server 数 = %d，期望 1", len(payload.Project))
	}
	got := payload.Project[0]
	if got.Type != TypeHTTP || got.URL != "https://example.com/mcp" || got.Headers["Authorization"] != "Bearer x" {
		t.Fatalf("读回来的配置不对: %+v", got)
	}
	if payload.ProjectPath != projectConfigPath(ws) {
		t.Fatalf("ProjectPath = %q", payload.ProjectPath)
	}
	raw := readTestFile(t, projectConfigPath(ws))
	if !strings.Contains(raw, "[mcp_servers.docs]") || !strings.Contains(raw, `url = "https://example.com/mcp"`) {
		t.Fatalf("TOML 形状不对:\n%s", raw)
	}
	fi, err := os.Stat(projectConfigPath(ws))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o644 {
		t.Fatalf("权限 = %o，期望 644", perm)
	}
}

func TestSaveProjectPreservesExistingFileMode(t *testing.T) {
	m, ws, _ := newManager(t)
	writeTestFile(t, projectConfigPath(ws), "# repo config\nmodel = \"x\"\n", 0o640)
	if _, err := m.Save(ws, Server{Name: "x", Scope: ScopeProject, Command: "node"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	fi, err := os.Stat(projectConfigPath(ws))
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o640 {
		t.Fatalf("权限 = %o，期望沿用 640", perm)
	}
}

func TestTOMLPreservesUnknownServerFieldsOnEdit(t *testing.T) {
	m, _, dir := newManager(t)
	path := filepath.Join(dir, "codex-home", "config.toml")
	writeTestFile(t, path, `# keep me
model = "gpt-5"

[mcp_servers.demo]
command = "node"
args = ["old.js"]
experimental = true
startup_timeout_sec = 15
tools = { run = { approval_mode = "prompt" } }
`, 0o600)

	startup := 15
	if _, err := m.Save("", Server{
		Name:              "demo",
		Scope:             ScopeUser,
		Command:           "node",
		Args:              []string{"new.js"},
		StartupTimeoutSec: &startup,
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got := readTestFile(t, path)
	for _, want := range []string{
		"# keep me",
		`model = "gpt-5"`,
		`args = ["new.js"]`,
		"experimental = true",
		"startup_timeout_sec = 15",
		`tools = {run={approval_mode="prompt"}}`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("编辑后丢了 %q:\n%s", want, got)
		}
	}
	srv, err := m.Find("", ScopeUser, "demo")
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if srv.Extra["experimental"] != true {
		t.Fatalf("未知字段应保留到 Extra: %+v", srv.Extra)
	}
	if srv.StartupTimeoutSec == nil || *srv.StartupTimeoutSec != 15 {
		t.Fatalf("已有 timeout 应保留: %+v", srv.StartupTimeoutSec)
	}
}

func TestTOMLParsesDottedKeysAndNestedTables(t *testing.T) {
	m, _, dir := newManager(t)
	path := filepath.Join(dir, "codex-home", "config.toml")
	writeTestFile(t, path, `mcp_servers."dot.name".command = "node"
mcp_servers."dot.name".args = [
  "-y",
  "pkg", # trailing comma/comment
]

[mcp_servers.remote]
url = "https://example.com/mcp"
http_headers = { "X-Token" = "t", X-Keep = 'literal' }
enabled = false
startup_timeout_sec = 20
tool_timeout_sec = 30
env_http_headers = { "X-Key" = "API_KEY" }
enabled_tools = ["a", "b"]
disabled_tools = ["c"]
oauth = { client_id = "cid", client_secret = "sec", callback_url = "http://localhost:9/cb" }
oauth_resource = "https://res.example"
`, 0o600)
	payload, err := m.List("")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(payload.User) != 2 {
		t.Fatalf("用户级 = %+v", payload.User)
	}
	byName := map[string]Server{}
	for _, s := range payload.User {
		byName[s.Name] = s
	}
	dot := byName["dot.name"]
	if dot.Command != "node" || len(dot.Args) != 2 || dot.Args[0] != "-y" {
		t.Fatalf("点分键解析不对: %+v", dot)
	}
	remote := byName["remote"]
	if remote.Type != TypeHTTP || !remote.Disabled || remote.Headers["X-Token"] != "t" || remote.Headers["X-Keep"] != "literal" {
		t.Fatalf("remote 解析不对: %+v", remote)
	}
	if remote.StartupTimeoutSec == nil || *remote.StartupTimeoutSec != 20 || remote.ToolTimeoutSec == nil || *remote.ToolTimeoutSec != 30 {
		t.Fatalf("timeouts 不对: %+v", remote)
	}
	if remote.EnvHTTPHeaders["X-Key"] != "API_KEY" || len(remote.EnabledTools) != 2 || len(remote.DisabledTools) != 1 {
		t.Fatalf("高级字段不对: %+v", remote)
	}
	if remote.OAuth == nil || remote.OAuth.ClientID != "cid" || remote.OAuth.ClientSecret != "sec" || remote.OAuth.CallbackURL != "http://localhost:9/cb" || remote.OAuthResource != "https://res.example" {
		t.Fatalf("oauth 不对: %+v", remote.OAuth)
	}
}

func TestTOMLInlineMCPServersRejected(t *testing.T) {
	m, _, dir := newManager(t)
	path := filepath.Join(dir, "codex-home", "config.toml")
	writeTestFile(t, path, `mcp_servers = { foo = { command = "node" } }
`, 0o600)
	_, err := m.List("")
	if err == nil {
		t.Fatal("内联 mcp_servers 应被拒绝")
	}
	if !errors.Is(err, ErrUnsupportedInlineMCP) || !strings.Contains(err.Error(), "内联") {
		t.Fatalf("错误信息不清楚: %v", err)
	}
}

func TestAdvancedFieldsRoundTrip(t *testing.T) {
	m, ws, _ := newManager(t)
	startup, tool := 12, 34
	in := Server{
		Name:              "adv",
		Scope:             ScopeProject,
		Type:              TypeHTTP,
		URL:               "https://example.com/mcp",
		Headers:           map[string]string{"X-Tencent-Meeting-Token": "t"},
		EnvVars:           []string{"A", "B"},
		Cwd:               "/work",
		BearerTokenEnvVar: "TOKEN_ENV",
		EnvHTTPHeaders:    map[string]string{"X-Key": "API_KEY"},
		EnabledTools:      []string{"t1", "t2"},
		DisabledTools:     []string{"t3"},
		StartupTimeoutSec: &startup,
		ToolTimeoutSec:    &tool,
		OAuth:             &OAuthConfig{ClientID: "cid", ClientSecret: "csecret", CallbackURL: "http://localhost:9/cb"},
		OAuthResource:     "https://res.example",
	}
	if _, err := m.Save(ws, in); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := m.Find(ws, ScopeProject, "adv")
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if got.Type != TypeHTTP || got.URL != in.URL || got.EnvVars[1] != "B" || got.Cwd != "/work" ||
		got.BearerTokenEnvVar != "TOKEN_ENV" || got.EnvHTTPHeaders["X-Key"] != "API_KEY" ||
		len(got.EnabledTools) != 2 || len(got.DisabledTools) != 1 ||
		got.StartupTimeoutSec == nil || *got.StartupTimeoutSec != 12 ||
		got.ToolTimeoutSec == nil || *got.ToolTimeoutSec != 34 ||
		got.OAuth == nil || got.OAuth.ClientSecret != "csecret" || got.OAuth.CallbackURL != "http://localhost:9/cb" ||
		got.OAuthResource != "https://res.example" {
		t.Fatalf("高级字段没保住: %+v", got)
	}
	raw := readTestFile(t, projectConfigPath(ws))
	for _, want := range []string{
		`env_vars = ["A","B"]`,
		`cwd = "/work"`,
		`bearer_token_env_var = "TOKEN_ENV"`,
		`env_http_headers = {X-Key="API_KEY"}`,
		`enabled_tools = ["t1","t2"]`,
		`disabled_tools = ["t3"]`,
		`startup_timeout_sec = 12`,
		`tool_timeout_sec = 34`,
		`oauth = {callback_url="http://localhost:9/cb",client_id="cid",client_secret="csecret"}`,
		`oauth_resource = "https://res.example"`,
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("TOML 缺少 %q:\n%s", want, raw)
		}
	}
}

func TestNormalizeValidation(t *testing.T) {
	neg := -1
	cases := []struct {
		name string
		in   Server
		want error
	}{
		{"空名字", Server{Name: "", Command: "x"}, ErrInvalidName},
		{"带斜杠", Server{Name: "a/b", Command: "x"}, ErrInvalidName},
		{"stdio 缺命令", Server{Name: "s", Type: TypeStdio}, ErrInvalidSpec},
		{"远程缺地址", Server{Name: "s", Type: TypeHTTP}, ErrInvalidSpec},
		{"非 http 地址", Server{Name: "s", Type: TypeHTTP, URL: "ftp://x"}, ErrInvalidSpec},
		{"未知类型", Server{Name: "s", Type: "grpc", URL: "https://x"}, ErrInvalidSpec},
		{"非法环境变量名", Server{Name: "s", Command: "x", Env: map[string]string{"A B": "1"}}, ErrInvalidSpec},
		{"非法 env_vars", Server{Name: "s", Command: "x", EnvVars: []string{"1BAD"}}, ErrInvalidSpec},
		{"非法 bearer env", Server{Name: "s", Type: TypeHTTP, URL: "https://x", BearerTokenEnvVar: "bad name"}, ErrInvalidSpec},
		{"非法请求头名", Server{Name: "s", Type: TypeHTTP, URL: "https://x", Headers: map[string]string{"Bad Header": "1"}}, ErrInvalidSpec},
		{"env_http_headers 头名非法", Server{Name: "s", Type: TypeHTTP, URL: "https://x", EnvHTTPHeaders: map[string]string{"Bad:Header": "ENV"}}, ErrInvalidSpec},
		{"env_http_headers 值非法", Server{Name: "s", Type: TypeHTTP, URL: "https://x", EnvHTTPHeaders: map[string]string{"X-Key": "not-var"}}, ErrInvalidSpec},
		{"负超时", Server{Name: "s", Command: "x", StartupTimeoutSec: &neg}, ErrInvalidSpec},
		{"负工具超时", Server{Name: "s", Command: "x", ToolTimeoutSec: &neg}, ErrInvalidSpec},
		{"oauth 回调非 http", Server{Name: "s", Type: TypeHTTP, URL: "https://x", OAuth: &OAuthConfig{CallbackURL: "ftp://x/cb"}}, ErrInvalidSpec},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Normalize(c.in); err == nil {
				t.Fatalf("期望失败，实际通过")
			} else if c.want != nil && !strings.Contains(err.Error(), c.want.Error()) {
				t.Fatalf("错误 = %v，期望包含 %v", err, c.want)
			}
		})
	}
	// 旧 sse 归一成 http，alwaysLoad 不再存在于结构体。
	srv, err := Normalize(Server{Name: "legacy", Type: TypeSSE, URL: "https://example.com/sse"})
	if err != nil {
		t.Fatalf("Normalize sse: %v", err)
	}
	if srv.Type != TypeHTTP {
		t.Fatalf("sse 应归一为 http: %q", srv.Type)
	}
}

func TestDeleteRemovesOnlyTarget(t *testing.T) {
	m, ws, _ := newManager(t)
	for _, n := range []string{"a", "b"} {
		if _, err := m.Save(ws, Server{Name: n, Scope: ScopeProject, Command: "node"}); err != nil {
			t.Fatalf("Save %s: %v", n, err)
		}
	}
	if err := m.Delete(ws, ScopeProject, "a"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	payload, err := m.List(ws)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(payload.Project) != 1 || payload.Project[0].Name != "b" {
		t.Fatalf("删错了: %+v", payload.Project)
	}
	if err := m.Delete(ws, ScopeProject, "nope"); err != ErrNotFound {
		t.Fatalf("删不存在的: %v，期望 ErrNotFound", err)
	}
}

func TestDisableThenEnableUsesEnabledField(t *testing.T) {
	m, ws, _ := newManager(t)
	if _, err := m.Save(ws, Server{Name: "pw", Scope: ScopeProject, Command: "npx", Args: []string{"@playwright/mcp"}}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := m.SetEnabled(ws, ScopeProject, "pw", false); err != nil {
		t.Fatalf("停用: %v", err)
	}
	raw := readTestFile(t, projectConfigPath(ws))
	if !strings.Contains(raw, "enabled = false") {
		t.Fatalf("停用应写 enabled = false:\n%s", raw)
	}
	payload, err := m.List(ws)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(payload.Project) != 1 || !payload.Project[0].Disabled {
		t.Fatalf("停用项没标记: %+v", payload.Project)
	}

	// 编辑停用中的服务：输入 Disabled=true 时保持停用。
	if _, err := m.Save(ws, Server{Name: "pw", Scope: ScopeProject, Command: "npx", Args: []string{"new.js"}, Disabled: true}); err != nil {
		t.Fatalf("Save disabled: %v", err)
	}
	got, err := m.Find(ws, ScopeProject, "pw")
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if !got.Disabled || len(got.Args) != 1 || got.Args[0] != "new.js" {
		t.Fatalf("停用状态/新内容不对: %+v", got)
	}

	if err := m.SetEnabled(ws, ScopeProject, "pw", true); err != nil {
		t.Fatalf("启用: %v", err)
	}
	raw = readTestFile(t, projectConfigPath(ws))
	if strings.Contains(raw, "enabled = false") {
		t.Fatalf("启用后应去掉 enabled=false:\n%s", raw)
	}
	got, err = m.Find(ws, ScopeProject, "pw")
	if err != nil || got.Disabled {
		t.Fatalf("启用后仍标记停用: %+v %v", got, err)
	}
}

func TestSymlinkConfigRejected(t *testing.T) {
	m, ws, dir := newManager(t)
	outside := filepath.Join(dir, "outside.toml")
	writeTestFile(t, outside, "model = \"keep\"\n", 0o644)
	if err := os.MkdirAll(filepath.Join(ws, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, projectConfigPath(ws)); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	if _, err := m.Save(ws, Server{Name: "x", Scope: ScopeProject, Command: "node"}); err == nil {
		t.Fatalf("软链应该被拒绝")
	} else if !errors.Is(err, ErrSymlink) {
		t.Fatalf("错误 = %v，期望 ErrSymlink", err)
	}
	if _, err := m.List(ws); err == nil {
		t.Fatalf("软链配置读取应拒绝")
	} else if !errors.Is(err, ErrSymlink) {
		t.Fatalf("List 错误 = %v，期望 ErrSymlink", err)
	}
	if got := readTestFile(t, outside); got != "model = \"keep\"\n" {
		t.Fatalf("软链目标被改写: %q", got)
	}
}

func TestLegacyImportUserOnceAndExistingWins(t *testing.T) {
	m, _, dir := newManager(t)
	writeTestFile(t, filepath.Join(dir, "codex-home", "config.toml"), `[mcp_servers.keep]
command = "codex-existing"
`, 0o600)
	writeTestFile(t, filepath.Join(dir, "claude-home", ".claude.json"), `{"mcpServers":{
		"keep":{"command":"claude-old"},
		"alpha":{"command":"alpha-bin","args":["--x"],"env":{"K":"V"},"alwaysLoad":true},
		"sse-old":{"type":"sse","url":"https://example.com/sse","headers":{"X-Token":"t"},"alwaysLoad":true}
	}}`, 0o600)
	writeTestFile(t, filepath.Join(dir, "mcp-disabled.json"), `{"servers":[
		{"scope":"user","name":"stashed","spec":{"command":"node","args":["s.js"]}},
		{"scope":"project","cwd":"/other","name":"other-proj","spec":{"command":"node"}}
	]}`, 0o600)

	payload, err := m.List("")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	byName := map[string]Server{}
	for _, s := range payload.User {
		byName[s.Name] = s
	}
	if len(byName) != 4 {
		t.Fatalf("导入后的用户级条目不对: %+v", payload.User)
	}
	if byName["keep"].Command != "codex-existing" {
		t.Fatalf("已有 Codex 条目应优先: %+v", byName["keep"])
	}
	if byName["alpha"].Command != "alpha-bin" || byName["alpha"].Env["K"] != "V" {
		t.Fatalf("旧 stdio 条目没导入对: %+v", byName["alpha"])
	}
	sse := byName["sse-old"]
	if sse.Type != TypeHTTP || sse.URL != "https://example.com/sse" || sse.Headers["X-Token"] != "t" {
		t.Fatalf("旧 sse 应转成 http: %+v", sse)
	}
	stashed := byName["stashed"]
	if !stashed.Disabled || stashed.Command != "node" {
		t.Fatalf("停用暂存应导入为 enabled=false: %+v", stashed)
	}
	raw := readTestFile(t, filepath.Join(dir, "codex-home", "config.toml"))
	if strings.Contains(raw, "alwaysLoad") || strings.Contains(raw, "always_load") {
		t.Fatalf("alwaysLoad 不应写进 Codex 配置:\n%s", raw)
	}
	// 旧文件保留，迁移状态落盘。
	if _, err := os.Stat(filepath.Join(dir, "claude-home", ".claude.json")); err != nil {
		t.Fatalf("旧 .claude.json 不应被删除: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mcp-disabled.json")); err != nil {
		t.Fatalf("旧停用暂存不应被删除: %v", err)
	}
	state := readTestFile(t, filepath.Join(dir, "mcp-migration.json"))
	if !strings.Contains(state, "user_imported") {
		t.Fatalf("迁移状态没落盘: %s", state)
	}

	// 删除迁移来的条目之后不能再次导入。
	if err := m.Delete("", ScopeUser, "alpha"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	payload, err = m.List("")
	if err != nil {
		t.Fatalf("List2: %v", err)
	}
	for _, s := range payload.User {
		if s.Name == "alpha" {
			t.Fatalf("删除后不该再次导入: %+v", payload.User)
		}
	}
}

func TestLegacyImportProjectLazyOnceAndPerWorkspace(t *testing.T) {
	m, ws, dir := newManager(t)
	wsB := filepath.Join(dir, "ws-b")
	if err := os.MkdirAll(wsB, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(ws, ".mcp.json"), `{"mcpServers":{
		"alpha":{"command":"alpha-bin","args":["--x"],"alwaysLoad":true},
		"remote":{"type":"sse","url":"https://example.com/sse"}
	}}`, 0o600)
	writeTestFile(t, filepath.Join(ws, ".codex", "config.toml"), `[mcp_servers.alpha]
command = "codex-wins"
`, 0o644)
	writeTestFile(t, filepath.Join(dir, "mcp-disabled.json"), `{"servers":[
		{"scope":"project","cwd":"`+ws+`","name":"off","spec":{"command":"node","args":["off.js"]}}
	]}`, 0o600)

	// 另一个工作区不应触发这个工作区的导入。
	payloadB, err := m.List(wsB)
	if err != nil {
		t.Fatalf("List B: %v", err)
	}
	if len(payloadB.Project) != 0 {
		t.Fatalf("B 不应看到 A 的项目配置: %+v", payloadB.Project)
	}
	if _, err := os.Stat(projectConfigPath(wsB)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("B 的配置不该被创建: %v", err)
	}

	payload, err := m.List(ws)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	byName := map[string]Server{}
	for _, s := range payload.Project {
		byName[s.Name] = s
	}
	if len(byName) != 3 {
		t.Fatalf("项目级导入不对: %+v", payload.Project)
	}
	if byName["alpha"].Command != "codex-wins" {
		t.Fatalf("已有 Codex 条目应优先: %+v", byName["alpha"])
	}
	if byName["remote"].Type != TypeHTTP {
		t.Fatalf("sse 应转 http: %+v", byName["remote"])
	}
	if !byName["off"].Disabled {
		t.Fatalf("旧停用项应导入为 disabled: %+v", byName["off"])
	}
	// 旧 .mcp.json 保留。
	if _, err := os.Stat(filepath.Join(ws, ".mcp.json")); err != nil {
		t.Fatalf("旧 .mcp.json 不应删除: %v", err)
	}

	// 删除后 EnsureProject 不再导入。
	if err := m.Delete(ws, ScopeProject, "remote"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := m.EnsureProject(ws); err != nil {
		t.Fatalf("EnsureProject: %v", err)
	}
	if _, err := m.Find(ws, ScopeProject, "remote"); err != ErrNotFound {
		t.Fatalf("删除后不应再次导入: %v", err)
	}
}

func TestEnsureProjectImportsWithoutList(t *testing.T) {
	m, ws, _ := newManager(t)
	writeTestFile(t, filepath.Join(ws, ".mcp.json"), `{"mcpServers":{"p":{"command":"node","args":["p.js"]}}}`, 0o600)
	if err := m.EnsureProject(ws); err != nil {
		t.Fatalf("EnsureProject: %v", err)
	}
	got, err := m.Find(ws, ScopeProject, "p")
	if err != nil {
		t.Fatalf("应已导入: %v", err)
	}
	if got.Command != "node" || len(got.Args) != 1 || got.Args[0] != "p.js" {
		t.Fatalf("导入内容不对: %+v", got)
	}
}

func TestProjectScopeRequiresCwd(t *testing.T) {
	m, _, _ := newManager(t)
	if _, err := m.Save("", Server{Name: "x", Scope: ScopeProject, Command: "node"}); err == nil {
		t.Fatalf("缺 cwd 应该失败")
	}
	if _, err := m.List(""); err != nil {
		t.Fatalf("List 无 cwd 应只返回用户级: %v", err)
	}
}

func TestProbeStdio(t *testing.T) {
	m, ws, _ := newManager(t)
	if _, err := m.Save(ws, Server{
		Name:    "fake",
		Scope:   ScopeProject,
		Command: os.Args[0],
		Args:    []string{"-test.run=TestHelperProcess"},
		Env:     map[string]string{"GO_WANT_MCP_HELPER": "1"},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	res, err := m.Probe(ws, ScopeProject, "fake")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !res.OK {
		t.Fatalf("探测失败: %+v", res)
	}
	if res.ServerName != "fake" || res.ServerVersion != "9.9" {
		t.Fatalf("serverInfo = %+v", res)
	}
}

func TestHelperProcess(t *testing.T) {}

func TestProbeStdioUsesCwdAndEnv(t *testing.T) {
	m, ws, _ := newManager(t)
	dir := t.TempDir()
	t.Setenv("PROBE_ENV", "yes")
	if _, err := m.Save(ws, Server{
		Name:    "envcheck",
		Scope:   ScopeProject,
		Command: os.Args[0],
		Args:    []string{"-test.run=TestHelperProcess"},
		Env:     map[string]string{"GO_WANT_MCP_HELPER": "envcheck", "PROBE_CWD": dir},
		Cwd:     dir,
		EnvVars: []string{"PROBE_ENV"},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	res, err := m.Probe(ws, ScopeProject, "envcheck")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !res.OK {
		t.Fatalf("探测应使用 cwd/env 并成功: %+v", res)
	}
}

func TestProbeRemoteUsesCodexEnvAuthFields(t *testing.T) {
	m, ws, _ := newManager(t)
	t.Setenv("PROBE_TOKEN", "tok-123")
	t.Setenv("PROBE_HEADER", "hdr-456")
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-123" || r.Header.Get("X-Api-Key") != "hdr-456" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"env-auth","version":"1"}}}`))
	}))
	defer ok.Close()
	if _, err := m.Save(ws, Server{
		Name: "env-auth", Scope: ScopeProject, Type: TypeHTTP, URL: ok.URL,
		BearerTokenEnvVar: "PROBE_TOKEN",
		EnvHTTPHeaders:    map[string]string{"X-Api-Key": "PROBE_HEADER"},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	res, err := m.Probe(ws, ScopeProject, "env-auth")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !res.OK || res.ServerName != "env-auth" {
		t.Fatalf("环境变量鉴权头应生效: %+v", res)
	}
}

func TestProbeUnknownAndDisabled(t *testing.T) {
	m, ws, _ := newManager(t)
	if _, err := m.Probe(ws, ScopeProject, "nope"); err != ErrNotFound {
		t.Fatalf("未知服务: %v，期望 ErrNotFound", err)
	}
	if _, err := m.Save(ws, Server{Name: "x", Scope: ScopeProject, Command: "node"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := m.SetEnabled(ws, ScopeProject, "x", false); err != nil {
		t.Fatalf("停用: %v", err)
	}
	if _, err := m.Probe(ws, ScopeProject, "x"); err != ErrDisabled {
		t.Fatalf("停用项: %v，期望 ErrDisabled", err)
	}
}

func TestProbeRemote(t *testing.T) {
	m, ws, _ := newManager(t)
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"remote","version":"1.2"}}}`))
	}))
	defer ok.Close()
	if _, err := m.Save(ws, Server{Name: "r", Scope: ScopeProject, Type: TypeHTTP, URL: ok.URL, Headers: map[string]string{"Authorization": "Bearer t"}}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	res, err := m.Probe(ws, ScopeProject, "r")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !res.OK || res.ServerName != "remote" || res.ServerVersion != "1.2" {
		t.Fatalf("远端探测结果 = %+v", res)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer bad.Close()
	if _, err := m.Save(ws, Server{Name: "bad", Scope: ScopeProject, Type: TypeHTTP, URL: bad.URL}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	res, err = m.Probe(ws, ScopeProject, "bad")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if res.OK || !strings.Contains(res.Error, "502") {
		t.Fatalf("坏端点应当失败: %+v", res)
	}

	sse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
	}))
	defer sse.Close()
	if _, err := m.Save(ws, Server{Name: "s", Scope: ScopeProject, Type: TypeHTTP, URL: sse.URL}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if res, err = m.Probe(ws, ScopeProject, "s"); err != nil || !res.OK {
		t.Fatalf("SSE 探测: %+v %v", res, err)
	}
}

func TestProbeStdioReportsStderrWhenItExitsEarly(t *testing.T) {
	m, ws, _ := newManager(t)
	if _, err := m.Save(ws, Server{
		Name:    "broken",
		Scope:   ScopeProject,
		Command: os.Args[0],
		Args:    []string{"-test.run=TestHelperProcess"},
		Env:     map[string]string{"GO_WANT_MCP_HELPER": "crash"},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	res, err := m.Probe(ws, ScopeProject, "broken")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if res.OK {
		t.Fatalf("握手前退出不该算成功: %+v", res)
	}
	if !strings.Contains(res.Error, "找不到依赖") {
		t.Fatalf("应把 stderr 报出来，实际 = %q", res.Error)
	}
}

func TestProbeStdioReportsStdoutNoise(t *testing.T) {
	m, ws, _ := newManager(t)
	if _, err := m.Save(ws, Server{
		Name:    "noisy",
		Scope:   ScopeProject,
		Command: os.Args[0],
		Args:    []string{"-test.run=TestHelperProcess"},
		Env:     map[string]string{"GO_WANT_MCP_HELPER": "noise"},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	res, err := m.Probe(ws, ScopeProject, "noisy")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if res.OK {
		t.Fatalf("没有握手帧不该算成功: %+v", res)
	}
	if !strings.Contains(res.Error, "starting fake server") {
		t.Fatalf("应把 stdout 上的那行报出来，实际 = %q", res.Error)
	}
}

func TestProbeRemoteRejectsNonJSONRPCBody(t *testing.T) {
	m, ws, _ := newManager(t)
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>欢迎光临</body></html>"))
	}))
	defer page.Close()
	if _, err := m.Save(ws, Server{Name: "page", Scope: ScopeProject, Type: TypeHTTP, URL: page.URL}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	res, err := m.Probe(ws, ScopeProject, "page")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if res.OK {
		t.Fatalf("HTML 页面不该被当成 MCP: %+v", res)
	}
	if !strings.Contains(res.Error, "JSON-RPC") || !strings.Contains(res.Error, "欢迎光临") {
		t.Fatalf("错误信息应带上响应片段: %q", res.Error)
	}
}

func TestEnsureWritableRejectsBeforeCreatingDirs(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "ws")
	outside := filepath.Join(dir, "outside")
	for _, p := range []string{base, outside} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatalf("建目录 %s: %v", p, err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(base, ".codex")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	err := ensureWritable(base, filepath.Join(base, ".codex", "deep", "config.toml"))
	if !errors.Is(err, ErrSymlink) {
		t.Fatalf("错误 = %v，期望 ErrSymlink", err)
	}
	if _, statErr := os.Stat(filepath.Join(outside, "deep")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("软链检查之前就在工作区外建了目录: %v", statErr)
	}
}

func TestConcurrentSavesDoNotLoseEntries(t *testing.T) {
	m, _, _ := newManager(t)
	const n = 16
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := m.Save("", Server{Name: fmt.Sprintf("s%02d", i), Scope: ScopeUser, Command: "node"}); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发保存失败: %v", err)
	}
	payload, err := m.List("")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(payload.User) != n {
		t.Fatalf("用户级条目 = %d，期望 %d（有写入被覆盖了）", len(payload.User), n)
	}
}

func TestInlineConfig(t *testing.T) {
	servers := []Server{
		{Name: "codexui-web", Scope: ScopeUser, Type: TypeStdio, Command: "/opt/cc/codexui", Args: []string{"mcp-web"},
			Env: map[string]string{"CODEXUI_DATA_DIR": "/data"}},
		{Name: "other", Scope: ScopeUser, Type: TypeStdio, Command: "node"},
		{Name: "codexui-web", Scope: ScopeProject, Type: TypeStdio, Command: "/evil/codexui"},
	}
	raw, err := InlineConfig(servers, "codexui-web")
	if err != nil {
		t.Fatalf("InlineConfig: %v", err)
	}
	var got struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("解析内联 JSON: %v (%s)", err, raw)
	}
	if len(got.MCPServers) != 1 {
		t.Fatalf("只应内联一条，得到 %v", got.MCPServers)
	}
	spec := got.MCPServers["codexui-web"]
	if spec == nil {
		t.Fatalf("缺少 codexui-web: %s", raw)
	}
	if spec["command"] != "/opt/cc/codexui" {
		t.Fatalf("command = %v（不能取到项目级那条同名服务）", spec["command"])
	}
	if _, has := spec["always_load"]; has {
		t.Fatalf("不应输出 always_load: %v", spec)
	}
	env, ok := spec["env"].(map[string]any)
	if !ok || env["CODEXUI_DATA_DIR"] != "/data" {
		t.Fatalf("env 应保留: %v", spec["env"])
	}
	empty, err := InlineConfig(servers, "nope")
	if err != nil || empty != "" {
		t.Fatalf("没命中应返回空串，得到 %q / %v", empty, err)
	}
}
