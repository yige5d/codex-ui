package codexshim

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"codexui/backend/internal/codex"
	"codexui/backend/internal/mcp"
)

// 这组测试跑真实 Codex app-server（不依赖外网）：本地 httptest 冒充
// OpenAI Responses 端点，确定性地触发文本回复与 exec_command 工具调用。
// 默认 `make test` 不会运行（缺少 CODEXUI_CODEX_E2E_BIN 时 skip），
// 显式入口是 `make test-codex-e2e`。

func e2eTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "cxe2e-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func e2eCodexBin(t *testing.T) string {
	t.Helper()
	bin := strings.TrimSpace(os.Getenv("CODEXUI_CODEX_E2E_BIN"))
	if bin == "" {
		t.Skip("CODEXUI_CODEX_E2E_BIN 未设置；跳过真实 Codex E2E")
	}
	st, err := os.Stat(bin)
	if err != nil || st.IsDir() {
		t.Fatalf("CODEXUI_CODEX_E2E_BIN 不是可执行文件: %q (%v)", bin, err)
	}
	return bin
}

// TestCodexShimHelper 在子进程中运行真正的 codexshim.Run，stdout 就是 claude NDJSON。
// 只有被 E2E 测试以 -test.run=^TestCodexShimHelper$ 拉起并设置环境变量时才会进入。
func TestCodexShimHelper(t *testing.T) {
	if os.Getenv("GO_WANT_CODEX_SHIM_HELPER") != "1" {
		return
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("CODEXUI_SHIM_ARGS_JSON")), &args); err != nil {
		fmt.Fprintln(os.Stderr, "codex-shim helper: bad args:", err)
		os.Exit(2)
	}
	os.Exit(Run(args))
}

type e2eToolCall struct {
	Cmd                string
	Justification      string
	SandboxPermissions string
	PrefixRule         []string
}

type e2eMockReq struct {
	Path          string
	Authorization string
	XAPIKey       string
	Model         string
	Input         []map[string]any
	HasToolOutput bool
	ToolOutput    string
}

type e2eMockReply struct {
	Text string
	Tool *e2eToolCall
}

type e2eMockProvider struct {
	srv     *httptest.Server
	handler func(e2eMockReq) e2eMockReply

	mu   sync.Mutex
	reqs []e2eMockReq
	seq  atomic.Int64
}

func newE2EMockProvider(t *testing.T, handler func(e2eMockReq) e2eMockReply) *e2eMockProvider {
	t.Helper()
	p := &e2eMockProvider{handler: handler}
	p.srv = httptest.NewServer(http.HandlerFunc(p.serveHTTP))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *e2eMockProvider) URL() string { return p.srv.URL }

func (p *e2eMockProvider) requests() []e2eMockReq {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]e2eMockReq(nil), p.reqs...)
}

