package codexshim

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestThreadConfigProviderAndMCPServers(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANTHROPIC_BASE_URL", "https://gw.example/anthropic")
	t.Setenv("ANTHROPIC_API_KEY", "test-api-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("ANTHROPIC_MODEL", "model-a")
	t.Setenv("CODEXUI_CODEX_WIRE_API", "chat")
	t.Setenv("CLAUDE_CODE_MAX_CONTEXT_TOKENS", "128000")
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers":{
		"useronly":{"command":"from-user"}
	}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".codex", "config.toml"), []byte(`[mcp_servers.alpha]
command = "alpha-bin"
args = ["--x"]
env = { K = "V" }
startup_timeout_sec = 20

[mcp_servers.shared]
command = "from-project"

[mcp_servers.remote]
url = "http://127.0.0.1:9999/mcp"
http_headers = { X-Token = "t" }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &shim{opt: options{cwd: ws, model: "model-a", allowedTools: []string{"mcp__alpha__run", "mcp__remote__*"}}}
	if _, used := s.applyUIProvider(); !used {
		t.Fatal("应识别为 UI 提供商")
	}
	cfg := s.threadConfig()
	if cfg["model_provider"] != "ui" || cfg["model"] != "model-a" {
		t.Fatalf("provider/model 配置不对: %+v", cfg)
	}
	if cfg["model_context_window"] != 128000 {
		t.Fatalf("context window = %v", cfg["model_context_window"])
	}
	providers, _ := cfg["model_providers"].(map[string]any)
	ui, _ := providers["ui"].(map[string]any)
	if ui["base_url"] != "https://gw.example/anthropic/v1" || ui["wire_api"] != "chat" {
		t.Fatalf("provider 配置不对: %+v", ui)
	}
	headers, _ := ui["http_headers"].(map[string]string)
	if headers["Authorization"] != "Bearer test-api-key" || headers["x-api-key"] != "test-api-key" {
		t.Fatalf("x-api-key 模式头不对: %+v", headers)
	}
	servers, _ := cfg["mcp_servers"].(map[string]any)
	shared, _ := servers["shared"].(map[string]any)
	if shared["command"] != "from-project" {
		t.Fatalf("项目级 MCP 应覆盖用户级: %+v", shared)
	}
	alpha, _ := servers["alpha"].(map[string]any)
	if alpha["command"] != "alpha-bin" || alpha["startup_timeout_sec"] != int64(20) {
		t.Fatalf("alpha MCP 配置不对: %+v", alpha)
	}
	tools, _ := alpha["tools"].(map[string]any)
	runTool, _ := tools["run"].(map[string]any)
	if runTool["approval_mode"] != "approve" {
		t.Fatalf("allowedTools 应转成 approval_mode: %+v", alpha)
	}
	remote, _ := servers["remote"].(map[string]any)
	if remote["default_tools_approval_mode"] != "approve" {
		t.Fatalf("通配 allowedTools 应转成默认 approve: %+v", remote)
	}
	if _, ok := servers["useronly"]; ok {
		t.Fatal("不应读取用户级旧 .claude.json")
	}
	if _, ok := servers["leak"]; ok {
		t.Fatal("不应有额外 MCP 服务")
	}

	// Bearer 模式只带 Authorization，不再重复 x-api-key。
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "test-bearer-key")
	s2 := &shim{opt: options{cwd: ws, model: "model-b"}}
	if _, used := s2.applyUIProvider(); !used {
		t.Fatal("Bearer 模式应识别为 UI 提供商")
	}
	cfg2 := s2.threadConfig()
	providers2, _ := cfg2["model_providers"].(map[string]any)
	ui2, _ := providers2["ui"].(map[string]any)
	headers2, _ := ui2["http_headers"].(map[string]string)
	if headers2["Authorization"] != "Bearer test-bearer-key" {
		t.Fatalf("Bearer 头不对: %+v", headers2)
	}
	if _, ok := headers2["x-api-key"]; ok {
		t.Fatalf("Bearer 模式不应带 x-api-key: %+v", headers2)
	}
}

func TestSharedThreadFiltering(t *testing.T) {
	s := &shim{sharedMode: true}
	s.threadID = "thread-a"

	if !s.acceptSharedNotification("turn/started", "thread-a") {
		t.Fatal("本 thread 的通知应接受")
	}
	if s.acceptSharedNotification("turn/started", "thread-b") {
		t.Fatal("其他 thread 的通知应丢弃")
	}
	if s.acceptSharedNotification("turn/started", "") {
		t.Fatal("thread 级通知缺 threadId 应丢弃")
	}
	if !s.acceptSharedNotification("remoteControl/status/changed", "") {
		t.Fatal("全局通知应放行")
	}

	if !s.acceptSharedServerRequest("item/commandExecution/requestApproval", "thread-a") {
		t.Fatal("本 thread 审批应接受")
	}
	if s.acceptSharedServerRequest("item/commandExecution/requestApproval", "thread-b") {
		t.Fatal("其他 thread 审批必须静默忽略")
	}
	if s.acceptSharedServerRequest("item/commandExecution/requestApproval", "") {
		t.Fatal("缺少 threadId 的审批请求必须忽略")
	}
	if !s.acceptSharedServerRequest("unknown/method", "thread-a") {
		t.Fatal("本 thread 未知请求仍走默认回包")
	}
	if s.acceptSharedServerRequest("unknown/method", "thread-b") {
		t.Fatal("其他 thread 的请求必须忽略")
	}

	// 非共享模式保持原来的全收行为。
	local := &shim{sharedMode: false}
	local.threadID = "thread-a"
	if !local.acceptSharedNotification("turn/started", "thread-b") || !local.acceptSharedServerRequest("item/commandExecution/requestApproval", "thread-b") {
		t.Fatal("每会话模式不应过滤")
	}
}

func TestSharedThreadStartParamsCarryConfig(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANTHROPIC_BASE_URL", "https://gw.example")
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("ANTHROPIC_MODEL", "model-a")
	s := &shim{opt: options{cwd: ws, model: "model-a", permissionMode: "codex:on-request:workspace-write"}, sharedMode: true}
	if _, used := s.applyUIProvider(); !used {
		t.Fatal("应识别为 UI 提供商")
	}
	p := s.threadStartParams()
	if p["model"] != "model-a" || p["modelProvider"] != "ui" {
		t.Fatalf("thread/start model 参数不对: %+v", p)
	}
	cfg, ok := p["config"].(map[string]any)
	if !ok || cfg["model_provider"] != "ui" {
		t.Fatalf("共享模式 thread/start 应带 config: %+v", p)
	}
	if !reflect.DeepEqual(cfg["model_providers"].(map[string]any)["ui"].(map[string]any)["http_headers"], map[string]string{
		"Authorization": "Bearer " + "test-key",
		"x-api-key":     "test-key",
	}) {
		t.Fatalf("thread/start provider headers 不对: %+v", cfg)
	}
}
