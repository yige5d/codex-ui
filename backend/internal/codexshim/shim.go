// Package codexshim 是一个「假 claude CLI」：说 claude 的 stream-json 协议，
// 底下把每一轮对话转给 Codex app-server。
//
// manager 照旧按 claude CLI 的方式拉起它（参数、环境、stdin/stdout NDJSON），
// 所以网关、会话状态机与前端都能原样复用；Codex 的 Thread/Turn/Item 在这里
// 映射成前端认识的 system / stream_event / assistant / user / result 帧，
// 并把对话按 claude 转录格式追加到 `<HOME>/.claude/projects/`，供列表与回放读取。
package codexshim

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"codexui/backend/internal/codex"
	"codexui/backend/internal/codexpolicy"
)

const helpText = `Usage: codexui --input-format stream-json --output-format stream-json [options]

Options:
  --input-format <format>
  --output-format <format>
  --include-partial-messages
  --allow-dangerously-skip-permissions
  --model <model>
  --permission-mode <mode>
  --resume <session-id>
  --session-id <session-id>
  --fork-session
`

// IsInvocation 判断当前 argv 是否是一次 claude CLI 调用（而不是启动服务端）。
func IsInvocation(args []string) bool {
	for i, a := range args {
		if a == "--input-format" && i+1 < len(args) && args[i+1] == "stream-json" {
			return true
		}
		if strings.HasPrefix(a, "--input-format=stream-json") {
			return true
		}
	}
	return false
}

// PrintHelp / PrintVersion 供 manager 的 supportsFlag 与版本探测调用。
func PrintHelp()    { fmt.Print(helpText) }
func PrintVersion() { fmt.Println("codex-ui-shim 0.1.0") }

type options struct {
	sessionID      string
	resumeID       string
	cwd            string
	model          string
	effort         string
	permissionMode string
	fork           bool
	// allowedTools 是 manager 传来的「本会话预放行工具」列表（--allowedTools）。
	// 其中的 mcp__<server>__<tool> 会翻成 Codex 的 MCP 工具审批模式。
	allowedTools []string
}

func parseArgs(args []string) options {
	var o options
	get := func(i int, flag string) (string, bool) {
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			return args[i+1], true
		}
		return "", false
	}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--session-id":
			if v, ok := get(i, "--session-id"); ok {
				o.sessionID = v
				i++
			}
		case "--resume":
			if v, ok := get(i, "--resume"); ok {
				o.resumeID = v
				i++
			}
		case "--model":
			if v, ok := get(i, "--model"); ok {
				o.model = v
				i++
			}
		case "--effort":
			if v, ok := get(i, "--effort"); ok {
				o.effort = v
				i++
			}
		case "--permission-mode":
			if v, ok := get(i, "--permission-mode"); ok {
				o.permissionMode = v
				i++
			}
		case "--allowedTools":
			if v, ok := get(i, "--allowedTools"); ok {
				for _, item := range strings.Split(v, ",") {
					if item = strings.TrimSpace(item); item != "" {
						o.allowedTools = append(o.allowedTools, item)
					}
				}
				i++
			}
		case "--fork-session":
			o.fork = true
		}
	}
	return o
}

type shim struct {
	opt   options
	home  string
	bin   string
	model string

	client *codex.Client

	// stdout 由 stdin 协程与 app-server 通知协程并发写，必须串行。
	omMu sync.Mutex

	mu          sync.Mutex
	threadID    string
	activeTurn  string
	agentBuf    map[string]*strings.Builder
	reasonBuf   map[string]*strings.Builder
	finalText   string
	turnStarted time.Time
	lastUsage   tokenUsage
	displayName string
	uiProvider  bool

	// 审批：Codex 服务端请求 id ↔ 转发给 claude 侧的 request_id。
	permMu      sync.Mutex
	permPending map[string]pendingPerm
	emitted     map[string]bool
}

type pendingPerm struct {
	codexID json.RawMessage
	// kind 为 "mcp" 时回包里 decision 换成 MCP elicitation 的 action。
	kind string
}

type tokenUsage struct {
	InputTokens       int `json:"inputTokens"`
	CachedInputTokens int `json:"cachedInputTokens"`
	CacheWriteTokens  int `json:"cacheWriteInputTokens"`
	OutputTokens      int `json:"outputTokens"`
	ReasoningTokens   int `json:"reasoningOutputTokens"`
	TotalTokens       int `json:"totalTokens"`
}

func envDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func defaultDataDir() string {
	return filepath.Join(os.TempDir(), "codexui")
}

func codexHome() string {
	if v := strings.TrimSpace(os.Getenv("CODEXUI_CODEX_HOME")); v != "" {
		return v
	}
	return filepath.Join(envDefault("CODEXUI_DATA_DIR", defaultDataDir()), "codex", "home")
}

func codexBin(home string) string {
	if v := strings.TrimSpace(os.Getenv("CODEXUI_CODEX_BIN")); v != "" {
		return v
	}
	versions := strings.TrimSpace(os.Getenv("CODEXUI_CODEX_VERSIONS"))
	if versions == "" {
		versions = filepath.Join(filepath.Dir(home), "versions")
	}
	return codex.ResolveBin("", versions)
}

// Run 执行一次 shim 会话，返回退出码。
func Run(args []string) int {
	opt := parseArgs(args)
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "codex-shim: 取当前目录失败:", err)
		return 1
	}
	opt.cwd = cwd
	if opt.sessionID == "" {
		if opt.resumeID != "" {
			opt.sessionID = opt.resumeID
		} else {
			opt.sessionID = newUUID()
		}
	}

	sh := &shim{
		opt:         opt,
		home:        codexHome(),
		bin:         codexBin(codexHome()),
		agentBuf:    map[string]*strings.Builder{},
		reasonBuf:   map[string]*strings.Builder{},
		permPending: map[string]pendingPerm{},
		emitted:     map[string]bool{},
	}
	// 把 claude 侧拿到的凭据转给 app-server 子进程（config.toml 的 env_key）。
	if os.Getenv("MAGPIE_API_KEY") == "" {
		if k := os.Getenv("ANTHROPIC_API_KEY"); k != "" {
			_ = os.Setenv("MAGPIE_API_KEY", k)
		} else if k := os.Getenv("ANTHROPIC_AUTH_TOKEN"); k != "" {
			_ = os.Setenv("MAGPIE_API_KEY", k)
		}
	}
	if sh.bin == "" {
		fmt.Fprintln(os.Stderr, "codex-shim: 找不到 codex 二进制（设置 CODEXUI_CODEX_BIN 或安装到 CODEXUI_CODEX_VERSIONS）")
		return 1
	}
	if err := sh.run(); err != nil {
		fmt.Fprintln(os.Stderr, "codex-shim:", err)
		return 1
	}
	return 0
}