func (p *e2eMockProvider) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	var body struct {
		Model string           `json:"model"`
		Input []map[string]any `json:"input"`
	}
	_ = json.Unmarshal(raw, &body)
	req := e2eMockReq{
		Path:          r.URL.Path,
		Authorization: r.Header.Get("Authorization"),
		XAPIKey:       r.Header.Get("X-Api-Key"),
		Model:         body.Model,
		Input:         body.Input,
	}
	for _, item := range body.Input {
		typ, _ := item["type"].(string)
		if typ == "function_call_output" || typ == "custom_tool_call_output" {
			req.HasToolOutput = true
			req.ToolOutput = fmt.Sprint(item["output"])
		}
	}
	reply := p.handler(req)
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()

	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	write := func(ev map[string]any) {
		b, _ := json.Marshal(ev)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
	}
	model := body.Model
	if model == "" {
		model = "mock-model"
	}
	now := time.Now().Unix()
	if reply.Tool != nil && !req.HasToolOutput {
		n := p.seq.Add(1)
		callID := fmt.Sprintf("call_%d", n)
		fcID := fmt.Sprintf("fc_%d", n)
		argsMap := map[string]any{"cmd": reply.Tool.Cmd}
		if reply.Tool.Justification != "" {
			argsMap["justification"] = reply.Tool.Justification
		}
		if reply.Tool.SandboxPermissions != "" {
			argsMap["sandbox_permissions"] = reply.Tool.SandboxPermissions
		}
		if len(reply.Tool.PrefixRule) > 0 {
			argsMap["prefix_rule"] = reply.Tool.PrefixRule
		}
		args, _ := json.Marshal(argsMap)
		item := map[string]any{
			"id": fcID, "type": "function_call", "status": "completed",
			"arguments": string(args), "call_id": callID, "name": "exec_command",
		}
		write(map[string]any{"type": "response.created", "response": map[string]any{
			"id": fmt.Sprintf("resp_%d", n), "object": "response", "created_at": now,
			"status": "in_progress", "model": model, "output": []any{},
		}})
		write(map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{
			"id": fcID, "type": "function_call", "status": "in_progress",
			"arguments": "", "call_id": callID, "name": "exec_command",
		}})
		write(map[string]any{"type": "response.function_call_arguments.delta", "item_id": fcID, "output_index": 0, "delta": string(args)})
		write(map[string]any{"type": "response.function_call_arguments.done", "item_id": fcID, "output_index": 0, "arguments": string(args)})
		write(map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
		write(map[string]any{"type": "response.completed", "response": map[string]any{
			"id": fmt.Sprintf("resp_%d", n), "object": "response", "created_at": now,
			"status": "completed", "model": model, "output": []any{item},
			"usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2},
		}})
		return
	}
	text := reply.Text
	if text == "" {
		text = "done"
	}
	n := p.seq.Add(1)
	msgID := fmt.Sprintf("msg_%d", n)
	item := map[string]any{
		"id": msgID, "type": "message", "role": "assistant", "status": "completed",
		"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}},
	}
	write(map[string]any{"type": "response.created", "response": map[string]any{
		"id": fmt.Sprintf("resp_%d", n), "object": "response", "created_at": now,
		"status": "in_progress", "model": model, "output": []any{},
	}})
	write(map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{
		"id": msgID, "type": "message", "role": "assistant", "status": "in_progress", "content": []any{},
	}})
	write(map[string]any{"type": "response.content_part.added", "item_id": msgID, "output_index": 0, "content_index": 0,
		"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}})
	write(map[string]any{"type": "response.output_text.delta", "item_id": msgID, "output_index": 0, "content_index": 0, "delta": text})
	write(map[string]any{"type": "response.output_text.done", "item_id": msgID, "output_index": 0, "content_index": 0, "text": text})
	write(map[string]any{"type": "response.content_part.done", "item_id": msgID, "output_index": 0, "content_index": 0,
		"part": map[string]any{"type": "output_text", "text": text, "annotations": []any{}}})
	write(map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
	write(map[string]any{"type": "response.completed", "response": map[string]any{
		"id": fmt.Sprintf("resp_%d", n), "object": "response", "created_at": now,
		"status": "completed", "model": model, "output": []any{item},
		"usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2},
	}})
}

func writeE2EMockConfig(t *testing.T, home, baseURL string) {
	t.Helper()
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf(`model = "mock-model"
model_provider = "mock"

[model_providers.mock]
name = "mock"
base_url = %q
wire_api = "responses"
env_key = "MOCK_API_KEY"
`, baseURL)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

type e2ePermReply struct {
	Allow              bool
	UpdatedPermissions any
	Message            string
}

type e2eShimOpts struct {
	cwd            string
	home           string
	codexHome      string
	codexBin       string
	socket         string
	dataDir        string
	sessionID      string
	resumeID       string
	model          string
	baseURL        string
	authToken      string
	apiKey         string
	contextWindow  string
	permissionMode string
	allowedTools   []string
}

type e2eShim struct {
	t      *testing.T
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	events chan map[string]any
	stderr *lockedBuffer
	done   chan error
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func cleanEnvForE2E(overrides map[string]string) []string {
	out := make([]string, 0, len(os.Environ())+len(overrides))
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if _, ok := overrides[key]; ok {
			continue
		}
		switch key {
		case "HOME", "CODEX_HOME", "MAGPIE_API_KEY":
			continue
		}
		if strings.HasPrefix(key, "CODEXUI_") || strings.HasPrefix(key, "ANTHROPIC_") {
			continue
		}
		out = append(out, kv)
	}
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+overrides[k])
	}
	return out
}

func startE2EShim(t *testing.T, o e2eShimOpts) *e2eShim {
	t.Helper()
	args := []string{
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--session-id", o.sessionID,
		"--model", o.model,
		"--permission-mode", o.permissionMode,
	}
	if o.resumeID != "" {
		args = append(args, "--resume", o.resumeID)
	}
	if len(o.allowedTools) > 0 {
		args = append(args, "--allowedTools", strings.Join(o.allowedTools, ","))
	}
	argsJSON, _ := json.Marshal(args)
	env := cleanEnvForE2E(map[string]string{
		"GO_WANT_CODEX_SHIM_HELPER":       "1",
		"CODEXUI_SHIM_ARGS_JSON":          string(argsJSON),
		"HOME":                            o.home,
		"CODEXUI_DATA_DIR":                o.dataDir,
		"CODEXUI_CODEX_HOME":              o.codexHome,
		"CODEXUI_CODEX_BIN":               o.codexBin,
		"CODEXUI_CODEX_APP_SERVER_MODE":   "shared",
		"CODEXUI_CODEX_APP_SERVER_SOCKET": o.socket,
		"ANTHROPIC_BASE_URL":              o.baseURL,
		"ANTHROPIC_MODEL":                 o.model,
		"ANTHROPIC_AUTH_TOKEN":            o.authToken,
		"ANTHROPIC_API_KEY":               o.apiKey,
		"CLAUDE_CODE_MAX_CONTEXT_TOKENS":  o.contextWindow,
	})
	cmd := exec.Command(os.Args[0], "-test.run=^TestCodexShimHelper$")
	cmd.Dir = o.cwd
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动 shim 子进程: %v", err)
	}
	h := &e2eShim{
		t:      t,
		cmd:    cmd,
		stdin:  stdin,
		events: make(chan map[string]any, 512),
		stderr: stderr,
		done:   make(chan error, 1),
	}
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var ev map[string]any
			if json.Unmarshal([]byte(line), &ev) == nil {
				h.events <- ev
			}
		}
		close(h.events)
		h.done <- cmd.Wait()
	}()
	t.Cleanup(func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
		select {
		case <-h.done:
		case <-time.After(3 * time.Second):
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		}
	})
	h.initialize()
	return h
}

func (h *e2eShim) send(v any) {
	h.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.stdin.Write(append(b, '\n')); err != nil {
		h.t.Fatalf("写 shim stdin: %v\nstderr:\n%s", err, h.stderr.String())
	}
}

func (h *e2eShim) next(timeout time.Duration) map[string]any {
	h.t.Helper()
	select {
	case ev, ok := <-h.events:
		if !ok {
			h.t.Fatalf("shim 提前退出\nstderr:\n%s", h.stderr.String())
		}
		return ev
	case <-time.After(timeout):
		h.t.Fatalf("等待 shim 事件超时\nstderr:\n%s", h.stderr.String())
		return nil
	}
}

func (h *e2eShim) initialize() {
	h.t.Helper()
	h.send(map[string]any{
		"type": "control_request", "request_id": "e2e-init",
		"request": map[string]any{"subtype": "initialize"},
	})
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		ev := h.next(time.Until(deadline))
		if ev["type"] == "control_response" {
			if resp, _ := ev["response"].(map[string]any); resp != nil && resp["request_id"] == "e2e-init" {
				return
			}
		}
		if ev["type"] == "system" && ev["subtype"] == "error" {
			h.t.Fatalf("shim initialize 失败: %v\nstderr:\n%s", ev, h.stderr.String())
		}
	}
	h.t.Fatalf("shim initialize 超时\nstderr:\n%s", h.stderr.String())
}

func (h *e2eShim) replyPermission(reqID string, r e2ePermReply) {
	resp := map[string]any{"behavior": "deny"}
	if r.Allow {
		resp["behavior"] = "allow"
	}
	if r.UpdatedPermissions != nil {
		resp["updatedPermissions"] = r.UpdatedPermissions
	}
	if r.Message != "" {
		resp["message"] = r.Message
	}
	h.send(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype": "success", "request_id": reqID, "response": resp,
		},
	})
}

type e2eTurnOutcome struct {
	result      map[string]any
	permissions []map[string]any
}

func (h *e2eShim) runTurn(prompt string, onPerm func(perm map[string]any) e2ePermReply) e2eTurnOutcome {
	h.t.Helper()
	h.send(map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": []any{map[string]any{"type": "text", "text": prompt}},
		},
	})
	var out e2eTurnOutcome
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		ev := h.next(time.Until(deadline))
		switch ev["type"] {
		case "control_request":
			req, _ := ev["request"].(map[string]any)
			if req == nil || req["subtype"] != "can_use_tool" {
				continue
			}
			out.permissions = append(out.permissions, ev)
			reqID, _ := ev["request_id"].(string)
			reply := e2ePermReply{Allow: false}
			if onPerm != nil {
				reply = onPerm(ev)
			}
			h.replyPermission(reqID, reply)
		case "result":
			out.result = ev
			return out
		case "system":
			if ev["subtype"] == "error" {
				h.t.Logf("shim system error: %v", ev["content"])
			}
		}
	}
	h.t.Fatalf("等待回合结束超时\nstderr:\n%s", h.stderr.String())
	return out
}

// mcpStatus 通过 shim 的 mcp_status 控制请求拿它当前 thread 看到的 MCP 服务名。
func (h *e2eShim) mcpStatus() []string {
	h.t.Helper()
	reqID := "e2e-mcp-" + newUUID()
	h.send(map[string]any{
		"type": "control_request", "request_id": reqID,
		"request": map[string]any{"subtype": "mcp_status"},
	})
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		ev := h.next(time.Until(deadline))
		if ev["type"] != "control_response" {
			continue
		}
		resp, _ := ev["response"].(map[string]any)
		if resp == nil || resp["request_id"] != reqID {
			continue
		}
		if fmt.Sprint(resp["subtype"]) == "error" {
			h.t.Fatalf("mcp_status 失败: %v", resp["error"])
		}
		body, _ := resp["response"].(map[string]any)
		servers, _ := body["mcpServers"].([]any)
		names := make([]string, 0, len(servers))
		for _, s := range servers {
			if m, ok := s.(map[string]any); ok {
				if name, _ := m["name"].(string); name != "" {
					names = append(names, name)
				}
			}
		}
		sort.Strings(names)
		return names
	}
	h.t.Fatalf("等待 mcp_status 回包超时\nstderr:\n%s", h.stderr.String())
	return nil
}