func (s *shim) run() error {
	s.client = codex.NewClient(s.bin, s.home)
	s.client.SetNotificationHandler(s.onNotification)
	s.client.SetRequestHandler(s.onServerRequest)
	// 界面上选中的提供商 / 模型（settings.Env 注入的 ANTHROPIC_*）→ Codex 的
	// `-c` 覆盖：Codex 用 OpenAI Responses 协议，base_url 要带 /v1，密钥走 Bearer。
	// 同一批覆盖里把 `.claude.json` 里注册的 MCP 服务也翻成 mcp_servers.*。
	var extraArgs []string
	if args, used := s.applyUIProvider(); used {
		extraArgs = append(extraArgs, args...)
	}
	extraArgs = append(extraArgs, s.applyMCPConfig()...)
	if len(extraArgs) > 0 {
		s.client.SetAppServerArgs(extraArgs...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	init, err := s.client.Start(ctx)
	if err != nil {
		return err
	}
	if err := s.openThread(); err != nil {
		return err
	}
	go func() {
		// stdin 轮询运行在当前协程；readLoop 已由 Client 内部起好。
	}()
	return s.readStdin(init)
}

// ---- Thread 生命周期 ----

func (s *shim) threadMapFile(id string) string {
	return filepath.Join(s.home, "codexui", "threads", id+".json")
}

func (s *shim) lookupThread(id string) string {
	b, err := os.ReadFile(s.threadMapFile(id))
	if err != nil {
		return ""
	}
	var v struct {
		ThreadID string `json:"thread_id"`
	}
	if json.Unmarshal(b, &v) != nil {
		return ""
	}
	return v.ThreadID
}

func (s *shim) saveThread(id, tid string) {
	path := s.threadMapFile(id)
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	b, _ := json.Marshal(map[string]string{"thread_id": tid, "cwd": s.opt.cwd})
	_ = os.WriteFile(path, b, 0o600)
}

func (s *shim) openThread() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 上一次会话的 thread id：resume 与 fork 都需要。
	sourceID := s.lookupThread(s.opt.resumeID)
	if sourceID == "" && s.opt.resumeID != "" {
		sourceID = s.lookupThread(s.opt.sessionID)
	}

	if s.opt.resumeID != "" && sourceID != "" {
		params := map[string]any{
			"threadId":       sourceID,
			"cwd":            s.opt.cwd,
			"approvalPolicy": approvalPolicyFor(s.opt.permissionMode),
			"sandbox":        sandboxModeFor(s.opt.permissionMode),
		}
		if s.uiProvider && s.model != "" {
			params["model"] = s.model
			params["modelProvider"] = "ui"
		}
		if s.opt.fork {
			raw, err := s.client.Request(ctx, "thread/fork", params)
			if err == nil {
				return s.adoptThread(raw)
			}
			// fork 失败就退回新建，保证会话能起来。
		} else {
			raw, err := s.client.Request(ctx, "thread/resume", params)
			if err == nil {
				return s.adoptThread(raw)
			}
		}
	}

	raw, err := s.client.Request(ctx, "thread/start", s.threadStartParams())
	if err != nil {
		return fmt.Errorf("codex thread/start 失败: %w", err)
	}
	if err := s.adoptThread(raw); err != nil {
		return err
	}
	// 模型显示名：model/list 里能查到就用它，查不到不影响对话。
	s.loadDisplayName(ctx)
	return nil
}

func (s *shim) threadStartParams() map[string]any {
	params := map[string]any{
		"cwd":            s.opt.cwd,
		"approvalPolicy": approvalPolicyFor(s.opt.permissionMode),
		"sandbox":        sandboxModeFor(s.opt.permissionMode),
	}
	// ccweb 界面选的模型名（如 deepseek-flash）与 Codex 的模型 id 不一定一致；
	// 只把看起来像 Codex 模型 id（含 /）的值传给 thread/start，其余交给 config.toml。
	if strings.Contains(s.opt.model, "/") {
		params["model"] = s.opt.model
	}
	return params
}

func (s *shim) adoptThread(raw json.RawMessage) error {
	var resp struct {
		Thread struct {
			ID    string `json:"id"`
			Model string `json:"model"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Thread.ID == "" {
		return fmt.Errorf("解析 codex thread 响应失败")
	}
	s.threadID = resp.Thread.ID
	s.model = resp.Thread.Model
	if s.opt.fork && s.opt.sessionID != "" {
		s.saveThread(s.opt.sessionID, resp.Thread.ID)
	} else if s.opt.resumeID == "" {
		s.saveThread(s.opt.sessionID, resp.Thread.ID)
	} else {
		// 恢复了老对话：把当前 id 也认到同一个 thread 上。
		s.saveThread(s.opt.sessionID, resp.Thread.ID)
	}
	return nil
}

func (s *shim) loadDisplayName(ctx context.Context) {
	raw, err := s.client.Request(ctx, "model/list", map[string]any{"limit": 100})
	if err != nil {
		return
	}
	var list struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return
	}
	for _, m := range list.Data {
		if m.ID == s.model {
			s.displayName = m.DisplayName
			return
		}
	}
}

// ---- stdout 写入 ----

func (s *shim) emit(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.omMu.Lock()
	defer s.omMu.Unlock()
	_, _ = os.Stdout.Write(append(b, '\n'))
}

func (s *shim) emitControlResponse(requestID string, payload any) {
	s.emit(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": requestID,
			"response":   payload,
		},
	})
}

func (s *shim) emitControlError(requestID, code, msg string) {
	s.emit(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "error",
			"request_id": requestID,
			"error":      msg,
			"error_code": code,
		},
	})
}

func (s *shim) emitSystemInit() {
	model := s.model
	s.emit(map[string]any{
		"type":                "system",
		"subtype":             "init",
		"session_id":          s.opt.sessionID,
		"model":               model,
		"permissionMode":      s.opt.permissionMode,
		"cwd":                 s.opt.cwd,
		"tools":               []string{},
		"mcp_servers":         []any{},
		"claude_code_version": "codex-ui-shim",
		"agents":              []any{},
		"slash_commands":      []any{},
	})
}

// ---- stdin 循环 ----

type claudeFrame struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	RequestID string `json:"request_id"`
	UUID      string `json:"uuid"`
	Priority  string `json:"priority"`
	Request   struct {
		Subtype string `json:"subtype"`
		Mode    string `json:"mode"`
		Model   string `json:"model"`
	} `json:"request"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

func (s *shim) readStdin(init codex.InitializeResponse) error {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	initialized := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var f claudeFrame
		if err := json.Unmarshal([]byte(line), &f); err != nil {
			continue
		}
		switch f.Type {
		case "control_request":
			sub := f.Request.Subtype
			if sub == "" {
				sub = f.Subtype
			}
			s.handleControl(f.RequestID, sub, f.Request.Mode, f.Request.Model, init, &initialized)
		case "control_response":
			s.handleControlResponse(line)
		case "user":
			input, content, text := s.parseUserContent(f.Message.Content)
			if len(input) == 0 {
				continue
			}
			s.handleUser(input, content, text, f.UUID, f.Priority)
		}
	}
	return nil
}

func (s *shim) handleControl(requestID, subtype, mode, model string, init codex.InitializeResponse, initialized *bool) {
	switch subtype {
	case "initialize":
		if !*initialized {
			*initialized = true
			models := []any{}
			if s.model != "" {
				name := s.displayName
				if name == "" {
					name = s.model
				}
				models = append(models, map[string]any{"value": s.model, "displayName": name, "description": "Codex"})
			}
			s.emitControlResponse(requestID, map[string]any{
				"claude_code_version":     "codex-ui-shim",
				"models":                  models,
				"commands":                []any{},
				"agents":                  []any{},
				"output_style":            "default",
				"current_permission_mode": s.opt.permissionMode,
				"account":                 map[string]any{"tokenSource": "codex", "apiProvider": "codex"},
				"session_state":           "idle",
				"capabilities":            []any{},
			})
			s.emitSystemInit()
		} else {
			s.emitControlResponse(requestID, map[string]any{})
		}
	case "interrupt":
		s.mu.Lock()
		turnID := s.activeTurn
		s.mu.Unlock()
		if turnID != "" {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_, _ = s.client.Request(ctx, "turn/interrupt", map[string]any{"threadId": s.threadID, "turnId": turnID})
			}()
		}
		s.emitControlResponse(requestID, map[string]any{})
	case "set_permission_mode":
		s.opt.permissionMode = mode
		s.emitControlResponse(requestID, map[string]any{})
		s.emit(map[string]any{"type": "system", "subtype": "status", "permissionMode": mode})
		// Codex 的权限是 Approval Policy × Sandbox Mode 两轴：立刻更新线程设置，
		// 下一次工具判定起按新档位走（下一轮 turn/start 还会再带一次覆盖）。
		go func(threadID string, approval string, policy map[string]any) {
			if threadID == "" {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = s.client.Request(ctx, "thread/settings/update", map[string]any{
				"threadId":       threadID,
				"approvalPolicy": approval,
				"sandboxPolicy":  policy,
			})
		}(s.threadID, approvalPolicyFor(mode), sandboxPolicyFor(mode, s.opt.cwd))
	case "set_model":
		if model != "" {
			s.mu.Lock()
			s.opt.model = model
			s.mu.Unlock()
		}
		s.emitControlResponse(requestID, map[string]any{})
	default:
		s.emitControlError(requestID, "unsupported_request", "unsupported control request subtype")
	}
}

func (s *shim) handleUser(input []any, transcriptContent any, text, uuid, priority string) {
	if uuid == "" {
		uuid = newUUID()
	}
	if transcriptContent == nil {
		transcriptContent = text
	}
	// `/compact` 是本地命令：转给 Codex 的 thread/compact/start，不当作一条用户消息发给模型
	// （否则它会被当成普通文本，模型只会回一句「没有可压缩的内容」）。
	if priority == "" && len(input) == 1 {
		if t, ok := transcriptContent.(string); ok && strings.TrimSpace(t) == "/compact" {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if _, err := s.client.Request(ctx, "thread/compact/start", map[string]any{"threadId": s.threadID}); err != nil {
				s.emit(map[string]any{"type": "system", "subtype": "error", "content": "上下文压缩失败: " + err.Error()})
				s.emitResult("error_during_execution", true, "上下文压缩失败: "+err.Error(), 0)
			}
			return
		}
	}
	s.appendTranscript(map[string]any{
		"type":               "user",
		"uuid":               uuid,
		"sessionId":          s.opt.sessionID,
		"cwd":                s.opt.cwd,
		"timestamp":          time.Now().UTC().Format(time.RFC3339Nano),
		"message":            map[string]any{"role": "user", "content": transcriptContent},
		"parent_tool_use_id": nil,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// 插话（priority=now）：有进行中的回合就走 Codex 的 turn/steer 并进这一轮，
	// 不新开回合（不重置本轮缓冲与计时）；steer 失败再退回普通 turn/start。
	if priority == "now" {
		s.mu.Lock()
		turnID := s.activeTurn
		s.mu.Unlock()
		if turnID != "" {
			_, err := s.client.Request(ctx, "turn/steer", map[string]any{
				"threadId":       s.threadID,
				"expectedTurnId": turnID,
				"input":          input,
			})
			if err == nil {
				return
			}
		}
	}
	s.mu.Lock()
	s.agentBuf = map[string]*strings.Builder{}
	s.reasonBuf = map[string]*strings.Builder{}
	s.finalText = ""
	s.turnStarted = time.Now()
	s.lastUsage = tokenUsage{}
	s.mu.Unlock()

	turnParams := map[string]any{
		"threadId":       s.threadID,
		"input":          input,
		"approvalPolicy": approvalPolicyFor(s.opt.permissionMode),
		"sandboxPolicy":  sandboxPolicyFor(s.opt.permissionMode, s.opt.cwd),
	}
	if e := strings.TrimSpace(s.opt.effort); e != "" && e != "default" && e != "none" {
		turnParams["effort"] = e
	}
	raw, err := s.client.Request(ctx, "turn/start", turnParams)
	if err != nil {
		s.emit(map[string]any{
			"type": "system", "subtype": "error",
			"content": "Codex 拒绝了本轮请求: " + err.Error(),
		})
		s.emitResult("error_during_execution", true, "Codex 请求失败: "+err.Error(), 0)
		return
	}
	var resp struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(raw, &resp) == nil && resp.Turn.ID != "" {
		s.mu.Lock()
		s.activeTurn = resp.Turn.ID
		s.mu.Unlock()
	}
}

// parseUserContent 把 claude 用户消息的 content 拆成 Codex 的 input 条目：
// 文本原样给 text，内联图片写进 CODEX_HOME/uploads 后给 localImage（Codex 不接受
// 内联 base64）。同时返回适合落进转录的 content 与纯文本摘要。
func (s *shim) parseUserContent(raw json.RawMessage) (input []any, transcript any, text string) {
	if len(raw) == 0 {
		return nil, nil, ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		if str == "" {
			return nil, nil, ""
		}
		return []any{map[string]any{"type": "text", "text": str, "text_elements": []any{}}}, str, str
	}
	var blocks []map[string]any
	if json.Unmarshal(raw, &blocks) != nil {
		return nil, nil, ""
	}
	var parts []string
	for _, b := range blocks {
		typ, _ := b["type"].(string)
		switch typ {
		case "text":
			t, _ := b["text"].(string)
			if t == "" {
				continue
			}
			input = append(input, map[string]any{"type": "text", "text": t, "text_elements": []any{}})
			parts = append(parts, t)
		case "image":
			src, _ := b["source"].(map[string]any)
			if src == nil {
				continue
			}
			if data, _ := src["data"].(string); data != "" {
				if file := s.saveInlineImage(data, fmt.Sprint(src["media_type"])); file != "" {
					input = append(input, map[string]any{"type": "localImage", "path": file})
					parts = append(parts, "[图片]")
				}
			}
		case "localImage":
			if p, _ := b["path"].(string); p != "" {
				input = append(input, map[string]any{"type": "localImage", "path": p})
				parts = append(parts, "[图片]")
			}
		case "document":
			parts = append(parts, "[附件]")
		}
	}
	if len(input) == 0 {
		return nil, nil, ""
	}
	text = strings.Join(parts, "\n")
	if len(blocks) > 0 {
		transcript = blocks
	} else {
		transcript = text
	}
	return input, transcript, text
}

// saveInlineImage 把内联 base64 图片写到 CODEX_HOME/uploads/<随机名>，返回绝对路径。
func (s *shim) saveInlineImage(b64, mediaType string) string {
	if i := strings.IndexByte(b64, ','); strings.HasPrefix(b64, "data:") && i >= 0 {
		b64 = b64[i+1:]
	}
	ext := ".bin"
	switch strings.ToLower(mediaType) {
	case "image/png":
		ext = ".png"
	case "image/jpeg", "image/jpg":
		ext = ".jpg"
	case "image/gif":
		ext = ".gif"
	case "image/webp":
		ext = ".webp"
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(data) == 0 {
		return ""
	}
	dir := filepath.Join(s.home, "uploads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	path := filepath.Join(dir, newUUID()+ext)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

// ---- Codex 通知 → claude 帧 ----

func (s *shim) onNotification(method string, params json.RawMessage) {
	var p struct {
		ThreadID string          `json:"threadId"`
		TurnID   string          `json:"turnId"`
		ItemID   string          `json:"itemId"`
		Delta    string          `json:"delta"`
		Item     json.RawMessage `json:"item"`
		Turn     struct {
			ID         string `json:"id"`
			Status     string `json:"status"`
			DurationMs int    `json:"durationMs"`
			Error      *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"turn"`
		TokenUsage struct {
			Last tokenUsage `json:"last"`
		} `json:"tokenUsage"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	switch method {
	case "turn/started":
		s.mu.Lock()
		if p.Turn.ID != "" {
			s.activeTurn = p.Turn.ID
		}
		s.mu.Unlock()
	case "item/started":
		s.onItemStarted(p.Item)
	case "item/agentMessage/delta":
		s.mu.Lock()
		b := s.agentBuf[p.ItemID]
		if b == nil {
			b = &strings.Builder{}
			s.agentBuf[p.ItemID] = b
		}
		b.WriteString(p.Delta)
		s.mu.Unlock()
		s.emit(map[string]any{
			"type":       "stream_event",
			"session_id": s.opt.sessionID,
			"event": map[string]any{
				"type":  "content_block_delta",
				"index": 0,
				"delta": map[string]any{"type": "text_delta", "text": p.Delta},
			},
		})
	case "item/reasoning/summaryTextDelta":
		s.mu.Lock()
		b := s.reasonBuf[p.ItemID]
		if b == nil {
			b = &strings.Builder{}
			s.reasonBuf[p.ItemID] = b
		}
		b.WriteString(p.Delta)
		s.mu.Unlock()
		s.emit(map[string]any{
			"type":       "stream_event",
			"session_id": s.opt.sessionID,
			"event": map[string]any{
				"type":  "content_block_delta",
				"index": 0,
				"delta": map[string]any{"type": "thinking_delta", "thinking": p.Delta},
			},
		})
	case "item/completed":
		s.onItemCompleted(p.Item)
	case "thread/tokenUsage/updated":
		s.mu.Lock()
		s.lastUsage = p.TokenUsage.Last
		s.mu.Unlock()
	case "turn/completed":
		s.onTurnCompleted(p.Turn.Status, p.Turn.DurationMs, p.Turn.Error)
	case "error":
		msg := p.Error.Message
		if msg == "" {
			msg = string(params)
		}
		s.emit(map[string]any{"type": "system", "subtype": "error", "content": msg})
	}
}

func (s *shim) onItemStarted(raw json.RawMessage) {
	var item struct {
		Type    string     `json:"type"`
		ID      string     `json:"id"`
		Command string     `json:"command"`
		Changes []itemDiff `json:"changes"`
	}
	if json.Unmarshal(raw, &item) != nil {
		return
	}
	switch item.Type {
	case "commandExecution":
		s.emitToolUseStart(item.ID, []any{
			map[string]any{
				"type":  "tool_use",
				"id":    item.ID,
				"name":  "Bash",
				"input": map[string]any{"command": item.Command},
			},
		})
	case "fileChange":
		s.emitToolUseStart(item.ID, fileChangeBlocks(item.ID, item.Changes))
	case "mcpToolCall":
		var mc struct {
			Server    string          `json:"server"`
			Tool      string          `json:"tool"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(raw, &mc)
		input := mc.Arguments
		if len(input) == 0 || string(input) == "null" {
			input = json.RawMessage(`{}`)
		}
		s.emitToolUseStart(item.ID, []any{map[string]any{
			"type":  "tool_use",
			"id":    item.ID,
			"name":  "mcp__" + mc.Server + "__" + mc.Tool,
			"input": input,
		}})
	}
}

type itemDiff struct {
	Path string `json:"path"`
	Kind struct {
		Type string `json:"type"`
	} `json:"kind"`
	Diff string `json:"diff"`
}

// fileChangeBlocks 把 Codex 的 fileChange 条目映射成 claude 文件工具卡片：
// 新建 → Write(file_path, content)；修改 / 删除 → Edit(file_path, old_string, new_string)。
// 补丁文本同时随 tool_result 的 structuredPatch 发出（前端按行级 diff 渲染）。
func fileChangeBlocks(itemID string, changes []itemDiff) []any {
	out := make([]any, 0, len(changes))
	for i, c := range changes {
		added, removed := diffSides(c.Diff)
		toolID := fmt.Sprintf("%s:%d", itemID, i)
		if c.Kind.Type == "add" {
			out = append(out, map[string]any{
				"type":  "tool_use",
				"id":    toolID,
				"name":  "Write",
				"input": map[string]any{"file_path": c.Path, "content": strings.Join(added, "\n")},
			})
		} else {
			out = append(out, map[string]any{
				"type": "tool_use",
				"id":   toolID,
				"name": "Edit",
				"input": map[string]any{
					"file_path":  c.Path,
					"old_string": strings.Join(removed, "\n"),
					"new_string": strings.Join(added, "\n"),
				},
			})
		}
	}
	return out
}

func (s *shim) emitToolUseStart(itemID string, blocks []any) {
	if len(blocks) == 0 {
		return
	}
	s.mu.Lock()
	if s.emitted[itemID] {
		s.mu.Unlock()
		return
	}
	s.emitted[itemID] = true
	s.mu.Unlock()
	s.emitAssistantBlocks(itemID, blocks)
}

func (s *shim) onItemCompleted(raw json.RawMessage) {
	var item map[string]any
	if json.Unmarshal(raw, &item) != nil {
		return
	}
	typ, _ := item["type"].(string)
	id, _ := item["id"].(string)
	switch typ {
	case "agentMessage":
		text, _ := item["text"].(string)
		phase, _ := item["phase"].(string)
		s.mu.Lock()
		if text == "" && s.agentBuf[id] != nil {
			text = s.agentBuf[id].String()
		}
		if phase == "final_answer" || s.finalText == "" {
			s.finalText = text
		}
		delete(s.agentBuf, id)
		s.mu.Unlock()
		if text == "" {
			return
		}
		s.emitAssistantBlocks(id, []any{map[string]any{"type": "text", "text": text}})
	case "reasoning":
		var summary []string
		if arr, ok := item["summary"].([]any); ok {
			for _, v := range arr {
				if s, ok := v.(string); ok && s != "" {
					summary = append(summary, s)
				}
			}
		}
		s.mu.Lock()
		if len(summary) == 0 && s.reasonBuf[id] != nil {
			if b := strings.TrimSpace(s.reasonBuf[id].String()); b != "" {
				summary = []string{b}
			}
		}
		delete(s.reasonBuf, id)
		s.mu.Unlock()
		if len(summary) == 0 {
			return
		}
		s.emitAssistantBlocks(id, []any{map[string]any{"type": "thinking", "thinking": strings.Join(summary, "\n\n")}})
	case "commandExecution":
		status, _ := item["status"].(string)
		output, _ := item["aggregatedOutput"].(string)
		if output == "" {
			output = "(无输出)"
		}
		cmd, _ := item["command"].(string)
		s.emitToolUseStart(id, []any{map[string]any{
			"type":  "tool_use",
			"id":    id,
			"name":  "Bash",
			"input": map[string]any{"command": cmd},
		}})
		s.emitToolResult(id, output, status != "completed", nil)
	case "mcpToolCall":
		status, _ := item["status"].(string)
		var mc struct {
			Server    string          `json:"server"`
			Tool      string          `json:"tool"`
			Arguments json.RawMessage `json:"arguments"`
			Result    json.RawMessage `json:"result"`
			Error     json.RawMessage `json:"error"`
		}
		if b, err := json.Marshal(item); err == nil {
			_ = json.Unmarshal(b, &mc)
		}
		input := mc.Arguments
		if len(input) == 0 || string(input) == "null" {
			input = json.RawMessage(`{}`)
		}
		s.emitToolUseStart(id, []any{map[string]any{
			"type":  "tool_use",
			"id":    id,
			"name":  "mcp__" + mc.Server + "__" + mc.Tool,
			"input": input,
		}})
		out := string(mc.Result)
		isErr := status != "completed"
		if len(mc.Error) > 0 && string(mc.Error) != "null" {
			out = string(mc.Error)
			isErr = true
		}
		if out == "" || out == "null" {
			out = "(无输出)"
		}
		s.emitToolResult(id, out, isErr, nil)
	case "contextCompaction":
		// Codex 手动 / 自动压缩的条目 → claude 的 compact_boundary 提示。
		s.emit(map[string]any{"type": "system", "subtype": "compact_boundary", "content": "上下文已压缩"})
	case "fileChange":
		status, _ := item["status"].(string)
		var changes []itemDiff
		if rawChanges, ok := item["changes"]; ok {
			if b, err := json.Marshal(rawChanges); err == nil {
				_ = json.Unmarshal(b, &changes)
			}
		}
		s.emitToolUseStart(id, fileChangeBlocks(id, changes))
		for i, c := range changes {
			toolID := fmt.Sprintf("%s:%d", id, i)
			structured := map[string]any{
				"filePath":        c.Path,
				"structuredPatch": parseUnifiedPatch(c.Diff),
			}
			s.emitToolResult(toolID, c.Diff, status == "failed" || status == "declined", structured)
		}
	}
}

// diffSides 从 unified diff 里取出新增行与删除行（不含 +/- 前缀）。
func diffSides(diff string) (added, removed []string) {
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---"):
			continue
		case strings.HasPrefix(line, "+"):
			added = append(added, line[1:])
		case strings.HasPrefix(line, "-"):
			removed = append(removed, line[1:])
		}
	}
	return added, removed
}

// parseUnifiedPatch 把 unified diff 折成前端 structuredPatch 用的 hunk 数组。
func parseUnifiedPatch(diff string) []map[string]any {
	var hunks []map[string]any
	var cur map[string]any
	var hlines []string
	flush := func() {
		if cur == nil {
			return
		}
		cur["lines"] = hlines
		hunks = append(hunks, cur)
		cur = nil
		hlines = nil
	}
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "@@") {
			flush()
			fields := strings.Fields(line)
			if len(fields) < 3 {
				continue
			}
			os_, ol := parseHunkRange(fields[1], '-')
			ns, nl := parseHunkRange(fields[2], '+')
			cur = map[string]any{"oldStart": os_, "oldLines": ol, "newStart": ns, "newLines": nl}
			continue
		}
		if cur == nil {
			continue
		}
		if strings.HasPrefix(line, "\\ No newline") || strings.HasPrefix(line, "diff ") ||
			strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		if line == "" {
			hlines = append(hlines, " ")
		} else if line[0] == '+' || line[0] == '-' || line[0] == ' ' {
			hlines = append(hlines, line)
		}
	}
	flush()
	return hunks
}

func parseHunkRange(field string, sign byte) (int, int) {
	field = strings.TrimPrefix(field, string(sign))
	start, count := field, "1"
	if i := strings.IndexByte(field, ','); i >= 0 {
		start, count = field[:i], field[i+1:]
	}
	s, _ := strconv.Atoi(start)
	n, _ := strconv.Atoi(count)
	return s, n
}

func (s *shim) emitAssistantBlocks(itemID string, blocks []any) {
	model := s.model
	if model == "" {
		model = "codex"
	}
	msg := map[string]any{
		"type":       "assistant",
		"session_id": s.opt.sessionID,
		"uuid":       newUUID(),
		"message": map[string]any{
			"id":      "msg_" + itemID,
			"type":    "message",
			"role":    "assistant",
			"model":   model,
			"content": blocks,
			"usage":   map[string]any{"input_tokens": 0, "output_tokens": 0},
		},
		"parent_tool_use_id": nil,
	}
	s.emit(msg)
	s.appendTranscript(map[string]any{
		"type":               "assistant",
		"uuid":               newUUID(),
		"sessionId":          s.opt.sessionID,
		"cwd":                s.opt.cwd,
		"timestamp":          time.Now().UTC().Format(time.RFC3339Nano),
		"message":            msg["message"],
		"parent_tool_use_id": nil,
	})
}

func (s *shim) emitToolResult(toolUseID, content string, isError bool, structured any) {
	msg := map[string]any{
		"type":       "user",
		"session_id": s.opt.sessionID,
		"uuid":       newUUID(),
		"message": map[string]any{
			"role": "user",
			"content": []any{map[string]any{
				"type":        "tool_result",
				"tool_use_id": toolUseID,
				"content":     content,
				"is_error":    isError,
			}},
		},
		"parent_tool_use_id": nil,
	}
	if structured != nil {
		msg["tool_use_result"] = structured
	}
	s.emit(msg)
	row := map[string]any{
		"type":               "user",
		"uuid":               newUUID(),
		"sessionId":          s.opt.sessionID,
		"cwd":                s.opt.cwd,
		"timestamp":          time.Now().UTC().Format(time.RFC3339Nano),
		"message":            msg["message"],
		"parent_tool_use_id": nil,
	}
	if structured != nil {
		row["tool_use_result"] = structured
	}
	s.appendTranscript(row)
}

func (s *shim) onServerRequest(id json.RawMessage, method string, params json.RawMessage) {
	var p struct {
		ItemID  string  `json:"itemId"`
		Command string  `json:"command"`
		Cwd     string  `json:"cwd"`
		Reason  *string `json:"reason"`
	}
	_ = json.Unmarshal(params, &p)
	reason := ""
	if p.Reason != nil {
		reason = *p.Reason
	}
	requestID := "codex-perm-" + newUUID()
	switch method {
	case "item/commandExecution/requestApproval":
		s.permMu.Lock()
		s.permPending[requestID] = pendingPerm{codexID: append(json.RawMessage(nil), id...)}
		s.permMu.Unlock()
		s.emit(map[string]any{
			"type":       "control_request",
			"request_id": requestID,
			"request": map[string]any{
				"subtype":                "can_use_tool",
				"tool_name":              "Bash",
				"display_name":           "Bash",
				"description":            reason,
				"input":                  map[string]any{"command": p.Command, "cwd": p.Cwd, "description": reason},
				"tool_use_id":            p.ItemID,
				"permission_suggestions": []any{},
			},
		})
	case "item/fileChange/requestApproval":
		s.permMu.Lock()
		s.permPending[requestID] = pendingPerm{codexID: append(json.RawMessage(nil), id...)}
		s.permMu.Unlock()
		s.emit(map[string]any{
			"type":       "control_request",
			"request_id": requestID,
			"request": map[string]any{
				"subtype":                "can_use_tool",
				"tool_name":              "Edit",
				"display_name":           "文件修改",
				"description":            reason,
				"input":                  map[string]any{"item_id": p.ItemID, "reason": reason},
				"tool_use_id":            p.ItemID,
				"permission_suggestions": []any{},
			},
		})
	case "mcpServer/elicitation/request":
		s.onMCPElicitation(id, params)
	default:
		_ = s.client.RespondError(id, -32601, "unsupported request method: "+method)
	}
}

// onMCPElicitation 处理 Codex 的 MCP 工具审批（mcp_tool_call）与其它 elicitation。
// 审批型转成 claude 的 can_use_tool 卡片；其余 elicitation 当前没有对应 UI，明确拒绝。
func (s *shim) onMCPElicitation(id json.RawMessage, params json.RawMessage) {
	var p struct {
		ServerName string          `json:"serverName"`
		Message    string          `json:"message"`
		Mode       string          `json:"mode"`
		Meta       json.RawMessage `json:"_meta"`
	}
	if json.Unmarshal(params, &p) != nil {
		_ = s.client.RespondError(id, -32602, "bad elicitation params")
		return
	}
	var meta struct {
		Kind       string          `json:"codex_approval_kind"`
		ToolName   string          `json:"tool_name"`
		ToolDesc   string          `json:"tool_description"`
		ToolParams json.RawMessage `json:"tool_params"`
	}
	if len(p.Meta) > 0 {
		_ = json.Unmarshal(p.Meta, &meta)
	}
	if meta.Kind != "mcp_tool_call" {
		// 非审批类 elicitation（需要用户填表 / 打开链接）：没有对应界面，直接拒绝。
		_ = s.client.Respond(id, map[string]any{"action": "decline"})
		return
	}
	requestID := "codex-perm-" + newUUID()
	s.permMu.Lock()
	s.permPending[requestID] = pendingPerm{codexID: append(json.RawMessage(nil), id...), kind: "mcp"}
	s.permMu.Unlock()
	input := meta.ToolParams
	if len(input) == 0 || string(input) == "null" {
		input = json.RawMessage(`{}`)
	}
	toolName := meta.ToolName
	s.emit(map[string]any{
		"type":       "control_request",
		"request_id": requestID,
		"request": map[string]any{
			"subtype":                "can_use_tool",
			"tool_name":              "mcp__" + p.ServerName + "__" + toolName,
			"display_name":           toolName,
			"description":            p.Message,
			"input":                  input,
			"tool_use_id":            "",
			"permission_suggestions": []any{},
		},
	})
}

func (s *shim) handleControlResponse(line string) {
	var frame struct {
		Response struct {
			RequestID string `json:"request_id"`
			Response  struct {
				Behavior string `json:"behavior"`
				Message  string `json:"message"`
			} `json:"response"`
		} `json:"response"`
	}
	if json.Unmarshal([]byte(line), &frame) != nil {
		return
	}
	s.permMu.Lock()
	perm, ok := s.permPending[frame.Response.RequestID]
	if ok {
		delete(s.permPending, frame.Response.RequestID)
	}
	s.permMu.Unlock()
	if !ok {
		return
	}
	allow := frame.Response.Response.Behavior == "allow"
	if perm.kind == "mcp" {
		action := "decline"
		if allow {
			action = "accept"
		}
		_ = s.client.Respond(perm.codexID, map[string]any{"action": action, "content": map[string]any{}})
		return
	}
	decision := "decline"
	if allow {
		decision = "accept"
	}
	_ = s.client.Respond(perm.codexID, map[string]any{"decision": decision})
}

// cancelPendingApprovals 在本轮结束时把仍未决定的审批全部回成 cancel。
func (s *shim) cancelPendingApprovals() {
	s.permMu.Lock()
	pending := s.permPending
	s.permPending = map[string]pendingPerm{}
	s.permMu.Unlock()
	for _, perm := range pending {
		if perm.kind == "mcp" {
			_ = s.client.Respond(perm.codexID, map[string]any{"action": "cancel"})
			continue
		}
		_ = s.client.Respond(perm.codexID, map[string]any{"decision": "cancel"})
	}
}

func (s *shim) onTurnCompleted(status string, durationMs int, turnErr *struct {
	Message string `json:"message"`
}) {
	s.cancelPendingApprovals()
	s.mu.Lock()
	s.activeTurn = ""
	if durationMs == 0 && !s.turnStarted.IsZero() {
		durationMs = int(time.Since(s.turnStarted).Milliseconds())
	}
	final := s.finalText
	s.finalText = ""
	s.mu.Unlock()

	switch status {
	case "completed":
		s.emitResult("success", false, final, durationMs)
	case "interrupted":
		s.emitResult("error_during_execution", true, "[Request interrupted by user]", durationMs)
	default:
		reason := "Codex 本轮失败"
		if turnErr != nil && turnErr.Message != "" {
			reason = turnErr.Message
		}
		s.emitResult("error_during_execution", true, reason, durationMs)
	}
}

func (s *shim) emitResult(subtype string, isError bool, text string, durationMs int) {
	s.mu.Lock()
	u := s.lastUsage
	s.mu.Unlock()
	result := map[string]any{
		"type":            "result",
		"subtype":         subtype,
		"is_error":        isError,
		"duration_ms":     durationMs,
		"duration_api_ms": durationMs,
		"session_id":      s.opt.sessionID,
		"total_cost_usd":  0,
		"usage": map[string]any{
			"input_tokens":                u.InputTokens,
			"output_tokens":               u.OutputTokens,
			"cache_read_input_tokens":     u.CachedInputTokens,
			"cache_creation_input_tokens": u.CacheWriteTokens,
		},
	}
	if text != "" {
		result["result"] = text
	}
	if isError {
		result["errors"] = []string{text}
	}
	s.emit(result)
}

// ---- claude 转录追加 ----

func (s *shim) transcriptPath() string {
	home := os.Getenv("HOME")
	if home == "" {
		home = filepath.Join(defaultDataDir(), "claude")
	}
	slug := slugify(s.opt.cwd)
	return filepath.Join(home, ".claude", "projects", slug, s.opt.sessionID+".jsonl")
}

func slugify(cwd string) string {
	var b strings.Builder
	for _, r := range cwd {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

func (s *shim) appendTranscript(row map[string]any) {
	path := s.transcriptPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	b, err := json.Marshal(row)
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]),
		hex.EncodeToString(b[4:6]),
		hex.EncodeToString(b[6:8]),
		hex.EncodeToString(b[8:10]),
		hex.EncodeToString(b[10:16]),
	)
}

// approvalPolicyFor / sandbox*For 把权限值折到 Codex 的两根轴。取值可以是新的
// 规范令牌 `codex:<approval>:<sandbox>`，也可以是旧对话里残留的 Claude 档位名
// （统一由 codexpolicy.Decode 迁移）。
func approvalPolicyFor(mode string) string {
	a, _ := codexpolicy.Decode(mode)
	return a
}

func sandboxModeFor(mode string) string {
	_, s := codexpolicy.Decode(mode)
	return s
}

func sandboxPolicyFor(mode, cwd string) map[string]any {
	_, sb := codexpolicy.Decode(mode)
	switch sb {
	case codexpolicy.SandboxDangerFull:
		return map[string]any{"type": "dangerFullAccess"}
	case codexpolicy.SandboxReadOnly:
		return map[string]any{"type": "readOnly", "networkAccess": false}
	default:
		roots := []string{}
		if cwd != "" {
			roots = append(roots, cwd)
		}
		return map[string]any{
			"type":                "workspaceWrite",
			"writableRoots":       roots,
			"networkAccess":       false,
			"excludeTmpdirEnvVar": false,
			"excludeSlashTmp":     false,
		}
	}
}

// applyUIProvider 把设置页选中的提供商/模型翻译成 Codex 的配置覆盖参数。
//
// settings.Env 给子进程注入的是 ANTHROPIC_BASE_URL（不带 /v1）、ANTHROPIC_MODEL、
// 以及二选一的 ANTHROPIC_API_KEY / ANTHROPIC_AUTH_TOKEN。Codex 走 OpenAI Responses，
// base_url 需要带 /v1，密钥统一走 Authorization: Bearer（env_key）。没选提供商时
// 返回 used=false，交回 config.toml 的默认配置。
func (s *shim) applyUIProvider() ([]string, bool) {
	base := strings.TrimSpace(os.Getenv("ANTHROPIC_BASE_URL"))
	model := strings.TrimSpace(s.opt.model)
	if model == "" {
		model = strings.TrimSpace(os.Getenv("ANTHROPIC_MODEL"))
	}
	if base == "" || model == "" {
		return nil, false
	}
	// settings.Env 按提供商认证方式二选一注入：Bearer 放 ANTHROPIC_AUTH_TOKEN，
	// x-api-key 放 ANTHROPIC_API_KEY。Codex 统一走 Authorization: Bearer（env_key）；
	// x-api-key 模式下再把同一个密钥额外放进 x-api-key 头，兼容只认这个头的端点。
	bearer := os.Getenv("ANTHROPIC_AUTH_TOKEN")
	apiKey := os.Getenv("ANTHROPIC_API_KEY")
	key := bearer
	if key == "" {
		key = apiKey
	}
	if key != "" {
		_ = os.Setenv("CODEXUI_PROVIDER_KEY", key)
	}
	base = strings.TrimRight(base, "/")
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	s.model = model
	s.uiProvider = true
	wireAPI := strings.TrimSpace(os.Getenv("CODEXUI_CODEX_WIRE_API"))
	if wireAPI != "chat" {
		wireAPI = "responses"
	}
	args := []string{
		"-c", fmt.Sprintf("model=%q", model),
		"-c", `model_provider="ui"`,
		"-c", `model_providers.ui.name="UI Provider"`,
		"-c", fmt.Sprintf("model_providers.ui.base_url=%q", base),
		"-c", fmt.Sprintf("model_providers.ui.wire_api=%q", wireAPI),
	}
	if key != "" {
		args = append(args, "-c", `model_providers.ui.env_key="CODEXUI_PROVIDER_KEY"`)
		if bearer == "" {
			args = append(args, "-c", `model_providers.ui.env_http_headers={"x-api-key"="CODEXUI_PROVIDER_KEY"}`)
		}
	}
	// 设置里为模型声明的上下文窗口 → Codex 的 model_context_window（否则它对
	// 自定义模型按默认窗口处理，压缩阈值会算错）。
	if cw := strings.TrimSpace(os.Getenv("CLAUDE_CODE_MAX_CONTEXT_TOKENS")); cw != "" {
		args = append(args, "-c", "model_context_window="+cw)
	}
	return args, true
}

// applyMCPConfig 把用户级 `.claude.json` 里的 mcpServers 翻成 Codex 的
// `mcp_servers.<name>` 配置覆盖。网关维护的内置服务（codexui / codexui-web /
// codexui-browser / codexui-office …）与用户自己加的服务都在这一份里。
func (s *shim) applyMCPConfig() []string {
	home := os.Getenv("HOME")
	if home == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		return nil
	}
	var cfg struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(b, &cfg) != nil || len(cfg.MCPServers) == 0 {
		return nil
	}
	names := make([]string, 0, len(cfg.MCPServers))
	for name := range cfg.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)
	var args []string
	for _, name := range names {
		if !validMCPName(name) {
			continue
		}
		srv := cfg.MCPServers[name]
		prefix := "mcp_servers." + name + "."
		if srv.Command != "" {
			args = append(args, "-c", prefix+"command="+tomlString(srv.Command))
			argList := make([]string, 0, len(srv.Args))
			for _, a := range srv.Args {
				argList = append(argList, tomlString(a))
			}
			args = append(args, "-c", prefix+"args=["+strings.Join(argList, ",")+"]")
			if len(srv.Env) > 0 {
				args = append(args, "-c", prefix+"env="+tomlTable(srv.Env))
			}
			// 内置服务启动很快；给 20s 余量，避免默认值下 NAS 冷启动误判失败。
			args = append(args, "-c", prefix+"startup_timeout_sec=20")
			continue
		}
		if srv.URL != "" {
			args = append(args, "-c", prefix+"url="+tomlString(srv.URL))
			if len(srv.Headers) > 0 {
				args = append(args, "-c", prefix+"http_headers="+tomlTable(srv.Headers))
			}
		}
	}
	// 预放行工具：把 ccweb 的 `mcp__<server>__<tool>` / `mcp__<server>__*` 规则
	// 翻成 Codex 的 MCP 工具审批模式 `approve`（否则每次内置搜索/浏览器/提醒都弹卡）。
	for _, rule := range s.opt.allowedTools {
		if !strings.HasPrefix(rule, "mcp__") {
			continue
		}
		rest := strings.TrimPrefix(rule, "mcp__")
		idx := strings.Index(rest, "__")
		if idx <= 0 || idx+2 >= len(rest) {
			continue
		}
		server, tool := rest[:idx], rest[idx+2:]
		if !validMCPName(server) {
			continue
		}
		if tool == "*" {
			args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.default_tools_approval_mode=%q", server, "approve"))
			continue
		}
		if validMCPName(tool) {
			args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.tools.%s.approval_mode=%q", server, tool, "approve"))
		}
	}
	return args
}

// validMCPName 只放行能直接作为 TOML bare key 用的名字，其余跳过（-c 的点分路径
// 不支持转义引号的键）。
func validMCPName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func tomlString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

func tomlTable(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+tomlString(m[k]))
	}
	return "{" + strings.Join(parts, ",") + "}"
}