// mcpReconnect 通过 shim 的 mcp_reconnect 控制请求触发配置重载。
func (h *e2eShim) mcpReconnect() {
	h.t.Helper()
	reqID := "e2e-mcp-reload-" + newUUID()
	h.send(map[string]any{
		"type": "control_request", "request_id": reqID,
		"request": map[string]any{"subtype": "mcp_reconnect", "serverName": "*"},
	})
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		ev := h.next(time.Until(deadline))
		if ev["type"] != "control_response" {
			continue
		}
		resp, _ := ev["response"].(map[string]any)
		if resp == nil || resp["request_id"] != reqID {
			continue
		}
		if fmt.Sprint(resp["subtype"]) == "error" {
			h.t.Fatalf("mcp_reconnect 失败: %v", resp["error"])
		}
		return
	}
	h.t.Fatalf("等待 mcp_reconnect 回包超时\nstderr:\n%s", h.stderr.String())
}

func newE2EShared(t *testing.T, bin, codexHome, dataDir string) (*codex.SharedServer, string) {
	t.Helper()
	sock := filepath.Join(dataDir, "codex", fmt.Sprintf("app-server-%d.sock", time.Now().UnixNano()))
	srv := codex.NewSharedServer(func() string { return bin }, codexHome, sock,
		"-c", `mcp_oauth_credentials_store="file"`)
	t.Cleanup(func() { _ = srv.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := srv.Ensure(ctx); err != nil {
		t.Fatalf("启动共享 app-server: %v", err)
	}
	return srv, sock
}

func TestSharedE2EApprovalAndConfigIsolation(t *testing.T) {
	bin := e2eCodexBin(t)
	root := e2eTempDir(t)
	codexHome := filepath.Join(root, "codex-home")
	claudeHome := filepath.Join(root, "claude-home")
	dataDir := filepath.Join(root, "data")
	for _, d := range []string{codexHome, claudeHome, dataDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	mock := newE2EMockProvider(t, func(req e2eMockReq) e2eMockReply {
		tenant := strings.Split(strings.TrimPrefix(req.Path, "/"), "/")[0]
		if req.HasToolOutput {
			return e2eMockReply{Text: "done:" + tenant}
		}
		return e2eMockReply{Tool: &e2eToolCall{
			Cmd:                "printf '" + tenant + "' > out-" + tenant + ".txt",
			Justification:      "e2e approval " + tenant,
			SandboxPermissions: "require_escalated",
			PrefixRule:         []string{"printf", tenant},
		}}
	})
	writeE2EMockConfig(t, codexHome, mock.URL()+"/v1")
	_, sock := newE2EShared(t, bin, codexHome, dataDir)

	wsA := filepath.Join(root, "ws-a")
	wsB := filepath.Join(root, "ws-b")
	for _, ws := range []string{wsA, wsB} {
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, ws := range []string{wsA, wsB} {
		if err := os.MkdirAll(filepath.Join(ws, ".codex"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(wsA, ".codex", "config.toml"), []byte(`[mcp_servers.alpha-e2e]
command = "/bin/sh"
args = ["-c", "exit 0"]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsB, ".codex", "config.toml"), []byte(`[mcp_servers.beta-e2e]
command = "/bin/sh"
args = ["-c", "exit 0"]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	shimA := startE2EShim(t, e2eShimOpts{
		cwd: wsA, home: claudeHome, codexHome: codexHome, codexBin: bin, socket: sock, dataDir: dataDir,
		sessionID: "11111111-1111-4111-8111-111111111111", model: "model-a",
		baseURL: mock.URL() + "/tenant-a", authToken: "key-a", apiKey: "",
		contextWindow: "128000", permissionMode: "codex:untrusted:workspace-write",
	})
	shimB := startE2EShim(t, e2eShimOpts{
		cwd: wsB, home: claudeHome, codexHome: codexHome, codexBin: bin, socket: sock, dataDir: dataDir,
		sessionID: "22222222-2222-4222-8222-222222222222", model: "model-b",
		baseURL: mock.URL() + "/tenant-b", authToken: "", apiKey: "key-b",
		contextWindow: "256000", permissionMode: "codex:untrusted:read-only",
	})

	// MCP 配置隔离：每个 thread 只看见自己工作区的服务。
	namesA := shimA.mcpStatus()
	namesB := shimB.mcpStatus()
	if !containsString(namesA, "alpha-e2e") || containsString(namesA, "beta-e2e") {
		t.Fatalf("thread A MCP = %v", namesA)
	}
	if !containsString(namesB, "beta-e2e") || containsString(namesB, "alpha-e2e") {
		t.Fatalf("thread B MCP = %v", namesB)
	}

	// 两个 thread 并发跑、同时触发审批：A 允许、B 拒绝；审批只到达所属 shim。
	type turnRes struct {
		out e2eTurnOutcome
		err error
	}
	chA := make(chan turnRes, 1)
	chB := make(chan turnRes, 1)
	go func() {
		sent := false
		defer func() {
			if !sent {
				chA <- turnRes{err: fmt.Errorf("goroutine 异常退出（可能调用 Fatal 或 panic）")}
			}
		}()
		out := shimA.runTurn("turn-a", func(perm map[string]any) e2ePermReply {
			req, _ := perm["request"].(map[string]any)
			in, _ := req["input"].(map[string]any)
			if fmt.Sprint(in["command"]) == "" || !strings.Contains(fmt.Sprint(in["command"]), "tenant-a") || fmt.Sprint(in["cwd"]) != wsA {
				return e2ePermReply{Allow: false}
			}
			return e2ePermReply{Allow: true}
		})
		sent = true
		chA <- turnRes{out: out}
	}()
	go func() {
		sent := false
		defer func() {
			if !sent {
				chB <- turnRes{err: fmt.Errorf("goroutine 异常退出（可能调用 Fatal 或 panic）")}
			}
		}()
		out := shimB.runTurn("turn-b", func(perm map[string]any) e2ePermReply {
			req, _ := perm["request"].(map[string]any)
			in, _ := req["input"].(map[string]any)
			if fmt.Sprint(in["command"]) == "" || !strings.Contains(fmt.Sprint(in["command"]), "tenant-b") || fmt.Sprint(in["cwd"]) != wsB {
				return e2ePermReply{Allow: true}
			}
			return e2ePermReply{Allow: false, Message: "blocked by e2e"}
		})
		sent = true
		chB <- turnRes{out: out}
	}()
	resA := <-chA
	resB := <-chB
	if resA.err != nil || resB.err != nil {
		t.Fatalf("并发回合失败: A=%v B=%v", resA.err, resB.err)
	}
	if len(resA.out.permissions) != 1 || len(resB.out.permissions) != 1 {
		t.Fatalf("审批数量 A=%d B=%d", len(resA.out.permissions), len(resB.out.permissions))
	}
	if fmt.Sprint(resA.out.result["is_error"]) == "true" {
		t.Fatalf("A 回合结果异常: %v", resA.out.result)
	}
	if got := fmt.Sprint(resA.out.result["result"]); got != "done:tenant-a" {
		t.Fatalf("A result = %q", got)
	}
	// B 的审批 availableDecisions 只提供 accept/execpolicy/cancel；拒绝会走
	// cancel（结束本轮），这里只断言审批路由正确且命令没有执行。
	if resB.out.result == nil {
		t.Fatal("B 回合没有 result 帧")
	}
	if _, err := os.Stat(filepath.Join(wsA, "out-tenant-a.txt")); err != nil {
		t.Fatalf("A 被允许的命令应写入工作区: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wsB, "out-tenant-b.txt")); !os.IsNotExist(err) {
		t.Fatalf("B 被拒绝的命令不应写文件: %v", err)
	}

	// 上下文窗口覆盖随 thread 隔离（result.modelUsage.<model>.contextWindow）。
	assertContextWindow := func(result map[string]any, model string, want float64) {
		t.Helper()
		mu, _ := result["modelUsage"].(map[string]any)
		entry, _ := mu[model].(map[string]any)
		if got, _ := entry["contextWindow"].(float64); got != want {
			t.Fatalf("%s contextWindow = %v, want %v", model, entry["contextWindow"], want)
		}
	}
	assertContextWindow(resA.out.result, "model-a", 128000)
	assertContextWindow(resB.out.result, "model-b", 256000)

	// 提供商、密钥头与模型按 thread 隔离（mock 按路径 + 头区分）。
	reqs := mock.requests()
	var sawA, sawB bool
	for _, r := range reqs {
		switch {
		case strings.HasPrefix(r.Path, "/tenant-a/"):
			sawA = true
			if r.Authorization != "Bearer key-a" || r.XAPIKey != "" || r.Model != "model-a" {
				t.Fatalf("tenant-a 请求头/模型不对: %+v", r)
			}
		case strings.HasPrefix(r.Path, "/tenant-b/"):
			sawB = true
			if r.XAPIKey != "key-b" || r.Model != "model-b" {
				t.Fatalf("tenant-b 请求头/模型不对: %+v", r)
			}
		}
	}
	if !sawA || !sawB {
		t.Fatalf("未同时观察到两个租户的模型请求: sawA=%v sawB=%v reqs=%d", sawA, sawB, len(reqs))
	}
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func TestSharedE2EMCPCodexNativeConfig(t *testing.T) {
	bin := e2eCodexBin(t)
	root := e2eTempDir(t)
	codexHome := filepath.Join(root, "codex-home")
	claudeHome := filepath.Join(root, "claude-home")
	dataDir := filepath.Join(root, "data")
	for _, d := range []string{codexHome, claudeHome, dataDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	mock := newE2EMockProvider(t, func(req e2eMockReq) e2eMockReply {
		return e2eMockReply{Text: "ok"}
	})
	writeE2EMockConfig(t, codexHome, mock.URL()+"/v1")

	ws := filepath.Join(root, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	mgr := mcp.New(
		filepath.Join(codexHome, "config.toml"),
		filepath.Join(dataDir, "mcp-migration.json"),
		filepath.Join(claudeHome, ".claude.json"),
		filepath.Join(dataDir, "mcp-disabled.json"),
	)
	if _, err := mgr.Save("", mcp.Server{
		Name: "user-e2e", Scope: mcp.ScopeUser, Type: mcp.TypeStdio,
		Command: "/bin/sh", Args: []string{"-c", "exit 0"},
	}); err != nil {
		t.Fatalf("保存用户级 MCP: %v", err)
	}
	if _, err := mgr.Save(ws, mcp.Server{
		Name: "proj-e2e", Scope: mcp.ScopeProject, Type: mcp.TypeStdio,
		Command: "/bin/sh", Args: []string{"-c", "exit 0"},
	}); err != nil {
		t.Fatalf("保存项目级 MCP: %v", err)
	}
	// 写回不能破坏 Codex 自己的配置。
	userCfg, err := os.ReadFile(filepath.Join(codexHome, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`model = "mock-model"`, `[model_providers.mock]`, `[mcp_servers.user-e2e]`} {
		if !strings.Contains(string(userCfg), want) {
			t.Fatalf("用户 config.toml 缺少 %q:\n%s", want, userCfg)
		}
	}

	_, sock := newE2EShared(t, bin, codexHome, dataDir)
	shim := startE2EShim(t, e2eShimOpts{
		cwd: ws, home: claudeHome, codexHome: codexHome, codexBin: bin, socket: sock, dataDir: dataDir,
		sessionID: "33333333-3333-4333-8333-333333333333", model: "model-e2e",
		baseURL: mock.URL() + "/v1", authToken: "key-e2e", apiKey: "",
		contextWindow: "128000", permissionMode: "codex:untrusted:workspace-write",
		// 预放行覆盖只带 tools 字段，不能把用户级服务本体（command/args）冲掉。
		allowedTools: []string{"mcp__user-e2e__echo", "mcp__proj-e2e__echo"},
	})
	names := shim.mcpStatus()
	if !containsString(names, "user-e2e") || !containsString(names, "proj-e2e") {
		t.Fatalf("thread 看到的 MCP = %v，期望同时包含用户级与项目级服务", names)
	}

	// 保存新用户级服务后触发重载；已打开的 thread 不应丢掉原来的用户级服务。
	if _, err := mgr.Save("", mcp.Server{
		Name: "user-late", Scope: mcp.ScopeUser, Type: mcp.TypeStdio,
		Command: "/bin/sh", Args: []string{"-c", "exit 0"},
	}); err != nil {
		t.Fatalf("保存新用户级 MCP: %v", err)
	}
	shim.mcpReconnect()
	names = shim.mcpStatus()
	if !containsString(names, "user-e2e") || !containsString(names, "proj-e2e") || !containsString(names, "user-late") {
		t.Fatalf("重载后 thread 看到的 MCP = %v，期望包含原有服务与新保存的 user-late", names)
	}
}

func TestSharedE2EDaemonRestartResumeAndAdminConcurrency(t *testing.T) {
	bin := e2eCodexBin(t)
	root := e2eTempDir(t)
	codexHome := filepath.Join(root, "codex-home")
	claudeHome := filepath.Join(root, "claude-home")
	dataDir := filepath.Join(root, "data")
	ws := filepath.Join(root, "ws")
	for _, d := range []string{codexHome, claudeHome, dataDir, ws} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	mock := newE2EMockProvider(t, func(req e2eMockReq) e2eMockReply {
		if req.HasToolOutput {
			return e2eMockReply{Text: "tool-done"}
		}
		if strings.Contains(allE2EInputText(req.Input), "second-turn") {
			return e2eMockReply{Text: "second-ok"}
		}
		return e2eMockReply{Text: "first-ok"}
	})
	writeE2EMockConfig(t, codexHome, mock.URL()+"/v1")
	srv, sock := newE2EShared(t, bin, codexHome, dataDir)
	oldPID := srv.PID()

	svc := codex.NewService(bin, codexHome)
	svc.SetSharedServer(srv)
	t.Cleanup(svc.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if st := svc.Snapshot(ctx); st.State != "ready" {
		t.Fatalf("管理服务初始快照非 ready: %+v", st)
	}

	shim := startE2EShim(t, e2eShimOpts{
		cwd: ws, home: claudeHome, codexHome: codexHome, codexBin: bin, socket: sock, dataDir: dataDir,
		sessionID: "33333333-3333-4333-8333-333333333333", model: "model-r",
		baseURL: mock.URL() + "/restart", authToken: "key-r", apiKey: "",
		contextWindow: "128000", permissionMode: "codex:on-request:workspace-write",
	})
	first := shim.runTurn("first-turn", nil)
	if fmt.Sprint(first.result["is_error"]) == "true" {
		t.Fatalf("首回合失败: %v", first.result)
	}
	mappingPath := filepath.Join(codexHome, "codexui", "threads", "33333333-3333-4333-8333-333333333333.json")
	beforeMap, err := os.ReadFile(mappingPath)
	if err != nil {
		t.Fatalf("读取 thread 映射: %v", err)
	}

	// 杀掉共享 daemon；随后第二回合与管理服务并发请求都必须恢复。
	if err := syscall.Kill(oldPID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill shared daemon: %v", err)
	}
	type svcRes struct {
		name string
		err  error
	}
	var wg sync.WaitGroup
	svcCh := make(chan svcRes, 8)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			if st := svc.Snapshot(cctx); st.State != "ready" {
				svcCh <- svcRes{name: fmt.Sprintf("snapshot-%d", i), err: fmt.Errorf("state=%s err=%s", st.State, st.Error)}
				return
			}
			if _, err := svc.Account(cctx); err != nil {
				svcCh <- svcRes{name: fmt.Sprintf("account-%d", i), err: err}
				return
			}
			if _, err := svc.PluginInstalled(cctx); err != nil {
				svcCh <- svcRes{name: fmt.Sprintf("plugin-installed-%d", i), err: err}
				return
			}
			svcCh <- svcRes{}
		}(i)
	}
	turnCh := make(chan e2eTurnOutcome, 1)
	go func() {
		sent := false
		defer func() {
			if !sent {
				close(turnCh)
			}
		}()
		out := shim.runTurn("second-turn", nil)
		sent = true
		turnCh <- out
	}()
	wg.Wait()
	close(svcCh)
	for r := range svcCh {
		if r.err != nil {
			t.Fatalf("管理服务并发请求失败 %s: %v", r.name, r.err)
		}
	}
	second, ok := <-turnCh
	if !ok {
		t.Fatal("第二回合 goroutine 异常结束")
	}
	if fmt.Sprint(second.result["is_error"]) == "true" || fmt.Sprint(second.result["result"]) != "second-ok" {
		t.Fatalf("daemon 重启后恢复回合结果不对: %v", second.result)
	}
	if pid := srv.PID(); pid == 0 || pid == oldPID {
		t.Fatalf("共享 daemon 应已重启，PID=%d (old=%d)", pid, oldPID)
	}
	afterMap, err := os.ReadFile(mappingPath)
	if err != nil || string(afterMap) != string(beforeMap) {
		t.Fatalf("thread 映射应保持不变: before=%s after=%s err=%v", beforeMap, afterMap, err)
	}
	// 恢复后的请求应带上原 thread 的历史。
	var sawHistory bool
	for _, r := range mock.requests() {
		if strings.Contains(allE2EInputText(r.Input), "first-turn") && strings.Contains(allE2EInputText(r.Input), "second-turn") {
			sawHistory = true
		}
	}
	if !sawHistory {
		t.Fatal("重启后 thread/resume 未带回首回合历史")
	}
}

func TestSharedE2EFallbackToLocalOnDaemonFailure(t *testing.T) {
	bin := e2eCodexBin(t)
	root := e2eTempDir(t)
	codexHome := filepath.Join(root, "codex-home")
	claudeHome := filepath.Join(root, "claude-home")
	dataDir := filepath.Join(root, "data")
	ws := filepath.Join(root, "ws")
	for _, d := range []string{codexHome, claudeHome, dataDir, ws} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	mock := newE2EMockProvider(t, func(req e2eMockReq) e2eMockReply {
		if strings.Contains(allE2EInputText(req.Input), "fallback-turn") {
			return e2eMockReply{Text: "local-ok"}
		}
		return e2eMockReply{Text: "first-ok"}
	})
	writeE2EMockConfig(t, codexHome, mock.URL()+"/v1")
	srv, sock := newE2EShared(t, bin, codexHome, dataDir)
	shim := startE2EShim(t, e2eShimOpts{
		cwd: ws, home: claudeHome, codexHome: codexHome, codexBin: bin, socket: sock, dataDir: dataDir,
		sessionID: "44444444-4444-4444-8444-444444444444", model: "model-f",
		baseURL: mock.URL() + "/fallback", authToken: "key-f", apiKey: "",
		contextWindow: "128000", permissionMode: "codex:on-request:workspace-write",
	})
	first := shim.runTurn("first-turn", nil)
	if fmt.Sprint(first.result["is_error"]) == "true" {
		t.Fatalf("首回合失败: %v", first.result)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("关闭共享 daemon: %v", err)
	}
	second := shim.runTurn("fallback-turn", nil)
	if fmt.Sprint(second.result["is_error"]) == "true" || fmt.Sprint(second.result["result"]) != "local-ok" {
		t.Fatalf("共享 daemon 关闭后应回落本会话 app-server: %v", second.result)
	}
}

func allE2EInputText(input []map[string]any) string {
	var b strings.Builder
	for _, item := range input {
		b.WriteString(fmt.Sprint(item))
		b.WriteByte('\n')
	}
	return b.String()
}

func e2eRSSMB(t *testing.T, pid int) float64 {
	t.Helper()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		t.Fatalf("读取 /proc/%d/status: %v", pid, err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			var kb float64
			_, _ = fmt.Sscanf(strings.TrimSpace(strings.TrimPrefix(line, "VmRSS:")), "%f", &kb)
			return kb / 1024
		}
	}
	t.Fatalf("/proc/%d/status 缺 VmRSS", pid)
	return 0
}

func e2eMedianRSSMB(t *testing.T, pids []int) float64 {
	t.Helper()
	samples := make([][]float64, 0, 3)
	for i := 0; i < 3; i++ {
		vals := make([]float64, 0, len(pids))
		for _, pid := range pids {
			if pid > 0 {
				vals = append(vals, e2eRSSMB(t, pid))
			}
		}
		samples = append(samples, vals)
		time.Sleep(300 * time.Millisecond)
	}
	totals := make([]float64, 0, len(samples))
	for _, s := range samples {
		var sum float64
		for _, v := range s {
			sum += v
		}
		totals = append(totals, sum)
	}
	sort.Float64s(totals)
	return totals[len(totals)/2]
}

func e2eStartThread(t *testing.T, ctx context.Context, c *codex.Client, cwd string) string {
	t.Helper()
	if _, err := c.Start(ctx); err != nil {
		t.Fatalf("app-server Start: %v", err)
	}
	raw, err := c.Request(ctx, "thread/start", map[string]any{
		"cwd": cwd, "model": "mock-model", "modelProvider": "mock",
	})
	if err != nil {
		t.Fatalf("thread/start: %v", err)
	}
	var resp struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Thread.ID == "" {
		t.Fatalf("解析 thread/start 响应失败: %v (%s)", err, raw)
	}
	return resp.Thread.ID
}

func TestSharedE2EMemoryBenchmark(t *testing.T) {
	if os.Getenv("CODEXUI_CODEX_E2E_BENCH") != "1" {
		t.Skip("设置 CODEXUI_CODEX_E2E_BENCH=1 运行内存基准")
	}
	bin := e2eCodexBin(t)
	root := e2eTempDir(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sharedHome := filepath.Join(root, "shared-home")
	writeE2EMockConfig(t, sharedHome, "http://127.0.0.1:1/v1")
	sharedData := filepath.Join(root, "shared-data")
	shared, sock := newE2EShared(t, bin, sharedHome, sharedData)
	t.Cleanup(func() { _ = shared.Close() })

	var sharedClients []*codex.Client
	t.Cleanup(func() {
		for _, c := range sharedClients {
			_ = c.Close()
		}
	})
	sharedRSS := map[int]float64{}
	created := 0
	for _, target := range []int{0, 1, 4, 8} {
		for created < target {
			c := codex.NewUnixClient(sock)
			threadID := e2eStartThread(t, ctx, c, root)
			if threadID == "" {
				t.Fatal("shared thread id 为空")
			}
			sharedClients = append(sharedClients, c)
			created++
		}
		time.Sleep(1200 * time.Millisecond)
		rss := e2eMedianRSSMB(t, []int{shared.PID()})
		sharedRSS[target] = rss
		t.Logf("benchmark shared threads=%d rss=%.1f MB pid=%d", target, rss, shared.PID())
	}

	perSessionRSS := map[int]float64{}
	for _, n := range []int{1, 4, 8} {
		home := filepath.Join(root, fmt.Sprintf("ps-home-%d", n))
		writeE2EMockConfig(t, home, "http://127.0.0.1:1/v1")
		clients := make([]*codex.Client, 0, n)
		pids := make([]int, 0, n)
		for i := 0; i < n; i++ {
			c := codex.NewClient(bin, home)
			c.SetAppServerArgs("-c", `mcp_oauth_credentials_store="file"`)
			_ = e2eStartThread(t, ctx, c, root)
			clients = append(clients, c)
			pids = append(pids, c.PID())
		}
		time.Sleep(1500 * time.Millisecond)
		rss := e2eMedianRSSMB(t, pids)
		perSessionRSS[n] = rss
		t.Logf("benchmark per-session threads=%d rss_sum=%.1f MB pids=%v", n, rss, pids)
		for _, c := range clients {
			_ = c.Close()
		}
	}
	if sharedRSS[8] >= perSessionRSS[8] {
		t.Fatalf("共享 8 thread RSS %.1f MB 未低于每会话总和 %.1f MB", sharedRSS[8], perSessionRSS[8])
	}
	if sharedRSS[1] > perSessionRSS[1]*1.15 {
		t.Fatalf("共享单 thread RSS %.1f MB 明显高于每会话 %.1f MB", sharedRSS[1], perSessionRSS[1])
	}
}
