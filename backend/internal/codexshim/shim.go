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
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"codexui/backend/internal/codex"
	"codexui/backend/internal/codexpolicy"
	"codexui/backend/internal/mcp"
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

// Version 由 main 注入（与主程序版本一致）；直接调用 shim 测试时允许保持 dev。
var Version = "dev"

// PrintHelp / PrintVersion 供 manager 的 supportsFlag 与版本探测调用。
func PrintHelp()    { fmt.Print(helpText) }
func PrintVersion() { fmt.Println("codex-ui-shim " + Version) }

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

	clientMu     sync.RWMutex
	client       *codex.Client
	sharedMode   bool
	sharedSocket string
	// 共享模式下按 thread 隔离所需的本地会话配置。
	providerKey     string
	providerBearer  bool
	providerBaseURL string
	providerWireAPI string
	providerArgs    []string
	reconnectMu     sync.Mutex
	// rpcRequest 仅单测注入：/usage 的官方费用与额度走假 RPC 验证降级路径。
	rpcRequest rpcRequester

	// stdout 由 stdin 协程与 app-server 通知协程并发写，必须串行。
	omMu sync.Mutex

	mu            sync.Mutex
	threadID      string
	activeTurn    string
	agentBuf      map[string]*strings.Builder
	reasonBuf     map[string]*strings.Builder
	finalText     string
	turnStarted   time.Time
	lastUsage     tokenUsage
	threadTotal   tokenUsage
	lastUsageTot  int
	usageSeq      int
	contextWindow int
	// contextWindowOverride 是设置页模型元数据声明的窗口（CLAUDE_CODE_MAX_CONTEXT_TOKENS）；
	// Codex 的 tokenUsage.modelContextWindow 对自定义模型可能回落到内置保守值，
	// 界面展示与 /context 应优先用用户声明的那个。
	contextWindowOverride int
	displayName           string
	uiProvider            bool
	// lastGoalKey 去重 /goal 状态通知：只在 status 或 objective 变化时落一条。
	lastGoalKey string

	// 审批：Codex 服务端请求 id ↔ 转发给 claude 侧的 request_id。
	permMu      sync.Mutex
	permPending map[string]pendingPerm
	emitted     map[string]bool

	// MCP OAuth 登录子进程（按服务名保存；见 mcp_login.go）。
	mcpMu     sync.Mutex
	mcpLogins map[string]*mcpLogin
}

type pendingPerm struct {
	codexID json.RawMessage
	// kind 取值：""（命令/文件审批）、"mcp"（MCP 工具审批 elicitation）、
	// "mcp_form"（MCP 标准 form / 可转换的 openai/form → AskUserQuestion 卡片）、
	// "mcp_raw_form"（任意 schema 的 openai/form → 原始 JSON 表单卡片）、
	// "ask"（模型提问 requestUserInput）、"permissions"（额外权限申请）、
	// "legacy_exec" / "legacy_patch"（旧版 ReviewDecision 审批）。
	// 回包形状随 kind 不同而不同（见 handleControlResponse）。
	kind string
	// originalInput 是发给前端的 can_use_tool input，用于发现「编辑后运行」。
	// Codex 的审批回包不支持替换输入：用户改了内容就拒绝而不是照旧执行。
	originalInput json.RawMessage
	// askIDs 仅在 kind=="ask" 时使用：claude 的 answers 以问题原文为键，
	// Codex 的 answers 以 question id 为键。
	askIDs map[string]string
	// formMeta 仅在 kind=="mcp_form" 时使用：问题文本 → 表单字段元信息，
	// 回包时据此把 claude 的 answers 还原成 MCP elicitation 的 content（含类型转换）。
	formMeta map[string]formFieldMeta
	// permissions 仅在 kind=="permissions" 时使用：批准时原样授予申请的那份权限。
	permissions json.RawMessage
	// suggestions 非空时代替默认的空 permission_suggestions 发给前端。
	suggestions []any
	// execpolicy 仅在 command 审批带 proposedExecpolicyAmendment（或
	// availableDecisions 的 acceptWithExecpolicyAmendment）时使用：
	// 用户回「始终允许此类命令」时原样作为 acceptWithExecpolicyAmendment 的规则。
	execpolicy []string
	// networkAmendments 是本次命令审批允许应用的网络策略修订（host+action）：
	// 用户回 networkPolicy 建议且命中这里时，回 applyNetworkPolicyAmendment。
	networkAmendments []networkPolicyAmendment
	// denyDecision 是拒绝时回给 Codex 的 decision：默认 decline；若
	// availableDecisions 只给了 cancel，则用 cancel。
	denyDecision string
	// canAllow / canDeny 仅在 availableDecisions 明确收窄时写入；nil 表示默认可行。
	canAllow *bool
	canDeny  *bool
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
	defer sh.closeMCPLogins()
	if err := sh.run(); err != nil {
		fmt.Fprintln(os.Stderr, "codex-shim:", err)
		return 1
	}
	return 0
}

func (s *shim) run() error {
	// 界面上选中的提供商 / 模型（settings.Env 注入的 ANTHROPIC_*）→ Codex 的
	// `-c` 覆盖（stdio 模式）或 thread 级 config 覆盖（共享模式）。
	providerArgs, _ := s.applyUIProvider()
	s.providerArgs = append([]string(nil), providerArgs...)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var init codex.InitializeResponse
	var err error
	sharedSocket := strings.TrimSpace(os.Getenv("CODEXUI_CODEX_APP_SERVER_SOCKET"))
	if strings.TrimSpace(os.Getenv("CODEXUI_CODEX_APP_SERVER_MODE")) == "shared" && sharedSocket != "" {
		s.sharedMode = true
		s.sharedSocket = sharedSocket
		client := codex.NewUnixClient(sharedSocket)
		s.installClientHandlers(client)
		init, err = client.Start(ctx)
		if err == nil {
			s.setClient(client)
		} else {
			s.sharedMode = false
			s.sharedSocket = ""
			fmt.Fprintln(os.Stderr, "codex-shim: 连接共享 app-server 失败，回落每会话进程:", err)
		}
	}
	if s.getClient() == nil {
		init, err = s.startLocalClient(ctx)
		if err != nil {
			return err
		}
	}
	defer s.closeClient()
	defer s.interruptActiveTurn(time.Second)
	if err := s.openThread(); err != nil {
		return err
	}
	// 共享 daemon 不会因为某个 shim 退出就取消该 Thread 上正在进行的回合；收到
	// manager 的 SIGTERM 时先发 turn/interrupt，再关闭连接退出，避免后台继续跑。
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)
	stopSig := make(chan struct{})
	defer close(stopSig)
	go func() {
		select {
		case <-sigCh:
			s.interruptActiveTurn(time.Second)
			s.closeClient()
			s.closeMCPLogins()
			os.Exit(0)
		case <-stopSig:
		}
	}()
	return s.readStdin(init)
}

// interruptActiveTurn 在共享模式下结束时中断本 shim 当前正在跑的回合。
func (s *shim) interruptActiveTurn(timeout time.Duration) {
	if !s.sharedMode {
		return
	}
	s.mu.Lock()
	turnID := s.activeTurn
	threadID := s.threadID
	s.mu.Unlock()
	if turnID == "" || threadID == "" {
		return
	}
	c := s.getClient()
	if c == nil || !c.Alive() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, _ = c.Request(ctx, "turn/interrupt", map[string]any{"threadId": threadID, "turnId": turnID})
}

func (s *shim) installClientHandlers(c *codex.Client) {
	c.SetNotificationHandler(s.onNotification)
	c.SetRequestHandler(s.onServerRequest)
}

func (s *shim) setClient(c *codex.Client) {
	s.clientMu.Lock()
	old := s.client
	s.client = c
	s.clientMu.Unlock()
	if old != nil && old != c {
		_ = old.Close()
	}
}

func (s *shim) getClient() *codex.Client {
	s.clientMu.RLock()
	defer s.clientMu.RUnlock()
	return s.client
}

func (s *shim) closeClient() {
	if c := s.getClient(); c != nil {
		_ = c.Close()
	}
}

func (s *shim) respondClient(id json.RawMessage, result any) error {
	c := s.getClient()
	if c == nil {
		return errors.New("codex app-server 未连接")
	}
	return c.Respond(id, result)
}

func (s *shim) respondClientError(id json.RawMessage, code int, msg string) error {
	c := s.getClient()
	if c == nil {
		return errors.New("codex app-server 未连接")
	}
	return c.RespondError(id, code, msg)
}

// startLocalClient 启动本会话独立的 stdio app-server（每会话模式或共享模式回退）。
func (s *shim) startLocalClient(ctx context.Context) (codex.InitializeResponse, error) {
	client := codex.NewClient(s.bin, s.home)
	s.installClientHandlers(client)
	extraArgs := append([]string(nil), s.providerArgs...)
	extraArgs = append(extraArgs, "-c", mcpCredentialStoreArg)
	extraArgs = append(extraArgs, s.applyMCPConfig()...)
	if len(extraArgs) > 0 {
		client.SetAppServerArgs(extraArgs...)
	}
	init, err := client.Start(ctx)
	if err != nil {
		return init, err
	}
	s.setClient(client)
	return init, nil
}

// ensureConnected 在发请求前确认连接仍活着；共享 daemon 崩溃后先重连并恢复当前
// Thread，仍失败则回落到本会话独立 app-server。
func (s *shim) ensureConnected(ctx context.Context) error {
	c := s.getClient()
	if c != nil && c.Alive() {
		return nil
	}
	if !s.sharedMode {
		if c == nil {
			return errors.New("codex app-server 未连接")
		}
		return errors.New("codex app-server 已关闭")
	}
	return s.reconnectShared(ctx)
}

func (s *shim) reconnectShared(ctx context.Context) error {
	s.reconnectMu.Lock()
	defer s.reconnectMu.Unlock()
	if c := s.getClient(); c != nil && c.Alive() {
		return nil
	}
	var lastErr error
	for attempt := 0; attempt < 6; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				lastErr = ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
			if ctx.Err() != nil {
				break
			}
		}
		tryCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		c := codex.NewUnixClient(s.sharedSocket)
		s.installClientHandlers(c)
		_, err := c.Start(tryCtx)
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		if tid := s.currentThreadID(); tid != "" {
			rctx, rcancel := context.WithTimeout(ctx, 10*time.Second)
			params := map[string]any{
				"threadId":       tid,
				"cwd":            s.opt.cwd,
				"approvalPolicy": approvalPolicyFor(s.opt.permissionMode),
				"sandbox":        sandboxModeFor(s.opt.permissionMode),
			}
			if cfg := s.threadConfig(); len(cfg) > 0 {
				params["config"] = cfg
			}
			if s.uiProvider && s.model != "" {
				params["model"] = s.model
				params["modelProvider"] = "ui"
			}
			raw, err := c.Request(rctx, "thread/resume", params)
			rcancel()
			if err != nil {
				_ = c.Close()
				lastErr = err
				continue
			}
			if err := s.adoptThread(raw); err != nil {
				_ = c.Close()
				lastErr = err
				continue
			}
		}
		s.setClient(c)
		return nil
	}
	if err := s.switchToLocal(ctx); err != nil {
		return fmt.Errorf("共享 app-server 重连失败: %v；回落本会话进程也失败: %w", lastErr, err)
	}
	return nil
}

func (s *shim) switchToLocal(ctx context.Context) error {
	if _, err := s.startLocalClient(ctx); err != nil {
		return err
	}
	s.sharedMode = false
	if tid := s.currentThreadID(); tid != "" {
		params := map[string]any{
			"threadId":       tid,
			"cwd":            s.opt.cwd,
			"approvalPolicy": approvalPolicyFor(s.opt.permissionMode),
			"sandbox":        sandboxModeFor(s.opt.permissionMode),
		}
		if s.uiProvider && s.model != "" {
			params["model"] = s.model
			params["modelProvider"] = "ui"
		}
		raw, err := s.requestRPC(ctx, "thread/resume", params)
		if err != nil {
			return err
		}
		return s.adoptThread(raw)
	}
	return nil
}

// ---- Thread 生命周期 ----

func (s *shim) threadMapFile(id string) string {
	return filepath.Join(s.home, "codexui", "threads", id+".json")
}

func (s *shim) lookupThread(id string) string {
	tid, _ := s.lookupThreadMapping(id)
	return tid
}

// threadMapping 是会话 → Codex thread 的持久映射。
//
// ForkLastTurnID 只在网关的「从某条回复分叉」里写：它由旧转录前缀里的
// codex_turn_id 反查出来，shim 在 thread/fork 时作为 lastTurnId 传给 Codex，
// 让分叉只保留到那条回复所在的 turn（整条分叉时为空）。
type threadMapping struct {
	ThreadID       string `json:"thread_id"`
	Fork           bool   `json:"fork"`
	ForkLastTurnID string `json:"fork_last_turn_id"`
}

func (s *shim) readThreadMapping(id string) threadMapping {
	b, err := os.ReadFile(s.threadMapFile(id))
	if err != nil {
		return threadMapping{}
	}
	var v threadMapping
	if json.Unmarshal(b, &v) != nil {
		return threadMapping{}
	}
	return v
}

// lookupThreadMapping 读取会话 → Codex thread 映射。fork=true 的映射是网关分叉对话时
// 写下的标记（旧会话一半会照着它发 thread/fork，而不是把同一条 thread 接着 resume）。
func (s *shim) lookupThreadMapping(id string) (string, bool) {
	m := s.readThreadMapping(id)
	return m.ThreadID, m.Fork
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
	sourceID := ""
	forkMarker := false
	forkLastTurnID := ""
	if s.opt.resumeID != "" {
		m := s.readThreadMapping(s.opt.resumeID)
		if m.ThreadID == "" {
			m = s.readThreadMapping(s.opt.sessionID)
		}
		sourceID, forkMarker, forkLastTurnID = m.ThreadID, m.Fork, m.ForkLastTurnID
	}

	if s.opt.resumeID != "" && sourceID != "" {
		params := map[string]any{
			"threadId":       sourceID,
			"cwd":            s.opt.cwd,
			"approvalPolicy": approvalPolicyFor(s.opt.permissionMode),
			"sandbox":        sandboxModeFor(s.opt.permissionMode),
		}
		if s.sharedMode {
			if cfg := s.threadConfig(); len(cfg) > 0 {
				params["config"] = cfg
			}
		}
		if s.uiProvider && s.model != "" {
			params["model"] = s.model
			params["modelProvider"] = "ui"
		}
		if s.opt.fork || forkMarker {
			if forkLastTurnID != "" {
				// Codex 的 thread/fork 支持 lastTurnId：只保留到这一轮（含），
				// 对应界面上的「从这条回复分叉」。没映射到 turn 时退回整条 fork。
				params["lastTurnId"] = forkLastTurnID
			}
			raw, err := s.requestRPC(ctx, "thread/fork", params)
			if err != nil && forkLastTurnID != "" {
				// 按指定 turn 截断失败（映射过期 / turn 已被清理）时退回整条 fork，
				// 至少保住上下文；整条也失败才新建空 thread。
				delete(params, "lastTurnId")
				raw, err = s.requestRPC(ctx, "thread/fork", params)
			}
			if err == nil {
				return s.adoptThread(raw)
			}
			// fork 失败就退回新建，保证会话能起来。
		} else {
			raw, err := s.requestRPC(ctx, "thread/resume", params)
			if err != nil {
				// 有映射的对话恢复失败（典型：Thread 被外部 CLI 删除）时**不能**
				// 退回 thread/start 新建空 Thread：那会静默丢掉上下文并用新 thread id
				// 覆盖映射。明确报错让调用方/用户知道 Codex 侧已不可恢复。
				return fmt.Errorf("恢复 Codex Thread 失败（thread/resume）：%w", err)
			}
			return s.adoptThread(raw)
		}
	}

	raw, err := s.requestRPC(ctx, "thread/start", s.threadStartParams())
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
	if s.sharedMode {
		if cfg := s.threadConfig(); len(cfg) > 0 {
			params["config"] = cfg
		}
		if s.uiProvider && s.model != "" {
			params["model"] = s.model
			params["modelProvider"] = "ui"
			return params
		}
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
	s.mu.Lock()
	s.threadID = resp.Thread.ID
	s.model = resp.Thread.Model
	s.mu.Unlock()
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
	raw, err := s.requestRPC(ctx, "model/list", map[string]any{"limit": 100})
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
		Subtype     string `json:"subtype"`
		Mode        string `json:"mode"`
		Model       string `json:"model"`
		ServerName  string `json:"serverName"`
		CallbackURL string `json:"callbackUrl"`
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
			s.handleControl(f.RequestID, sub, f.Request.Mode, f.Request.Model, f.Request.ServerName, f.Request.CallbackURL, init, &initialized)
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

func (s *shim) handleControl(requestID, subtype, mode, model, serverName, callbackURL string, init codex.InitializeResponse, initialized *bool) {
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
				_, _ = s.requestRPC(ctx, "turn/interrupt", map[string]any{"threadId": s.threadID, "turnId": turnID})
			}()
		}
		s.emitControlResponse(requestID, map[string]any{})
	case "set_permission_mode":
		s.mu.Lock()
		s.opt.permissionMode = mode
		s.mu.Unlock()
		s.emitControlResponse(requestID, map[string]any{})
		s.emit(map[string]any{"type": "system", "subtype": "status", "permissionMode": mode})
		// Codex 的权限是 Approval Policy × Sandbox Mode 两轴：下一轮 turn/start 会把
		// 新档位作为 override 带下去（app-server 的当前协议没有「改线程设置」的独立请求，
		// 旧代码调用的 thread/settings/update 在 0.180 不存在，只会在后台报错）。
		// 本轮已在进行时无法中途改已启动工具的判定，等下一轮生效。
	case "set_model":
		// 加热切换模型：Codex 的 model 是 turn/start 的 override，下一轮消息带上即可。
		// 跨提供商/推理档位仍由 manager 重开进程（新 shim 带新的 provider 环境）。
		if model != "" {
			s.mu.Lock()
			s.opt.model = model
			s.model = model
			s.mu.Unlock()
		}
		s.emitControlResponse(requestID, map[string]any{})
	case "mcp_status":
		// MCP 页的状态查询：转成 Codex 的 mcpServerStatus/list，回包形状按 claude 的
		// `{mcpServers:[...]}` 折好。异步执行，避免查询慢时卡住 stdin 读循环。
		s.mu.Lock()
		threadID := s.threadID
		s.mu.Unlock()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			params := map[string]any{"detail": "toolsAndAuthOnly"}
			if threadID != "" {
				params["threadId"] = threadID
			}
			entries, err := s.fetchMCPStatus(ctx, params)
			if err != nil {
				s.emitControlError(requestID, "mcp_status_failed", err.Error())
				return
			}
			s.emitControlResponse(requestID, map[string]any{"mcpServers": entries})
		}()
	case "mcp_reconnect":
		// Codex 没有单服务重连请求；重载 MCP 配置会按新配置重新连接（授权后常用）。
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if _, err := s.requestRPC(ctx, "config/mcpServer/reload", nil); err != nil {
				s.emitControlError(requestID, "mcp_reconnect_failed", err.Error())
				return
			}
			s.emitControlResponse(requestID, map[string]any{})
		}()
	case "mcp_authenticate":
		// 走 `codex mcp login --no-browser`：它监听 127.0.0.1 随机端口等回调，
		// 远程浏览器够不到，但会打印授权 URL 并从 stdin 接受粘贴回来的完整回调 URL。
		// 异步执行，避免网络元数据发现卡住 stdin 读循环。
		go func() {
			authURL, state, err := s.startMCPLogin(serverName)
			if err != nil {
				s.emitControlError(requestID, "mcp_auth_failed", err.Error())
				return
			}
			s.emitControlResponse(requestID, map[string]any{"authUrl": authURL, "state": state})
		}()
	case "mcp_oauth_callback_url":
		go func() {
			if err := s.submitMCPCallback(serverName, callbackURL); err != nil {
				s.emitControlError(requestID, "mcp_auth_callback_failed", err.Error())
				return
			}
			s.emitControlResponse(requestID, map[string]any{})
		}()
	case "mcp_cancel_auth":
		s.cancelMCPLogin(serverName)
		s.emitControlResponse(requestID, map[string]any{})
	case "mcp_clear_auth":
		go func() {
			if err := s.clearMCPAuth(serverName); err != nil {
				s.emitControlError(requestID, "mcp_clear_auth_failed", err.Error())
				return
			}
			s.emitControlResponse(requestID, map[string]any{})
		}()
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
	// 本地斜杠命令必须用 parseUserContent 折出来的纯文本（text）判断：前端发来的
	// content 通常是 `[{type:"text",text:"/compact"}]` 这种内容块数组，
	// transcriptContent 是数组而不是字符串——按字符串断言会让命令漏给模型。
	if cmd, arg := localSlashCommand(priority, len(input), text); cmd != "" {
		switch cmd {
		case "compact":
			// `/compact` 是本地命令：转给 Codex 的 thread/compact/start，不当作一条用户消息发给模型
			// （否则它会被当成普通文本，模型只会回一句「没有可压缩的内容」）。
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if _, err := s.requestRPC(ctx, "thread/compact/start", map[string]any{"threadId": s.threadID}); err != nil {
				s.emit(map[string]any{"type": "system", "subtype": "error", "content": "上下文压缩失败: " + err.Error()})
				s.emitResult("error_during_execution", true, "上下文压缩失败: "+err.Error(), 0)
			}
		case "goal":
			// `/goal ...`：claude 本地命令 → Codex 的 thread/goal/set|clear|get。
			s.handleGoalCommand(arg, uuid)
		case "context", "usage":
			// Codex 没有对应的本地命令输出，用已收到的 tokenUsage 自己拼一段可读摘要。
			s.emitLocalInfo("/"+cmd, uuid)
		}
		return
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
			_, err := s.requestRPC(ctx, "turn/steer", map[string]any{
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
	// 模型逐轮 override：设置页切模型（同一提供商内）只发 set_model 控制请求，
	// 不重开进程；这里把当前选中的模型带给 Codex，否则线程会一直用启动时的旧模型。
	if m := strings.TrimSpace(s.opt.model); m != "" && (s.uiProvider || strings.Contains(m, "/")) {
		turnParams["model"] = m
	}
	raw, err := s.requestRPC(ctx, "turn/start", turnParams)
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

// appendSlashTranscript 把本地斜杠命令按 claude 的 `<command-name>` 包装写进转录，
// 回放时前端能把它还原成用户气泡（见 lib/transcriptRows.userSlashCommandText）。
func (s *shim) appendSlashTranscript(name, args, uuid string) {
	text := "<command-name>/" + name + "</command-name>"
	if args != "" {
		text += "\n<command-args>" + args + "</command-args>"
	}
	s.appendTranscript(map[string]any{
		"type":               "user",
		"uuid":               uuid,
		"sessionId":          s.opt.sessionID,
		"cwd":                s.opt.cwd,
		"timestamp":          time.Now().UTC().Format(time.RFC3339Nano),
		"message":            map[string]any{"role": "user", "content": text},
		"parent_tool_use_id": nil,
	})
}

// localSlashCommand 识别由 shim 本地处理的斜杠命令。只看纯文本（parseUserContent
// 折出来的 text），不看原始 content 块数组——前端发的 content 通常是块数组。
func localSlashCommand(priority string, inputCount int, text string) (cmd, arg string) {
	if priority != "" || inputCount != 1 {
		return "", ""
	}
	t := strings.TrimSpace(text)
	switch {
	case t == "/compact":
		return "compact", ""
	case t == "/goal":
		return "goal", ""
	case strings.HasPrefix(t, "/goal ") || strings.HasPrefix(t, "/goal\n") || strings.HasPrefix(t, "/goal\t"):
		return "goal", strings.TrimSpace(t[len("/goal"):])
	case t == "/context":
		return "context", ""
	case t == "/usage":
		return "usage", ""
	}
	return "", ""
}

// handleGoalCommand 处理 `/goal <条件>` / `/goal clear` / `/goal`。
//
// 注意 `thread/goal/set` 在 Codex 里会**立刻启动一轮**（和 claude 的 /goal 一样由模型
// 接着干），所以这一步不自己发 result——交给随后的 turn/completed 发；clear 与查询
// 不启动回合，要自己补一条 result 把界面从「进行中」放下来。
func (s *shim) handleGoalCommand(arg, uuid string) {
	if uuid == "" {
		uuid = newUUID()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fail := func(what string, err error) {
		msg := what + "失败: " + err.Error()
		s.emit(map[string]any{"type": "system", "subtype": "error", "content": msg})
		s.emitResult("error_during_execution", true, msg, 0)
	}
	switch {
	case strings.EqualFold(arg, "clear"):
		s.appendSlashTranscript("goal", "clear", uuid)
		if _, err := s.requestRPC(ctx, "thread/goal/clear", map[string]any{"threadId": s.threadID, "origin": "user"}); err != nil {
			fail("清除目标", err)
			return
		}
		s.emitResult("success", false, "", 0)
	case arg == "":
		raw, err := s.requestRPC(ctx, "thread/goal/get", map[string]any{"threadId": s.threadID})
		if err != nil {
			fail("查询目标", err)
			return
		}
		var resp struct {
			Goal *struct {
				Objective string `json:"objective"`
				Status    string `json:"status"`
			} `json:"goal"`
		}
		_ = json.Unmarshal(raw, &resp)
		text := "当前没有设置目标。"
		if resp.Goal != nil && resp.Goal.Objective != "" {
			text = "当前目标：" + resp.Goal.Objective + "（" + resp.Goal.Status + "）"
		}
		s.appendSlashTranscript("goal", "", uuid)
		s.emit(map[string]any{"type": "system", "subtype": "informational", "content": text})
		s.emitResult("success", false, "", 0)
	default:
		s.appendSlashTranscript("goal", arg, uuid)
		s.mu.Lock()
		s.agentBuf = map[string]*strings.Builder{}
		s.reasonBuf = map[string]*strings.Builder{}
		s.finalText = ""
		s.lastUsage = tokenUsage{}
		s.turnStarted = time.Now()
		s.mu.Unlock()
		if _, err := s.requestRPC(ctx, "thread/goal/set", map[string]any{
			"threadId": s.threadID, "objective": arg, "status": "active", "origin": "user",
		}); err != nil {
			fail("设置目标", err)
		}
	}
}

// formatTokensShort 把 token 数折成简短可读形式（如 1.2M / 34.5K）。
func formatTokensShort(n int) string {
	if n >= 1_000_000 {
		v := float64(n) / 1_000_000
		if v >= 10 {
			return fmt.Sprintf("%.0fM", v)
		}
		return fmt.Sprintf("%.1fM", v)
	}
	if n >= 1000 {
		v := float64(n) / 1000
		if v >= 100 {
			return fmt.Sprintf("%.0fK", v)
		}
		return fmt.Sprintf("%.1fK", v)
	}
	return strconv.Itoa(n)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// buildLocalInfo 生成 `/context` 与 `/usage` 的本地摘要文本（纯函数，便于单测）。
// /usage 的官方费用与额度由调用方传入；无官方数据时按降级文案输出。
func buildLocalInfo(cmd, model string, last, total tokenUsage, contextWindow int) string {
	return buildLocalInfoWithOfficial(cmd, model, last, total, contextWindow, officialUsageInfo{})
}

func buildLocalInfoWithOfficial(cmd, model string, last, total tokenUsage, contextWindow int, official officialUsageInfo) string {
	if model == "" {
		model = "codex"
	}
	if cmd == "/usage" {
		return buildUsageInfo(model, last, total, official)
	}
	lastInput, cacheRead, cacheCreate, output := claudeUsageFields(last)
	inSide := lastInput + cacheRead + cacheCreate
	var b strings.Builder
	b.WriteString("**上下文占用（Codex）**\n\n")
	b.WriteString("- 模型：" + model + "\n")
	if contextWindow > 0 {
		pct := 0.0
		if inSide > 0 {
			pct = float64(inSide) * 100 / float64(contextWindow)
		}
		b.WriteString("- 上下文窗口：" + formatTokensShort(contextWindow) + " tokens\n")
		if inSide > 0 {
			b.WriteString(fmt.Sprintf("- 最近一次请求输入：%s tokens（%.1f%%），剩余约 %s\n",
				formatTokensShort(inSide), pct, formatTokensShort(maxInt(contextWindow-inSide, 0))))
		} else {
			b.WriteString("- 最近一次请求输入：尚无\n")
		}
	} else if inSide > 0 {
		b.WriteString("- 最近一次请求输入：" + formatTokensShort(inSide) + " tokens\n")
	} else {
		b.WriteString("- 尚无已结算请求的用量数据，先发一条消息再查看。\n")
	}
	if inSide > 0 {
		b.WriteString("- 明细：新输入 " + formatTokensShort(lastInput) + " · 缓存读取 " + formatTokensShort(cacheRead) + " · 缓存写入 " + formatTokensShort(cacheCreate) + " · 输出 " + formatTokensShort(output) + "\n")
		if last.ReasoningTokens > 0 {
			b.WriteString("- 其中推理输出：" + formatTokensShort(last.ReasoningTokens) + " tokens\n")
		}
		b.WriteString("\n> Codex 不提供按系统提示 / 工具 / 技能拆分的上下文归因，以上为总占用。")
	}
	return strings.TrimRight(b.String(), "\n")
}

// emitLocalInfo 把 `/context` / `/usage` 的摘要作为一条本地 assistant 消息发出去，
// 并补一条 result 让界面结束「进行中」状态。这类消息不进模型请求；写进转录后
// 刷新仍能看到同一段摘要。
//
// `/usage` 会在读循环里同步等待官方费用/额度 RPC，但总等待上限固定 5 秒；
// 超时或接口失败只降级为无官方数据，不抛错误帧。
func (s *shim) emitLocalInfo(cmd, uuid string) {
	if uuid == "" {
		uuid = newUUID()
	}
	s.mu.Lock()
	last := s.lastUsage
	total := s.threadTotal
	cw := s.contextWindow
	if s.contextWindowOverride > 0 {
		cw = s.contextWindowOverride
	}
	model := s.model
	threadID := s.threadID
	s.mu.Unlock()
	var official officialUsageInfo
	if cmd == "/usage" {
		official = s.fetchOfficialUsage(threadID)
	}
	text := buildLocalInfoWithOfficial(cmd, model, last, total, cw, official)
	s.emitAssistantBlocks("local-"+strings.TrimPrefix(cmd, "/")+"-"+uuid[:minInt(len(uuid), 8)], []any{
		map[string]any{"type": "text", "text": text},
	})
	s.emitResult("success", false, "", 0)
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
			// Codex 的 UserInput 没有原生文档类型。内联 document 块（附件没有落盘路径时
			// claude 侧才会发这种形态）把字节写到 uploads 后给一条路径引用，让模型用
			// Read/bash 按需读取，而不是只看到一个无信息的占位符。
			src, _ := b["source"].(map[string]any)
			if src != nil {
				if data, _ := src["data"].(string); data != "" {
					mediaType := fmt.Sprint(src["media_type"])
					if file := s.saveInlineImage(data, mediaType); file != "" {
						name, _ := b["name"].(string)
						if name == "" {
							name = filepath.Base(file)
						}
						note := fmt.Sprintf("[附件 %q (%s) 已保存到 %s；如需内容请用工具读取该路径。]", name, mediaType, file)
						input = append(input, map[string]any{"type": "text", "text": note, "text_elements": []any{}})
						parts = append(parts, "[附件]")
						continue
					}
				}
			}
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
	case "application/pdf":
		ext = ".pdf"
	case "text/plain":
		ext = ".txt"
	case "application/json":
		ext = ".json"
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

func (s *shim) currentThreadID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.threadID
}

func isThreadScopedNotification(method string) bool {
	switch method {
	case "turn/started", "item/started", "item/agentMessage/delta",
		"item/reasoning/summaryTextDelta", "item/completed",
		"item/commandExecution/outputDelta", "item/mcpToolCall/progress",
		"item/fileChange/patchUpdated", "thread/name/updated",
		"thread/goal/updated", "thread/goal/cleared",
		"thread/tokenUsage/updated", "turn/completed", "error":
		return true
	}
	return false
}

func isThreadScopedServerRequest(method string) bool {
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval",
		"item/tool/requestUserInput", "item/permissions/requestApproval",
		"execCommandApproval", "applyPatchApproval", "mcpServer/elicitation/request":
		return true
	}
	return false
}

// acceptSharedNotification 决定共享连接上的通知是否属于本 shim 的 Thread。
func (s *shim) acceptSharedNotification(method, tid string) bool {
	if !s.sharedMode {
		return true
	}
	if tid == "" {
		return !isThreadScopedNotification(method)
	}
	return tid == s.currentThreadID()
}

// acceptSharedServerRequest 决定共享连接上的服务端请求是否由本 shim 处理。
// 非本 Thread 的已知请求必须静默忽略（不回包），由所属 shim 回复。
func (s *shim) acceptSharedServerRequest(method, tid string) bool {
	if !s.sharedMode {
		return true
	}
	cur := s.currentThreadID()
	if isThreadScopedServerRequest(method) {
		return tid != "" && tid == cur
	}
	return tid == "" || tid == cur
}

func (s *shim) onNotification(method string, params json.RawMessage) {
	var p struct {
		ThreadID string `json:"threadId"`
		Thread   struct {
			ID string `json:"id"`
		} `json:"thread"`
		TurnID string          `json:"turnId"`
		ItemID string          `json:"itemId"`
		Delta  string          `json:"delta"`
		Item   json.RawMessage `json:"item"`
		Turn   struct {
			ID         string `json:"id"`
			Status     string `json:"status"`
			DurationMs int    `json:"durationMs"`
			Error      *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"turn"`
		TokenUsage struct {
			Total              tokenUsage `json:"total"`
			Last               tokenUsage `json:"last"`
			ModelContextWindow int        `json:"modelContextWindow"`
		} `json:"tokenUsage"`
		Message    string     `json:"message"`
		ThreadName string     `json:"threadName"`
		Changes    []itemDiff `json:"changes"`
		Goal       *codexGoal `json:"goal"`
		Error      struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	if s.sharedMode {
		tid := p.ThreadID
		if tid == "" {
			tid = p.Thread.ID
		}
		if !s.acceptSharedNotification(method, tid) {
			return
		}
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
	case "item/commandExecution/outputDelta":
		// 命令输出增量：转成自定义 system/tool_output 帧，前端实时追加到 Bash 卡片的
		// 实时输出区；不进转录，最终完整输出仍由 item/completed 的 tool_result 给出。
		if p.ItemID != "" && p.Delta != "" {
			s.emit(map[string]any{
				"type": "system", "subtype": "tool_output",
				"tool_use_id": p.ItemID, "content": p.Delta,
			})
		}
	case "item/mcpToolCall/progress":
		// MCP 工具进度消息：挂到对应工具卡片的进度提示上（完成时由 tool_result 收尾）。
		if p.ItemID != "" && p.Message != "" {
			s.emit(map[string]any{
				"type": "system", "subtype": "tool_progress_note",
				"tool_use_id": p.ItemID, "content": p.Message,
			})
		}
	case "item/fileChange/patchUpdated":
		// 补丁在流式生成：可能多次到达（changes 是当前完整列表）。首次直接建卡片，
		// 后续发自定义 system/tool_patch 更新对应工具卡片的入参（前端实时重画 diff）。
		s.handleFilePatch(p.ItemID, p.Changes)
	case "thread/name/updated":
		// Codex 给线程改名（例如服务端自动命名）→ claude 的 session_title_changed，
		// 网关据此更新 conversations.json 的标题；空名字不覆盖现有标题。
		if strings.TrimSpace(p.ThreadName) != "" {
			s.emit(map[string]any{
				"type": "system", "subtype": "session_title_changed",
				"session_id": s.opt.sessionID, "title": strings.TrimSpace(p.ThreadName),
			})
		}
	case "thread/goal/updated":
		// Codex 的 /goal 状态变化：折成 claude 的 attachment/goal_status 帧（同时落转录），
		// 前端 GoalRow 与刷新回放都能看见（active 不落行，见 emitGoalStatus）。
		s.emitGoalStatus(p.Goal)
	case "thread/goal/cleared":
		s.mu.Lock()
		s.lastGoalKey = ""
		s.mu.Unlock()
	case "thread/tokenUsage/updated":
		s.mu.Lock()
		s.lastUsage = p.TokenUsage.Last
		s.threadTotal = p.TokenUsage.Total
		if p.TokenUsage.ModelContextWindow > 0 {
			s.contextWindow = p.TokenUsage.ModelContextWindow
		}
		total := p.TokenUsage.Total.TotalTokens
		if total == 0 {
			total = p.TokenUsage.Last.TotalTokens
		}
		emitUsage := total > 0 && total != s.lastUsageTot
		if emitUsage {
			s.lastUsageTot = total
		}
		s.mu.Unlock()
		if emitUsage {
			// 每次 Codex 结算一次模型请求，就按 claude 的 usage 口径补一条
			// stream_event（供 host 用量投影）和一条只带 usage 的 assistant 转录行
			// （供刷新/重开后 history fold 重建累计）。
			s.emitCodexUsage(p.TokenUsage.Last)
		}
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

// codexGoal 是 app-server 的 ThreadGoal 里我们展示需要的字段。
type codexGoal struct {
	Objective       string `json:"objective"`
	Status          string `json:"status"`
	TokensUsed      int64  `json:"tokensUsed"`
	TimeUsedSeconds int64  `json:"timeUsedSeconds"`
}

// goalStatusAttachment 把 Codex 的 ThreadGoal 折成前端认识的 goal_status attachment。
// 纯函数便于单测；status 字段是 Codex 新增的语义（active/paused/blocked/usageLimited/
// budgetLimited/complete），前端 GoalRow 会优先按它显示文案。
func goalStatusAttachment(g *codexGoal) map[string]any {
	if g == nil || strings.TrimSpace(g.Objective) == "" {
		return nil
	}
	status := strings.TrimSpace(g.Status)
	att := map[string]any{
		"type":      "goal_status",
		"condition": strings.TrimSpace(g.Objective),
		"met":       status == "complete",
		"sentinel":  false,
		"failed":    status == "blocked" || status == "budgetLimited",
		"status":    status,
	}
	if g.TokensUsed > 0 {
		att["tokens"] = g.TokensUsed
	}
	return att
}

// emitGoalStatus 把 /goal 状态变化写成 attachment 帧并追加到转录。
// active 是刚设目标时的进行态，用户那条 /goal 气泡已经说明了一切，不单独落行；
// 其余状态按 (status, objective) 去重，避免通知重发时在界面上堆重复横条。
func (s *shim) emitGoalStatus(g *codexGoal) {
	if g == nil {
		return
	}
	status := strings.TrimSpace(g.Status)
	if status == "" || status == "active" {
		return
	}
	key := status + "\x00" + g.Objective
	s.mu.Lock()
	if s.lastGoalKey == key {
		s.mu.Unlock()
		return
	}
	s.lastGoalKey = key
	s.mu.Unlock()
	att := goalStatusAttachment(g)
	if att == nil {
		return
	}
	s.emit(map[string]any{"type": "attachment", "attachment": att})
	s.appendTranscript(map[string]any{
		"type":               "attachment",
		"uuid":               newUUID(),
		"sessionId":          s.opt.sessionID,
		"cwd":                s.opt.cwd,
		"timestamp":          time.Now().UTC().Format(time.RFC3339Nano),
		"attachment":         att,
		"parent_tool_use_id": nil,
	})
}

func (s *shim) onItemStarted(raw json.RawMessage) {
	var item struct {
		Type    string     `json:"type"`
		ID      string     `json:"id"`
		Command string     `json:"command"`
		Query   string     `json:"query"`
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
	case "webSearch":
		s.emitToolUseStart(item.ID, []any{map[string]any{
			"type":  "tool_use",
			"id":    item.ID,
			"name":  "WebSearch",
			"input": map[string]any{"query": item.Query},
		}})
	case "fileChange":
		s.handleFilePatch(item.ID, item.Changes)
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

// handleFilePatch 处理 fileChange 条目的初始/增量补丁：首次到达时按工具卡片发
// assistant 消息（同时落转录），之后发 system/tool_patch 让前端只更新对应工具项。
func (s *shim) handleFilePatch(itemID string, changes []itemDiff) {
	if itemID == "" {
		return
	}
	blocks := fileChangeBlocks(itemID, changes)
	if len(blocks) == 0 {
		return
	}
	s.mu.Lock()
	emitted := s.emitted[itemID]
	if !emitted {
		s.emitted[itemID] = true
	}
	s.mu.Unlock()
	if !emitted {
		s.emitAssistantBlocks(itemID, blocks)
		return
	}
	s.emit(map[string]any{
		"type": "system", "subtype": "tool_patch",
		"tool_use_id": itemID, "blocks": blocks,
	})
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
	case "webSearch":
		query, _ := item["query"].(string)
		s.emitToolUseStart(id, []any{map[string]any{
			"type":  "tool_use",
			"id":    id,
			"name":  "WebSearch",
			"input": map[string]any{"query": query},
		}})
		out := "(无结果)"
		if b, err := json.Marshal(item); err == nil {
			out = string(b)
		}
		s.emitToolResult(id, out, false, nil)
	case "plan":
		// Codex 的 plan 条目（计划模式里写的方案）→ 一条助手 Markdown 消息；
		// 它不是最终答案，不写进 finalText，避免 result 重复同一段正文。
		if text, _ := item["text"].(string); strings.TrimSpace(text) != "" {
			s.emitAssistantBlocks(id, []any{map[string]any{"type": "text", "text": text}})
		}
	case "dynamicToolCall":
		tool, _ := item["tool"].(string)
		if tool == "" {
			tool = "dynamicToolCall"
		}
		args, _ := json.Marshal(item["arguments"])
		input := map[string]any{}
		if len(args) > 0 && string(args) != "null" {
			_ = json.Unmarshal(args, &input)
		}
		s.emitToolUseStart(id, []any{map[string]any{
			"type":  "tool_use",
			"id":    id,
			"name":  tool,
			"input": input,
		}})
		out := "(无输出)"
		if b, err := json.Marshal(item); err == nil {
			out = string(b)
		}
		s.emitToolResult(id, out, item["success"] == false, nil)
	case "collabAgentToolCall":
		// Codex 子代理协作调用：没有对应 Claude 的 Agent 卡片，先用通用工具卡展示
		// 工具名、prompt 与状态，至少不会在过程中完全不可见。
		tool, _ := item["tool"].(string)
		if tool == "" {
			tool = "collabAgentToolCall"
		}
		input := map[string]any{}
		if prompt, ok := item["prompt"].(string); ok && prompt != "" {
			input["prompt"] = prompt
		}
		for _, k := range []string{"model", "receiverThreadIds"} {
			if v, ok := item[k]; ok && v != nil {
				input[k] = v
			}
		}
		s.emitToolUseStart(id, []any{map[string]any{
			"type":  "tool_use",
			"id":    id,
			"name":  "collab:" + tool,
			"input": input,
		}})
		out := "(无输出)"
		if b, err := json.Marshal(item); err == nil {
			out = string(b)
		}
		status, _ := item["status"].(string)
		s.emitToolResult(id, out, status == "failed" || status == "interrupted", nil)
	case "imageGeneration":
		prompt, _ := item["revisedPrompt"].(string)
		input := map[string]any{"prompt": prompt}
		if saved, ok := item["savedPath"].(string); ok && saved != "" {
			input["output_path"] = saved
		}
		s.emitToolUseStart(id, []any{map[string]any{
			"type":  "tool_use",
			"id":    id,
			"name":  "ImageGeneration",
			"input": input,
		}})
		out := "(无输出)"
		if b, err := json.Marshal(item); err == nil {
			out = string(b)
		}
		s.emitToolResult(id, out, item["failure"] != nil, nil)
	case "fileChange":
		status, _ := item["status"].(string)
		var changes []itemDiff
		if rawChanges, ok := item["changes"]; ok {
			if b, err := json.Marshal(rawChanges); err == nil {
				_ = json.Unmarshal(b, &changes)
			}
		}
		// 完成时用最终 changes 再同步一次：确保流式 patchUpdated 没覆盖到的索引
		// （或完全没有 patchUpdated 的旧服务端）也有完整工具卡片。
		s.handleFilePatch(id, changes)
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

type codexUserInputQuestion struct {
	ID       string `json:"id"`
	Header   string `json:"header"`
	Question string `json:"question"`
	Options  []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
	} `json:"options"`
}

// fetchMCPStatus 调 Codex 的 mcpServerStatus/list 并把每条状态折成 claude 侧的
// MCPStatusEntry（name/status/error/serverInfo/tools）。翻页游标一并处理。
func (s *shim) fetchMCPStatus(ctx context.Context, params map[string]any) ([]map[string]any, error) {
	out := []map[string]any{}
	cursor := ""
	for page := 0; page < 20; page++ {
		if cursor != "" {
			params["cursor"] = cursor
		} else {
			delete(params, "cursor")
		}
		raw, err := s.requestRPC(ctx, "mcpServerStatus/list", params)
		if err != nil {
			return nil, err
		}
		entries, next, err := mapCodexMCPStatuses(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, entries...)
		if next == "" {
			break
		}
		cursor = next
	}
	return out, nil
}

// mapCodexMCPStatuses 把 mcpServerStatus/list 的响应折成 claude 的 MCPStatusEntry 列表。
// 状态枚举两边不同：Codex 的 runtimeStatus + authStatus 需要映射成
// connected / needs-auth / failed / pending 四档（前端与网关只认这四档）。
func mapCodexMCPStatuses(raw json.RawMessage) ([]map[string]any, string, error) {
	var resp struct {
		Data []struct {
			Name          string `json:"name"`
			RuntimeStatus string `json:"runtimeStatus"`
			AuthStatus    string `json:"authStatus"`
			ToolsError    string `json:"toolsError"`
			ServerInfo    *struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
			Tools map[string]json.RawMessage `json:"tools"`
		} `json:"data"`
		NextCursor string `json:"nextCursor"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, "", fmt.Errorf("解析 mcpServerStatus/list 响应失败: %w", err)
	}
	out := make([]map[string]any, 0, len(resp.Data))
	for _, e := range resp.Data {
		entry := map[string]any{"name": e.Name, "status": codexMCPStatus(e.RuntimeStatus, e.AuthStatus)}
		if e.ToolsError != "" {
			entry["error"] = e.ToolsError
		}
		if e.ServerInfo != nil && e.ServerInfo.Name != "" {
			info := map[string]string{"name": e.ServerInfo.Name}
			if e.ServerInfo.Version != "" {
				info["version"] = e.ServerInfo.Version
			}
			entry["serverInfo"] = info
		}
		if len(e.Tools) > 0 {
			names := make([]string, 0, len(e.Tools))
			for name := range e.Tools {
				names = append(names, name)
			}
			sort.Strings(names)
			tools := make([]map[string]any, 0, len(names))
			for _, name := range names {
				tools = append(tools, map[string]any{"name": name})
			}
			entry["tools"] = tools
		}
		out = append(out, entry)
	}
	return out, resp.NextCursor, nil
}

func codexMCPStatus(runtimeStatus, authStatus string) string {
	switch runtimeStatus {
	case "connected":
		return "connected"
	case "authenticationRequired":
		return "needs-auth"
	case "failed", "cancelled", "disabled":
		return "failed"
	case "notStarted", "starting":
		return "pending"
	}
	switch authStatus {
	case "notLoggedIn":
		return "needs-auth"
	case "oAuth", "bearerToken":
		return "connected"
	}
	return "pending"
}

// claudeQuestionsFromCodex 把 Codex request_user_input 的题目转成 claude
// AskUserQuestion 的 input.questions，并返回「问题原文 → Codex question id」映射
// （claude 的 answers 以问题原文为键，Codex 要的是 id）。重复问题文本只取第一条。
func claudeQuestionsFromCodex(questions []codexUserInputQuestion) ([]map[string]any, map[string]string) {
	out := make([]map[string]any, 0, len(questions))
	askIDs := map[string]string{}
	for _, q := range questions {
		opts := make([]map[string]any, 0, len(q.Options))
		for _, o := range q.Options {
			opts = append(opts, map[string]any{"label": o.Label, "description": o.Description})
		}
		out = append(out, map[string]any{
			"question":    q.Question,
			"header":      q.Header,
			"multiSelect": false,
			"options":     opts,
		})
		if _, ok := askIDs[q.Question]; !ok {
			askIDs[q.Question] = q.ID
		}
	}
	return out, askIDs
}

// codexAnswersFromClaude 把 AskUserQuestion 回包的 updatedInput（answers 以问题
// 原文为键）折成 Codex 的 `{answers: {id: {answers: [..]}}}`。
func codexAnswersFromClaude(askIDs map[string]string, updatedInput json.RawMessage) map[string]any {
	answers := map[string]any{}
	if len(updatedInput) == 0 {
		return answers
	}
	var ui struct {
		Answers map[string]json.RawMessage `json:"answers"`
	}
	if json.Unmarshal(updatedInput, &ui) != nil {
		return answers
	}
	for question, id := range askIDs {
		raw, ok := ui.Answers[question]
		if !ok {
			continue
		}
		if vals := answerValues(raw); len(vals) > 0 {
			answers[id] = map[string]any{"answers": vals}
		}
	}
	return answers
}

// allowSessionSuggestions 让审批卡多出「本会话始终允许」按钮；Codex 的
// command/fileChange 审批支持 acceptForSession / approved_for_session。
func allowSessionSuggestions() []any {
	return []any{map[string]any{"type": "allowSession"}}
}

// commandApprovalSuggestions 是命令审批的可选动作：除了本会话始终允许，Codex
// 0.180 真实会下发 proposedExecpolicyAmendment（如 ["printf","execpolicy-probe"]），
// 回包可走 acceptWithExecpolicyAmendment 让以后同类命令免询问。
func commandApprovalSuggestions(execpolicy []string) []any {
	out := allowSessionSuggestions()
	if len(execpolicy) > 0 {
		out = append(out, map[string]any{"type": "execpolicy", "amendment": execpolicy})
	}
	return out
}

// networkPolicyAmendment 对应 Codex 的 NetworkPolicyAmendment。
type networkPolicyAmendment struct {
	Host   string `json:"host"`
	Action string `json:"action"`
}

func validNetworkPolicyAmendment(a networkPolicyAmendment) bool {
	a.Host = strings.TrimSpace(a.Host)
	return a.Host != "" && (a.Action == "allow" || a.Action == "deny")
}

// maxNetworkPolicySuggestions 限制网络策略按钮数量，避免异常/膨胀的
// availableDecisions 把审批卡底栏挤爆。
const maxNetworkPolicySuggestions = 6

// filterNetworkPolicyAmendments 去重（host+action）、丢弃非法项，并限制数量。
func filterNetworkPolicyAmendments(in []networkPolicyAmendment, limit int) []networkPolicyAmendment {
	out := make([]networkPolicyAmendment, 0, len(in))
	seen := map[string]bool{}
	for _, a := range in {
		a.Host = strings.TrimSpace(a.Host)
		if !validNetworkPolicyAmendment(a) {
			continue
		}
		key := a.Host + "\x00" + a.Action
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, a)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func networkPolicySuggestions(amendments []networkPolicyAmendment) []any {
	filtered := filterNetworkPolicyAmendments(amendments, maxNetworkPolicySuggestions)
	out := make([]any, 0, len(filtered))
	for _, a := range filtered {
		out = append(out, map[string]any{
			"type": "networkPolicy",
			"amendment": map[string]any{
				"host":   a.Host,
				"action": a.Action,
			},
		})
	}
	return out
}

// parseNetworkPolicyReply 从 updatedPermissions 里解析网络策略建议回包。
func parseNetworkPolicyReply(raw json.RawMessage) (networkPolicyAmendment, bool) {
	if len(raw) == 0 {
		return networkPolicyAmendment{}, false
	}
	var v struct {
		Type      string                  `json:"type"`
		Amendment *networkPolicyAmendment `json:"amendment"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Type != "networkPolicy" || v.Amendment == nil {
		return networkPolicyAmendment{}, false
	}
	a := *v.Amendment
	a.Host = strings.TrimSpace(a.Host)
	if !validNetworkPolicyAmendment(a) {
		return networkPolicyAmendment{}, false
	}
	return a, true
}

func networkAmendmentAllowed(allowed []networkPolicyAmendment, a networkPolicyAmendment) bool {
	for _, x := range allowed {
		if strings.TrimSpace(x.Host) == a.Host && x.Action == a.Action {
			return true
		}
	}
	return false
}

// networkApprovalContext 对应 item/commandExecution/requestApproval 的网络上下文。
type networkApprovalContext struct {
	Host     string `json:"host"`
	Protocol string `json:"protocol"`
}

// commandApprovalParams 是 item/commandExecution/requestApproval 里与审批决策
// 相关的字段（其余展示字段由 onServerRequest 另外解析）。
type commandApprovalParams struct {
	ProposedExecpolicyAmendment     []string                 `json:"proposedExecpolicyAmendment"`
	ProposedNetworkPolicyAmendments []networkPolicyAmendment `json:"proposedNetworkPolicyAmendments"`
	NetworkApprovalContext          *networkApprovalContext  `json:"networkApprovalContext"`
	AvailableDecisions              []json.RawMessage        `json:"availableDecisions"`
}

// commandApprovalPlan 是从审批参数推导出的「可选项 / 允许的动作集合」。
type commandApprovalPlan struct {
	suggestions       []any
	execpolicy        []string
	networkAmendments []networkPolicyAmendment
	canAllow          bool
	canDeny           bool
	denyDecision      string
}

// availableDecisionFlags 汇总 availableDecisions 里的枚举/对象形态。
type availableDecisionFlags struct {
	accept                 bool
	acceptForSession       bool
	acceptWithExecpolicy   []string
	applyNetworkAmendments []networkPolicyAmendment
	decline                bool
	cancel                 bool
}

func parseAvailableDecisions(raw []json.RawMessage) availableDecisionFlags {
	var f availableDecisionFlags
	for _, item := range raw {
		var s string
		if json.Unmarshal(item, &s) == nil {
			switch s {
			case "accept":
				f.accept = true
			case "acceptForSession":
				f.acceptForSession = true
			case "decline":
				f.decline = true
			case "cancel":
				f.cancel = true
			}
			continue
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(item, &obj) != nil {
			continue
		}
		if v, ok := obj["acceptWithExecpolicyAmendment"]; ok && len(f.acceptWithExecpolicy) == 0 {
			var payload struct {
				ExecpolicyAmendment []string `json:"execpolicy_amendment"`
			}
			if json.Unmarshal(v, &payload) == nil && len(payload.ExecpolicyAmendment) > 0 {
				f.acceptWithExecpolicy = payload.ExecpolicyAmendment
			}
		}
		if v, ok := obj["applyNetworkPolicyAmendment"]; ok {
			var payload struct {
				NetworkPolicyAmendment networkPolicyAmendment `json:"network_policy_amendment"`
			}
			if json.Unmarshal(v, &payload) == nil && validNetworkPolicyAmendment(payload.NetworkPolicyAmendment) {
				f.applyNetworkAmendments = append(f.applyNetworkAmendments, payload.NetworkPolicyAmendment)
			}
		}
	}
	return f
}

// planCommandApproval 按 Codex 的审批参数决定建议项与允许的动作。
//
// availableDecisions 非空时是权威集合：只按它列出的 decision 生成建议与放行/拒绝权限；
// 缺失（或为 null / 空数组）时维持原有行为（can_allow/can_deny 均为 true，
// 建议来自 proposedExecpolicyAmendment / proposedNetworkPolicyAmendments）。
func planCommandApproval(p commandApprovalParams) commandApprovalPlan {
	if len(p.AvailableDecisions) > 0 {
		f := parseAvailableDecisions(p.AvailableDecisions)
		plan := commandApprovalPlan{
			canAllow:     f.accept,
			canDeny:      f.decline || f.cancel,
			denyDecision: "decline",
		}
		if !f.decline && f.cancel {
			plan.denyDecision = "cancel"
		}
		if f.acceptForSession {
			plan.suggestions = append(plan.suggestions, map[string]any{"type": "allowSession"})
		}
		if len(f.acceptWithExecpolicy) > 0 {
			plan.execpolicy = append([]string(nil), f.acceptWithExecpolicy...)
			plan.suggestions = append(plan.suggestions, map[string]any{
				"type":      "execpolicy",
				"amendment": plan.execpolicy,
			})
		}
		plan.networkAmendments = filterNetworkPolicyAmendments(f.applyNetworkAmendments, 0)
		plan.suggestions = append(plan.suggestions, networkPolicySuggestions(f.applyNetworkAmendments)...)
		if plan.suggestions == nil {
			plan.suggestions = []any{}
		}
		return plan
	}

	plan := commandApprovalPlan{
		canAllow:          true,
		canDeny:           true,
		denyDecision:      "decline",
		execpolicy:        append([]string(nil), p.ProposedExecpolicyAmendment...),
		networkAmendments: filterNetworkPolicyAmendments(p.ProposedNetworkPolicyAmendments, 0),
	}
	plan.suggestions = allowSessionSuggestions()
	if len(plan.execpolicy) > 0 {
		plan.suggestions = append(plan.suggestions, map[string]any{
			"type":      "execpolicy",
			"amendment": plan.execpolicy,
		})
	}
	plan.suggestions = append(plan.suggestions, networkPolicySuggestions(p.ProposedNetworkPolicyAmendments)...)
	return plan
}

func boolPtr(v bool) *bool { return &v }

// isExecpolicyReply 判断回包里的 updatedPermissions 是否是「始终允许此类命令」。
func isExecpolicyReply(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var v struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(raw, &v) == nil && v.Type == "execpolicy"
}

// commandApprovalDecision 构造 command/fileChange 的 decision；execpolicyReply
// 只在有 amendment 时生效，否则退回普通 accept。
func commandApprovalDecision(allow, forSession, execpolicyReply bool, execpolicy []string) any {
	if !allow {
		return "decline"
	}
	if forSession {
		return "acceptForSession"
	}
	if execpolicyReply && len(execpolicy) > 0 {
		return map[string]any{
			"acceptWithExecpolicyAmendment": map[string]any{
				"execpolicy_amendment": execpolicy,
			},
		}
	}
	return "accept"
}

// isAllowSessionReply 判断回包里的 updatedPermissions 是否是「本会话始终允许」。
func isAllowSessionReply(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var v struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(raw, &v) == nil && v.Type == "allowSession"
}

func cloneRaw(raw json.RawMessage) json.RawMessage {
	return append(json.RawMessage(nil), raw...)
}

func ptrString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// emitApproval 把一条 Codex 审批/提问转成 claude 的 can_use_tool 控制请求，
// 并记下待回包项。originalInput 用于发现「编辑后运行」——Codex 审批回包不能
// 替换输入，内容被改过就拒绝而不是照旧执行。
func (s *shim) emitApproval(requestID string, perm pendingPerm, toolName, displayName, description string, input any, toolUseID string) {
	if b, err := json.Marshal(input); err == nil {
		perm.originalInput = b
	}
	s.permMu.Lock()
	s.permPending[requestID] = perm
	s.permMu.Unlock()
	suggestions := perm.suggestions
	if suggestions == nil {
		suggestions = []any{}
	}
	canAllow := true
	if perm.canAllow != nil {
		canAllow = *perm.canAllow
	}
	canDeny := true
	if perm.canDeny != nil {
		canDeny = *perm.canDeny
	}
	s.emit(map[string]any{
		"type":       "control_request",
		"request_id": requestID,
		"request": map[string]any{
			"subtype":                "can_use_tool",
			"tool_name":              toolName,
			"display_name":           displayName,
			"description":            description,
			"input":                  input,
			"tool_use_id":            toolUseID,
			"permission_suggestions": suggestions,
			"can_allow":              canAllow,
			"can_deny":               canDeny,
		},
	})
}

func (s *shim) onServerRequest(id json.RawMessage, method string, params json.RawMessage) {
	if s.sharedMode {
		var route struct {
			ThreadID string `json:"threadId"`
		}
		_ = json.Unmarshal(params, &route)
		if !s.acceptSharedServerRequest(method, route.ThreadID) {
			return
		}
	}
	requestID := "codex-perm-" + newUUID()
	switch method {
	case "item/commandExecution/requestApproval":
		var p struct {
			ItemID  string  `json:"itemId"`
			Command *string `json:"command"`
			Cwd     string  `json:"cwd"`
			Reason  *string `json:"reason"`
			commandApprovalParams
		}
		_ = json.Unmarshal(params, &p)
		reason := ptrString(p.Reason)
		cmd := ""
		if p.Command != nil {
			cmd = *p.Command
		}
		plan := planCommandApproval(p.commandApprovalParams)
		input := map[string]any{"command": cmd, "cwd": p.Cwd, "description": reason}
		if p.NetworkApprovalContext != nil {
			input["network_host"] = p.NetworkApprovalContext.Host
			input["network_protocol"] = p.NetworkApprovalContext.Protocol
		}
		s.emitApproval(requestID, pendingPerm{
			codexID:           cloneRaw(id),
			suggestions:       plan.suggestions,
			execpolicy:        plan.execpolicy,
			networkAmendments: plan.networkAmendments,
			denyDecision:      plan.denyDecision,
			canAllow:          boolPtr(plan.canAllow),
			canDeny:           boolPtr(plan.canDeny),
		}, "Bash", "Bash", reason, input, p.ItemID)
	case "item/fileChange/requestApproval":
		var p struct {
			ItemID    string  `json:"itemId"`
			Reason    *string `json:"reason"`
			GrantRoot *string `json:"grantRoot"`
		}
		_ = json.Unmarshal(params, &p)
		reason := ptrString(p.Reason)
		input := map[string]any{"item_id": p.ItemID, "reason": reason}
		if p.GrantRoot != nil && *p.GrantRoot != "" {
			input["grant_root"] = *p.GrantRoot
		}
		s.emitApproval(requestID, pendingPerm{codexID: cloneRaw(id), suggestions: allowSessionSuggestions()}, "Edit", "文件修改", reason, input, p.ItemID)
	case "item/tool/requestUserInput":
		// Codex 的 request_user_input → claude 的 AskUserQuestion。
		// 答案键两边不同：claude 用问题原文、Codex 用 question id，回包时按 askIDs 折回。
		var p struct {
			ItemID    string                   `json:"itemId"`
			Questions []codexUserInputQuestion `json:"questions"`
		}
		_ = json.Unmarshal(params, &p)
		questions, askIDs := claudeQuestionsFromCodex(p.Questions)
		s.emitApproval(requestID, pendingPerm{codexID: cloneRaw(id), kind: "ask", askIDs: askIDs},
			"AskUserQuestion", "提问", "", map[string]any{"questions": questions}, p.ItemID)
	case "item/permissions/requestApproval":
		var p struct {
			ItemID      string          `json:"itemId"`
			Cwd         string          `json:"cwd"`
			Reason      *string         `json:"reason"`
			Permissions json.RawMessage `json:"permissions"`
		}
		_ = json.Unmarshal(params, &p)
		reason := ptrString(p.Reason)
		var perms any = map[string]any{}
		if len(p.Permissions) > 0 && string(p.Permissions) != "null" {
			_ = json.Unmarshal(p.Permissions, &perms)
		}
		s.emitApproval(requestID, pendingPerm{codexID: cloneRaw(id), kind: "permissions", permissions: cloneRaw(p.Permissions), suggestions: allowSessionSuggestions()},
			"PermissionRequest", "权限申请", reason,
			map[string]any{"cwd": p.Cwd, "reason": reason, "permissions": perms}, p.ItemID)
	case "execCommandApproval":
		// 旧版 app-server 审批协议（ReviewDecision），新版通常走 item/* 两条；
		// 仍保留映射，避免老版本 Codex 的审批请求无人应答。
		var p struct {
			CallID  string   `json:"callId"`
			Command []string `json:"command"`
			Cwd     string   `json:"cwd"`
			Reason  *string  `json:"reason"`
		}
		_ = json.Unmarshal(params, &p)
		reason := ptrString(p.Reason)
		cmd := strings.Join(p.Command, " ")
		s.emitApproval(requestID, pendingPerm{codexID: cloneRaw(id), kind: "legacy_exec", suggestions: allowSessionSuggestions()}, "Bash", "Bash", reason,
			map[string]any{"command": cmd, "cwd": p.Cwd, "description": reason}, p.CallID)
	case "applyPatchApproval":
		var p struct {
			CallID      string          `json:"callId"`
			FileChanges json.RawMessage `json:"fileChanges"`
			Reason      *string         `json:"reason"`
		}
		_ = json.Unmarshal(params, &p)
		reason := ptrString(p.Reason)
		var changes any = map[string]any{}
		if len(p.FileChanges) > 0 && string(p.FileChanges) != "null" {
			_ = json.Unmarshal(p.FileChanges, &changes)
		}
		s.emitApproval(requestID, pendingPerm{codexID: cloneRaw(id), kind: "legacy_patch", suggestions: allowSessionSuggestions()}, "Edit", "文件修改", reason,
			map[string]any{"item_id": p.CallID, "reason": reason, "file_changes": changes}, p.CallID)
	case "mcpServer/elicitation/request":
		s.onMCPElicitation(id, params)
	default:
		_ = s.respondClientError(id, -32601, "unsupported request method: "+method)
	}
}

// onMCPElicitation 处理 Codex 的 MCP elicitation：
//   - `_meta.codex_approval_kind == "mcp_tool_call"` → MCP 工具审批卡片（can_use_tool）；
//   - `mode == "form"` 且 requestedSchema 是合法对象表单 → AskUserQuestion 表单卡片；
//   - `mode == "openai/form"` / `"openaiForm"` → 先尝试结构化表单，schema 超出能力时
//     回落到原始 JSON 表单卡片（`McpForm`，任意 schema 都可填写对象）；
//   - `mode == "url"` → 授权审批卡片（可点链接；允许/拒绝对应 accept/decline）；
//   - `openai/userVerification` / 其它 → 没有对应界面，明确拒绝并提示用户。
func (s *shim) onMCPElicitation(id json.RawMessage, params json.RawMessage) {
	var p struct {
		ServerName      string          `json:"serverName"`
		Message         string          `json:"message"`
		Mode            string          `json:"mode"`
		Meta            json.RawMessage `json:"_meta"`
		RequestedSchema json.RawMessage `json:"requestedSchema"`
		URL             string          `json:"url"`
	}
	if json.Unmarshal(params, &p) != nil {
		_ = s.respondClientError(id, -32602, "bad elicitation params")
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
	if meta.Kind == "mcp_tool_call" {
		requestID := "codex-perm-" + newUUID()
		input := meta.ToolParams
		if len(input) == 0 || string(input) == "null" {
			input = json.RawMessage(`{}`)
		}
		toolName := meta.ToolName
		s.emitApproval(requestID, pendingPerm{codexID: cloneRaw(id), kind: "mcp"},
			"mcp__"+p.ServerName+"__"+toolName, toolName, p.Message, input, "")
		return
	}
	if p.Mode == "form" {
		questions, formMeta, err := mcpFormToQuestions(p.RequestedSchema)
		if err != nil {
			s.declineElicitation(id, fmt.Sprintf("MCP 服务 %s 的表单请求无法展示，已自动拒绝：%s", p.ServerName, err.Error()))
			return
		}
		requestID := "codex-perm-" + newUUID()
		s.emitApproval(requestID, pendingPerm{codexID: cloneRaw(id), kind: "mcp_form", formMeta: formMeta},
			"AskUserQuestion", "提问", p.Message, map[string]any{"questions": questions}, "mcp-form-"+p.ServerName)
		return
	}
	if p.Mode == "openai/form" || p.Mode == "openaiForm" {
		// 优先复用标准表单解析；schema 超出当前能力（嵌套对象、复杂 JSON Schema）
		// 时回落到原始 JSON 表单，而不是直接拒绝。
		if questions, formMeta, err := mcpFormToQuestions(p.RequestedSchema); err == nil {
			requestID := "codex-perm-" + newUUID()
			s.emitApproval(requestID, pendingPerm{codexID: cloneRaw(id), kind: "mcp_form", formMeta: formMeta},
				"AskUserQuestion", "提问", p.Message, map[string]any{"questions": questions}, "mcp-form-"+p.ServerName)
			return
		}
		var schema any
		if len(bytes.TrimSpace(p.RequestedSchema)) > 0 && string(bytes.TrimSpace(p.RequestedSchema)) != "null" {
			_ = json.Unmarshal(p.RequestedSchema, &schema)
		}
		requestID := "codex-perm-" + newUUID()
		input := map[string]any{
			"server":  p.ServerName,
			"message": p.Message,
			"schema":  schema,
		}
		s.emitApproval(requestID, pendingPerm{codexID: cloneRaw(id), kind: "mcp_raw_form"},
			"McpForm", "MCP 表单", p.Message, input, "mcp-form-"+p.ServerName)
		return
	}
	if p.Mode == "url" {
		// URL 模式：MCP 服务让用户在浏览器完成外部授权/确认，再回来按「允许」告诉
		// 服务已完成。只放行 http(s) 链接，避免 javascript: 之类被渲染成可点链接。
		input, err := mcpURLApprovalInput(p.ServerName, p.URL)
		if err != nil {
			s.declineElicitation(id, fmt.Sprintf("MCP 服务 %s 的授权链接无效，已自动拒绝：%s", p.ServerName, err.Error()))
			return
		}
		requestID := "codex-perm-" + newUUID()
		s.emitApproval(requestID, pendingPerm{codexID: cloneRaw(id), kind: "mcp_url"},
			"McpAuthorization", "MCP 授权", p.Message, input, "")
		return
	}
	notice := fmt.Sprintf("MCP 服务 %s 的 %s 模式交互请求当前不支持，已自动拒绝", p.ServerName, p.Mode)
	switch p.Mode {
	case "openai/userVerification":
		notice = fmt.Sprintf("MCP 服务 %s 的原生用户验证请求当前不支持，已自动拒绝", p.ServerName)
	default:
		if strings.TrimSpace(p.Mode) == "" {
			notice = fmt.Sprintf("MCP 服务 %s 的未识别交互请求已自动拒绝", p.ServerName)
		}
	}
	s.declineElicitation(id, notice)
}

// mcpURLApprovalInput 校验 URL elicitation 的地址并构造审批卡片入参。
func mcpURLApprovalInput(serverName, rawURL string) (map[string]any, error) {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return nil, errors.New("缺少授权链接")
	}
	if len(raw) > 4096 {
		return nil, errors.New("授权链接过长")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, errors.New("不是有效的完整链接")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("只允许 http 或 https 链接")
	}
	return map[string]any{"url": u.String(), "server": serverName}, nil
}

// declineElicitation 以 decline 回包拒绝一条 MCP elicitation，并在界面上说明原因。
// 回包里的 content 按 Codex schema 必须是 null（不能省成 {}）。
func (s *shim) declineElicitation(id json.RawMessage, notice string) {
	if strings.TrimSpace(notice) != "" {
		s.emit(map[string]any{
			"type": "system", "subtype": "error",
			"content": truncateRunes(notice, maxFormNoticeLen),
		})
	}
	_ = s.respondClient(id, map[string]any{"action": "decline", "content": nil})
}

const (
	maxFormFields      = 50
	maxFormOptions     = 100
	maxFormTextLen     = 2000
	maxFormHeaderLen   = 120
	maxFormLabelLen    = 200
	maxFormDefaultLen  = 200
	maxFormNoticeLen   = 1000
	askSkipZHText      = "（用户跳过此题，按你的最佳判断继续）"
	askSkipENText      = "(The user skipped this question; proceed with your best judgment)"
	askNoSelectionText = "(no option selected)"
)

// formOption 是表单枚举的一个可选项。Label 是展示/回传的 key，Value 是还原回
// MCP content 时使用的**原始类型值**（数字枚举要回数字，不能回字符串）。
type formOption struct {
	Label       string
	Description string
	Value       any
}

// formFieldMeta 记录一个表单字段的还原规则。
// 问题文本本身不作为字段名（它可能被追问/去重改写），以 Name 为准。
type formFieldMeta struct {
	Name       string
	Kind       string // string / number / integer / boolean / enum / array
	Required   bool
	Multi      bool
	ItemKind   string // Multi 时 items 的类型：string / number / integer / boolean / enum
	Options    []formOption
	Min        *float64
	Max        *float64
	MinLen     *int
	MaxLen     *int
	defaultTxt string
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return string(r[:1])
	}
	return string(r[:max-1]) + "…"
}

func rawJSONString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

func decodeFormObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

func decodeFormScalar(raw json.RawMessage) (any, bool) {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil, false
	}
	switch v.(type) {
	case string, float64, bool:
		return v, true
	}
	return nil, false
}

func formScalarString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	}
	return ""
}

func rawOptFloat(raw json.RawMessage) *float64 {
	if len(raw) == 0 {
		return nil
	}
	var v float64
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return &v
}

func rawOptInt(raw json.RawMessage) *int {
	f := rawOptFloat(raw)
	if f == nil {
		return nil
	}
	v := int(*f)
	return &v
}

func formDefaultHint(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	switch x := v.(type) {
	case string, bool, float64:
		return truncateRunes(formScalarString(x), maxFormDefaultLen)
	case []any:
		parts := make([]string, 0, len(x))
		for _, e := range x {
			switch e.(type) {
			case string, bool, float64:
				parts = append(parts, formScalarString(e))
			}
		}
		if len(parts) > 0 {
			return truncateRunes(strings.Join(parts, "、"), maxFormDefaultLen)
		}
	}
	return ""
}

func finalizeFormOptions(opts []formOption) ([]formOption, bool, error) {
	if len(opts) == 0 {
		return nil, true, errors.New("枚举没有可选项")
	}
	if len(opts) > maxFormOptions {
		return nil, true, fmt.Errorf("选项过多（%d > %d）", len(opts), maxFormOptions)
	}
	used := map[string]bool{}
	for i := range opts {
		label := truncateRunes(opts[i].Label, maxFormLabelLen)
		if used[label] {
			for n := 2; ; n++ {
				suffix := fmt.Sprintf(" #%d", n)
				limit := maxFormLabelLen - utf8.RuneCountInString(suffix)
				candidate := truncateRunes(opts[i].Label, limit) + suffix
				if !used[candidate] {
					label = candidate
					break
				}
			}
		}
		used[label] = true
		opts[i].Label = label
		opts[i].Description = truncateRunes(opts[i].Description, maxFormLabelLen)
	}
	return opts, true, nil
}

// formOptionsFromSchema 从 schema 片段里认出枚举选项（enum / const / oneOf / anyOf）。
// 返回的 bool 表示「schema 里声明了枚举约束」（即使内容非法，也应拒绝而不是当自由文本）。
func formOptionsFromSchema(m map[string]json.RawMessage) ([]formOption, bool, error) {
	if raw, ok := m["enum"]; ok {
		var arr []json.RawMessage
		if json.Unmarshal(raw, &arr) != nil || len(arr) == 0 {
			return nil, true, errors.New("enum 必须是非空数组")
		}
		var names []string
		if nraw, ok := m["enumNames"]; ok {
			_ = json.Unmarshal(nraw, &names)
		}
		opts := make([]formOption, 0, len(arr))
		for i, item := range arr {
			v, ok := decodeFormScalar(item)
			if !ok {
				return nil, true, errors.New("enum 含非标量值")
			}
			label := formScalarString(v)
			if strings.TrimSpace(label) == "" {
				label = "（空）"
			}
			opt := formOption{Label: label, Value: v}
			if i < len(names) && strings.TrimSpace(names[i]) != "" {
				opt.Description = names[i]
			}
			opts = append(opts, opt)
		}
		return finalizeFormOptions(opts)
	}
	if raw, ok := m["const"]; ok {
		v, ok := decodeFormScalar(raw)
		if !ok {
			return nil, true, errors.New("const 不是标量")
		}
		label := formScalarString(v)
		if strings.TrimSpace(label) == "" {
			label = "（空）"
		}
		return finalizeFormOptions([]formOption{{Label: label, Value: v}})
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		raw, ok := m[key]
		if !ok {
			continue
		}
		var arr []json.RawMessage
		if json.Unmarshal(raw, &arr) != nil || len(arr) == 0 {
			return nil, true, fmt.Errorf("%s 必须是非空数组", key)
		}
		opts := make([]formOption, 0, len(arr))
		for _, item := range arr {
			im, ok := decodeFormObject(item)
			if !ok {
				return nil, true, fmt.Errorf("%s 的选项必须是对象", key)
			}
			constRaw, hasConst := im["const"]
			if !hasConst {
				if eraw, ok := im["enum"]; ok {
					var earr []json.RawMessage
					if json.Unmarshal(eraw, &earr) == nil && len(earr) == 1 {
						constRaw, hasConst = earr[0], true
					}
				}
			}
			if !hasConst {
				return nil, true, fmt.Errorf("%s 的选项缺少 const", key)
			}
			v, ok := decodeFormScalar(constRaw)
			if !ok {
				return nil, true, fmt.Errorf("%s 的 const 不是标量", key)
			}
			label := formScalarString(v)
			if strings.TrimSpace(label) == "" {
				label = "（空）"
			}
			desc := rawJSONString(im["title"])
			if strings.TrimSpace(desc) == "" {
				desc = rawJSONString(im["description"])
			}
			opts = append(opts, formOption{Label: label, Description: desc, Value: v})
		}
		return finalizeFormOptions(opts)
	}
	return nil, false, nil
}

func parseFormProperty(name string, raw json.RawMessage, required bool) (formFieldMeta, error) {
	m, ok := decodeFormObject(raw)
	if !ok {
		return formFieldMeta{}, fmt.Errorf("字段 %s 的 schema 不是对象", name)
	}
	f := formFieldMeta{
		Name:     name,
		Required: required,
		Min:      rawOptFloat(m["minimum"]),
		Max:      rawOptFloat(m["maximum"]),
		MinLen:   rawOptInt(m["minLength"]),
		MaxLen:   rawOptInt(m["maxLength"]),
	}
	if defRaw, ok := m["default"]; ok {
		f.defaultTxt = formDefaultHint(defRaw)
	}
	typ := rawJSONString(m["type"])
	if typ == "array" {
		f.Kind = "array"
		f.Multi = true
		f.ItemKind = "string"
		if itemRaw, ok := m["items"]; ok && len(bytes.TrimSpace(itemRaw)) > 0 && string(bytes.TrimSpace(itemRaw)) != "null" {
			im, ok := decodeFormObject(itemRaw)
			if !ok {
				return formFieldMeta{}, fmt.Errorf("字段 %s 的 items 不是对象", name)
			}
			itemOpts, hasOpts, err := formOptionsFromSchema(im)
			if err != nil {
				return formFieldMeta{}, fmt.Errorf("字段 %s: %v", name, err)
			}
			if hasOpts {
				f.ItemKind = "enum"
				f.Options = itemOpts
				return f, nil
			}
			ityp := rawJSONString(im["type"])
			switch ityp {
			case "", "string":
				f.ItemKind = "string"
			case "number", "integer", "boolean":
				f.ItemKind = ityp
			default:
				return formFieldMeta{}, fmt.Errorf("字段 %s 的数组项类型 %q 不受支持", name, ityp)
			}
		}
		return f, nil
	}
	opts, hasOpts, err := formOptionsFromSchema(m)
	if err != nil {
		return formFieldMeta{}, fmt.Errorf("字段 %s: %v", name, err)
	}
	if hasOpts {
		f.Kind = "enum"
		f.Options = opts
		return f, nil
	}
	switch typ {
	case "boolean":
		f.Kind = "boolean"
	case "number", "integer":
		f.Kind = typ
	case "", "string":
		f.Kind = "string"
	default:
		return formFieldMeta{}, fmt.Errorf("字段 %s 的类型 %q 不受支持", name, typ)
	}
	return f, nil
}

func uniqueFormQuestion(base, prop string, used map[string]bool) string {
	candidate := truncateRunes(base, maxFormTextLen)
	if !used[candidate] {
		used[candidate] = true
		return candidate
	}
	suffix := "（" + prop + "）"
	candidate = truncateRunes(base, maxFormTextLen-utf8.RuneCountInString(suffix)) + suffix
	for n := 2; used[candidate]; n++ {
		suffix = fmt.Sprintf("（%s #%d）", prop, n)
		candidate = truncateRunes(base, maxFormTextLen-utf8.RuneCountInString(suffix)) + suffix
	}
	used[candidate] = true
	return candidate
}

func formQuestionOptions(f formFieldMeta) []map[string]any {
	out := make([]map[string]any, 0)
	if f.Kind == "boolean" {
		return append(out,
			map[string]any{"label": "是", "description": "true"},
			map[string]any{"label": "否", "description": "false"},
		)
	}
	if f.Kind == "enum" || (f.Multi && f.ItemKind == "enum") {
		for _, o := range f.Options {
			out = append(out, map[string]any{"label": o.Label, "description": o.Description})
		}
	}
	return out
}

// mcpFormToQuestions 把 MCP 标准 elicitation 的 requestedSchema 转成 claude
// AskUserQuestion 的 questions，并返回「问题文本 → 字段还原元信息」。
// 每个字段一题；选项只给枚举/布尔，其余是自由输入（空 options）。
// schema 非法或超出上限时返回错误，调用方应 decline。
func mcpFormToQuestions(schemaRaw json.RawMessage) ([]map[string]any, map[string]formFieldMeta, error) {
	if len(bytes.TrimSpace(schemaRaw)) == 0 || string(bytes.TrimSpace(schemaRaw)) == "null" {
		return nil, nil, errors.New("缺少 requestedSchema")
	}
	m, ok := decodeFormObject(schemaRaw)
	if !ok {
		return nil, nil, errors.New("requestedSchema 不是对象")
	}
	if typ := rawJSONString(m["type"]); typ != "" && typ != "object" {
		return nil, nil, fmt.Errorf("requestedSchema 的 type %q 不是 object", typ)
	}
	propsRaw, ok := m["properties"]
	if !ok {
		return nil, nil, errors.New("requestedSchema 缺少 properties")
	}
	props, ok := decodeFormObject(propsRaw)
	if !ok || len(props) == 0 {
		return nil, nil, errors.New("requestedSchema.properties 为空")
	}
	if len(props) > maxFormFields {
		return nil, nil, fmt.Errorf("表单字段过多（%d > %d）", len(props), maxFormFields)
	}
	required := map[string]bool{}
	if reqRaw, ok := m["required"]; ok {
		var names []string
		if json.Unmarshal(reqRaw, &names) == nil {
			for _, n := range names {
				required[n] = true
			}
		}
	}
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	sort.Strings(names)
	questions := make([]map[string]any, 0, len(names))
	meta := make(map[string]formFieldMeta, len(names))
	used := map[string]bool{}
	for _, name := range names {
		propRaw := props[name]
		pm, _ := decodeFormObject(propRaw)
		title := strings.TrimSpace(rawJSONString(pm["title"]))
		desc := strings.TrimSpace(rawJSONString(pm["description"]))
		f, err := parseFormProperty(name, propRaw, required[name])
		if err != nil {
			return nil, nil, err
		}
		base := desc
		if base == "" {
			base = title
		}
		if base == "" {
			base = name
		}
		if base == "" {
			base = name
		}
		if f.defaultTxt != "" {
			hint := "（默认：" + f.defaultTxt + "）"
			base = truncateRunes(base, maxFormTextLen-utf8.RuneCountInString(hint)) + hint
		}
		question := uniqueFormQuestion(base, name, used)
		header := title
		if header == "" {
			header = name
		}
		header = truncateRunes(header, maxFormHeaderLen)
		questions = append(questions, map[string]any{
			"question":    question,
			"header":      header,
			"multiSelect": f.Multi,
			"options":     formQuestionOptions(f),
		})
		meta[question] = f
	}
	return questions, meta, nil
}

func isFormSkipText(s string) bool {
	switch strings.TrimSpace(s) {
	case askSkipZHText, askSkipENText, askNoSelectionText, "(notes only)":
		return true
	}
	return false
}

func decodeFormAnswer(raw json.RawMessage) ([]string, bool, error) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []string{s}, false, nil
	}
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) == nil {
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			var str string
			if json.Unmarshal(item, &str) == nil {
				out = append(out, str)
				continue
			}
			var num float64
			if json.Unmarshal(item, &num) == nil && !math.IsNaN(num) && !math.IsInf(num, 0) {
				out = append(out, strconv.FormatFloat(num, 'f', -1, 64))
				continue
			}
			return nil, true, errors.New("答案数组含非字符串项")
		}
		return out, true, nil
	}
	return nil, false, errors.New("答案既不是字符串也不是数组")
}

func convertFormScalar(kind, answer string, f formFieldMeta) (any, error) {
	switch kind {
	case "boolean":
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "是", "true", "yes", "y", "1":
			return true, nil
		case "否", "false", "no", "n", "0":
			return false, nil
		}
		return nil, fmt.Errorf("不是有效的布尔值：%q", answer)
	case "enum":
		for _, o := range f.Options {
			if o.Label == answer {
				return o.Value, nil
			}
		}
		for _, o := range f.Options {
			if formScalarString(o.Value) == answer {
				return o.Value, nil
			}
		}
		return nil, fmt.Errorf("不是有效选项：%q", answer)
	case "number", "integer":
		s := strings.TrimSpace(answer)
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("不是有效数字：%q", answer)
		}
		if f.Min != nil && v < *f.Min {
			return nil, fmt.Errorf("数值 %v 小于最小值 %v", v, *f.Min)
		}
		if f.Max != nil && v > *f.Max {
			return nil, fmt.Errorf("数值 %v 大于最大值 %v", v, *f.Max)
		}
		if kind == "integer" {
			if math.Trunc(v) != v {
				return nil, fmt.Errorf("不是有效整数：%q", answer)
			}
			if v > math.MaxInt64 || v < math.MinInt64 {
				return nil, fmt.Errorf("整数超出范围：%q", answer)
			}
			return int64(v), nil
		}
		return v, nil
	case "string":
		n := utf8.RuneCountInString(answer)
		if f.MinLen != nil && n < *f.MinLen {
			return nil, fmt.Errorf("长度 %d 小于最小长度 %d", n, *f.MinLen)
		}
		if f.MaxLen != nil && n > *f.MaxLen {
			return nil, fmt.Errorf("长度 %d 大于最大长度 %d", n, *f.MaxLen)
		}
		return answer, nil
	}
	return nil, fmt.Errorf("不支持的类型 %q", kind)
}

// convertFormAnswer 把一题的 claude 答案还原成字段值。第二个返回值 false 表示
// 该字段可选且用户跳过（content 里省略这个键）。
func convertFormAnswer(f formFieldMeta, raw json.RawMessage) (any, bool, error) {
	vals, isArray, err := decodeFormAnswer(raw)
	if err != nil {
		return nil, false, err
	}
	if f.Multi {
		if !isArray {
			if len(vals) == 0 || isFormSkipText(vals[0]) || strings.TrimSpace(vals[0]) == "" {
				if f.Required {
					return nil, false, errors.New("必填的多选字段被跳过")
				}
				return nil, false, nil
			}
			vals = []string{vals[0]}
		}
		out := make([]any, 0, len(vals))
		for _, v := range vals {
			s := strings.TrimSpace(v)
			if s == "" || isFormSkipText(s) {
				continue
			}
			itemKind := f.ItemKind
			if itemKind == "" {
				itemKind = "string"
			}
			// 多选枚举每个元素都要按 label 还原成原始类型值。
			itemField := f
			if itemKind != "enum" {
				itemField.Min, itemField.Max, itemField.MinLen, itemField.MaxLen = nil, nil, nil, nil
			}
			converted, err := convertFormScalar(itemKind, s, itemField)
			if err != nil {
				return nil, false, err
			}
			out = append(out, converted)
		}
		if len(out) == 0 {
			if f.Required {
				return nil, false, errors.New("必填的多选字段为空")
			}
			return nil, false, nil
		}
		return out, true, nil
	}
	answer := ""
	if len(vals) > 0 {
		answer = vals[0]
	}
	trimmed := strings.TrimSpace(answer)
	if isFormSkipText(trimmed) || trimmed == "" {
		if !f.Required {
			return nil, false, nil
		}
		// 必填的字符串字段仍按原答案文本发送（占位文本/空串）；
		// 其它类型没法把占位文本转成合法值，只能拒绝。
		if f.Kind == "string" {
			if isFormSkipText(trimmed) {
				return answer, true, nil
			}
			return "", true, nil
		}
		return nil, false, errors.New("必填字段被跳过或为空")
	}
	if f.Kind == "string" {
		// 传原文（不 trim）以保持用户输入；minLength/maxLength 校验在 convertFormScalar 里。
		converted, err := convertFormScalar("string", answer, f)
		if err != nil {
			return nil, false, err
		}
		return converted, true, nil
	}
	converted, err := convertFormScalar(f.Kind, trimmed, f)
	if err != nil {
		return nil, false, err
	}
	return converted, true, nil
}

// mcpFormContentFromAnswers 把 AskUserQuestion 回包的 updatedInput 还原成
// MCP elicitation 的 content（{<属性名>: <类型化值>}）。
// 可选字段被跳过时省略该键；必填缺失/无法转换返回错误（调用方回 decline）。
func mcpFormContentFromAnswers(meta map[string]formFieldMeta, updatedInput json.RawMessage) (map[string]any, error) {
	content := map[string]any{}
	if len(meta) == 0 {
		return content, nil
	}
	if len(bytes.TrimSpace(updatedInput)) == 0 {
		return nil, errors.New("缺少 updatedInput")
	}
	var ui struct {
		Answers map[string]json.RawMessage `json:"answers"`
	}
	if err := json.Unmarshal(updatedInput, &ui); err != nil {
		return nil, fmt.Errorf("解析 updatedInput 失败: %v", err)
	}
	questions := make([]string, 0, len(meta))
	for q := range meta {
		questions = append(questions, q)
	}
	sort.Strings(questions)
	for _, q := range questions {
		f := meta[q]
		raw, ok := ui.Answers[q]
		if !ok {
			if f.Required {
				return nil, fmt.Errorf("缺少必填字段 %s 的回答", f.Name)
			}
			continue
		}
		val, include, err := convertFormAnswer(f, raw)
		if err != nil {
			return nil, fmt.Errorf("字段 %s: %v", f.Name, err)
		}
		if include {
			content[f.Name] = val
		}
	}
	return content, nil
}

// mcpRawFormContent 把原始 JSON 表单卡片的回包还原成 MCP elicitation 的
// content（必须是一个 JSON 对象）。updatedInput 形状为 `{content: {...}}`。
func mcpRawFormContent(updatedInput json.RawMessage) (map[string]any, error) {
	if len(bytes.TrimSpace(updatedInput)) == 0 {
		return nil, errors.New("缺少 updatedInput")
	}
	var payload struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(updatedInput, &payload); err != nil {
		return nil, fmt.Errorf("解析 updatedInput 失败: %v", err)
	}
	trimmed := bytes.TrimSpace(payload.Content)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, errors.New("缺少 content 对象")
	}
	var content map[string]any
	if err := json.Unmarshal(trimmed, &content); err != nil || content == nil {
		return nil, errors.New("content 必须是 JSON 对象")
	}
	return content, nil
}

// answerValues 把 claude AskUserQuestion 的单个答案（字符串或数组）折成 Codex
// ToolRequestUserInputAnswer.answers 的字符串数组。
func answerValues(raw json.RawMessage) []string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if strings.TrimSpace(s) == "" {
			return []string{}
		}
		return []string{s}
	}
	var arr []any
	if json.Unmarshal(raw, &arr) == nil {
		out := make([]string, 0, len(arr))
		for _, v := range arr {
			switch x := v.(type) {
			case string:
				if x != "" {
					out = append(out, x)
				}
			case float64:
				out = append(out, strconv.FormatFloat(x, 'f', -1, 64))
			}
		}
		return out
	}
	return []string{}
}

// sameJSON 比较两份 JSON 语义是否相同（键序/空白无关）。用于判断用户有没有在
// 「编辑后运行」里真的改过输入。
func sameJSON(a, b json.RawMessage) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	var av, bv any
	if json.Unmarshal(a, &av) != nil || json.Unmarshal(b, &bv) != nil {
		return string(a) == string(b)
	}
	return reflect.DeepEqual(av, bv)
}

// legacyDenialDecision 构造旧版 ReviewDecision 的拒绝回包（带用户理由）。
// 仅 legacy_exec / legacy_patch 使用：v2 的 FileChangeApprovalDecision 等没有
// rejection 字段，不能把这套字段塞进去。
func legacyDenialDecision(message string) any {
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = "User denied"
	}
	return map[string]any{"denied": map[string]any{"rejection": msg}}
}

// resolveCommandApprovalDecision 把前端 can_use_tool 回包折成 Codex 的
// CommandExecutionApprovalDecision / FileChangeApprovalDecision。
func resolveCommandApprovalDecision(perm pendingPerm, allow, forSession bool, updatedPermissions json.RawMessage) any {
	canAllow := true
	if perm.canAllow != nil {
		canAllow = *perm.canAllow
	}
	if !allow || !canAllow {
		if perm.denyDecision != "" {
			return perm.denyDecision
		}
		return "decline"
	}
	if forSession {
		return "acceptForSession"
	}
	if a, ok := parseNetworkPolicyReply(updatedPermissions); ok && networkAmendmentAllowed(perm.networkAmendments, a) {
		return map[string]any{
			"applyNetworkPolicyAmendment": map[string]any{
				"network_policy_amendment": map[string]any{
					"host":   a.Host,
					"action": a.Action,
				},
			},
		}
	}
	return commandApprovalDecision(true, false, isExecpolicyReply(updatedPermissions), perm.execpolicy)
}

func (s *shim) handleControlResponse(line string) {
	var frame struct {
		Response struct {
			RequestID string `json:"request_id"`
			Response  struct {
				Behavior           string          `json:"behavior"`
				Message            string          `json:"message"`
				UpdatedInput       json.RawMessage `json:"updatedInput"`
				UpdatedPermissions json.RawMessage `json:"updatedPermissions"`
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
	resp := frame.Response.Response
	allow := resp.Behavior == "allow"
	forSession := isAllowSessionReply(resp.UpdatedPermissions)
	// Codex 的审批回包不支持替换输入。「编辑后运行」改了内容就拒绝并明确告知，
	// 绝不能把原命令照旧执行——那会让用户以为跑的是改过的那条。
	if allow && perm.kind != "ask" && perm.kind != "mcp_form" && perm.kind != "mcp_raw_form" && len(resp.UpdatedInput) > 0 && !sameJSON(resp.UpdatedInput, perm.originalInput) {
		allow = false
		s.emit(map[string]any{
			"type": "system", "subtype": "error",
			"content": "Codex 不支持修改审批内容后执行，本次调用已取消",
		})
	}
	switch perm.kind {
	case "mcp":
		action := "decline"
		if allow {
			action = "accept"
		}
		_ = s.respondClient(perm.codexID, map[string]any{"action": action, "content": map[string]any{}})
	case "ask":
		answers := map[string]any{}
		if allow {
			answers = codexAnswersFromClaude(perm.askIDs, resp.UpdatedInput)
		}
		_ = s.respondClient(perm.codexID, map[string]any{"answers": answers})
	case "mcp_url":
		action := "decline"
		if allow {
			action = "accept"
		}
		_ = s.respondClient(perm.codexID, map[string]any{"action": action, "content": nil})
	case "mcp_form":
		if !allow {
			_ = s.respondClient(perm.codexID, map[string]any{"action": "decline", "content": nil})
			break
		}
		content, err := mcpFormContentFromAnswers(perm.formMeta, resp.UpdatedInput)
		if err != nil {
			s.emit(map[string]any{
				"type": "system", "subtype": "error",
				"content": "MCP 表单答案无法转换，已自动拒绝：" + err.Error(),
			})
			_ = s.respondClient(perm.codexID, map[string]any{"action": "decline", "content": nil})
			break
		}
		_ = s.respondClient(perm.codexID, map[string]any{"action": "accept", "content": content})
	case "mcp_raw_form":
		if !allow {
			_ = s.respondClient(perm.codexID, map[string]any{"action": "decline", "content": nil})
			break
		}
		content, err := mcpRawFormContent(resp.UpdatedInput)
		if err != nil {
			s.emit(map[string]any{
				"type": "system", "subtype": "error",
				"content": "MCP 表单内容无效，已自动拒绝：" + err.Error(),
			})
			_ = s.respondClient(perm.codexID, map[string]any{"action": "decline", "content": nil})
			break
		}
		_ = s.respondClient(perm.codexID, map[string]any{"action": "accept", "content": content})
	case "permissions":
		perms := any(map[string]any{})
		if allow && len(perm.permissions) > 0 && string(perm.permissions) != "null" {
			perms = json.RawMessage(cloneRaw(perm.permissions))
		}
		scope := "turn"
		if allow && forSession {
			scope = "session"
		}
		_ = s.respondClient(perm.codexID, map[string]any{"permissions": perms, "scope": scope})
	case "legacy_exec", "legacy_patch":
		decision := legacyDenialDecision(resp.Message)
		if allow {
			decision = "approved"
			if forSession {
				decision = "approved_for_session"
			}
		}
		_ = s.respondClient(perm.codexID, map[string]any{"decision": decision})
	default:
		decision := resolveCommandApprovalDecision(perm, allow, forSession, resp.UpdatedPermissions)
		_ = s.respondClient(perm.codexID, map[string]any{"decision": decision})
	}
}

// cancelPendingApprovals 在本轮结束时把仍未决定的审批全部回成取消/中止。
func (s *shim) cancelPendingApprovals() {
	s.permMu.Lock()
	pending := s.permPending
	s.permPending = map[string]pendingPerm{}
	s.permMu.Unlock()
	for _, perm := range pending {
		switch perm.kind {
		case "mcp":
			_ = s.respondClient(perm.codexID, map[string]any{"action": "cancel"})
		case "ask":
			_ = s.respondClient(perm.codexID, map[string]any{"answers": map[string]any{}})
		case "mcp_form", "mcp_raw_form":
			_ = s.respondClient(perm.codexID, map[string]any{"action": "cancel", "content": nil})
		case "mcp_url":
			_ = s.respondClient(perm.codexID, map[string]any{"action": "cancel", "content": nil})
		case "permissions":
			_ = s.respondClient(perm.codexID, map[string]any{"permissions": map[string]any{}, "scope": "turn"})
		case "legacy_exec", "legacy_patch":
			_ = s.respondClient(perm.codexID, map[string]any{"decision": "abort"})
		default:
			_ = s.respondClient(perm.codexID, map[string]any{"decision": "cancel"})
		}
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
	cw := s.contextWindow
	if s.contextWindowOverride > 0 {
		cw = s.contextWindowOverride
	}
	model := s.model
	s.mu.Unlock()
	input, cacheRead, cacheCreate, output := claudeUsageFields(u)
	result := map[string]any{
		"type":            "result",
		"subtype":         subtype,
		"is_error":        isError,
		"duration_ms":     durationMs,
		"duration_api_ms": durationMs,
		"session_id":      s.opt.sessionID,
		"total_cost_usd":  0,
		"usage": map[string]any{
			"input_tokens":                input,
			"output_tokens":               output,
			"cache_read_input_tokens":     cacheRead,
			"cache_creation_input_tokens": cacheCreate,
		},
	}
	if cw > 0 {
		if model == "" {
			model = "codex"
		}
		// host 的用量投影只从 result.modelUsage.*.contextWindow 取窗口大小。
		result["modelUsage"] = map[string]any{
			model: map[string]any{"contextWindow": cw},
		}
	}
	if text != "" {
		result["result"] = text
	}
	if isError {
		result["errors"] = []string{text}
	}
	s.emit(result)
}

// claudeUsageFields 把 Codex 的 OpenAI 语义 usage 折成 claude/Anthropic 语义：
// Codex 的 inputTokens 包含命中缓存的部分，而 claude 的 input_tokens 与
// cache_read_input_tokens 是相加关系——直接把两者原样抄过去会重复计算缓存。
func claudeUsageFields(u tokenUsage) (input, cacheRead, cacheCreate, output int) {
	cacheRead = u.CachedInputTokens
	cacheCreate = u.CacheWriteTokens
	input = u.InputTokens - cacheRead - cacheCreate
	if input < 0 {
		input = 0
	}
	return input, cacheRead, cacheCreate, u.OutputTokens
}

// emitCodexUsage 把一次已结算的 Codex 请求用量补成 claude 的流式 usage 帧与
// 一条只带 usage 的 assistant 转录行。转录行 content 为空，前端回放会忽略它，
// 但 history/usage.go 的 fold 只认 assistant.message.usage，所以历史统计靠它重建。
func (s *shim) emitCodexUsage(u tokenUsage) {
	input, cacheRead, cacheCreate, output := claudeUsageFields(u)
	if input+cacheRead+cacheCreate+output == 0 {
		return
	}
	s.mu.Lock()
	s.usageSeq++
	seq := s.usageSeq
	model := s.model
	s.mu.Unlock()
	msgID := fmt.Sprintf("msg_codex_usage_%d", seq)
	if model == "" {
		model = "codex"
	}
	usage := map[string]any{
		"input_tokens":                input,
		"output_tokens":               output,
		"cache_read_input_tokens":     cacheRead,
		"cache_creation_input_tokens": cacheCreate,
	}
	s.emit(map[string]any{
		"type":       "stream_event",
		"session_id": s.opt.sessionID,
		"event": map[string]any{
			"type": "message_start",
			"message": map[string]any{
				"id": msgID, "type": "message", "role": "assistant", "model": model, "usage": usage,
			},
		},
	})
	s.emit(map[string]any{
		"type":       "stream_event",
		"session_id": s.opt.sessionID,
		"event": map[string]any{
			"type":  "message_delta",
			"usage": map[string]any{"output_tokens": output},
		},
	})
	s.emit(map[string]any{
		"type":       "stream_event",
		"session_id": s.opt.sessionID,
		"event":      map[string]any{"type": "message_stop"},
	})
	s.appendTranscript(map[string]any{
		"type":      "assistant",
		"uuid":      newUUID(),
		"sessionId": s.opt.sessionID,
		"cwd":       s.opt.cwd,
		"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
		"message": map[string]any{
			"id":      msgID,
			"type":    "message",
			"role":    "assistant",
			"model":   model,
			"content": []any{},
			"usage":   usage,
		},
		"parent_tool_use_id": nil,
	})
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
	// 给本轮的转录行标上 Codex turn id：网关「从某条回复分叉」时按转录前缀里
	// 最后一个 turn id 调 thread/fork(lastTurnId)，只保留到那条回复所在的轮次。
	s.mu.Lock()
	turnID := s.activeTurn
	s.mu.Unlock()
	if turnID != "" {
		if _, exists := row["codex_turn_id"]; !exists {
			row["codex_turn_id"] = turnID
		}
	}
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
	s.providerKey = key
	s.providerBearer = bearer != ""
	s.providerBaseURL = base
	s.providerWireAPI = wireAPI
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
		if n, err := strconv.Atoi(cw); err == nil && n > 0 {
			s.contextWindowOverride = n
		}
	}
	return args, true
}

// projectMCPServers 读取当前工作区 `<cwd>/.codex/config.toml` 里的 mcp_servers。
//
// 用户级配置由 Codex 自己从 $CODEX_HOME/config.toml 读取（共享 app-server 与
// 每会话 app-server 都是），shim 不再重复读 .claude.json；项目级配置在会话
// 未信任时 Codex 可能不读，所以由 shim 作为 thread 级覆盖注入（项目条目按服务名
// 覆盖用户级同名条目）。解析复用 internal/mcp 的 TOML 读取器（含软链拒绝）。
func (s *shim) projectMCPServers() map[string]mcp.Server {
	if s.opt.cwd == "" {
		return nil
	}
	servers, err := mcp.ReadProjectServers(s.opt.cwd)
	if err != nil {
		return nil
	}
	return servers
}

// parseAllowedMCPRule 把 ccweb 的 `mcp__<server>__<tool>` / `mcp__<server>__*`
// 拆成服务名与工具名；非法名字直接忽略。
func parseAllowedMCPRule(rule string) (server, tool string, ok bool) {
	if !strings.HasPrefix(rule, "mcp__") {
		return "", "", false
	}
	rest := strings.TrimPrefix(rule, "mcp__")
	idx := strings.Index(rest, "__")
	if idx <= 0 || idx+2 >= len(rest) {
		return "", "", false
	}
	server, tool = rest[:idx], rest[idx+2:]
	if !validMCPName(server) {
		return "", "", false
	}
	if tool != "*" && !validMCPName(tool) {
		return "", "", false
	}
	return server, tool, true
}

// threadConfig 构造共享模式下的 thread 级配置覆盖（provider/密钥、上下文窗口、
// MCP 服务器）。stdio 模式继续走进程启动的 `-c` 参数；共享 daemon 的进程环境是
// 全局的，只能把会话级差异放到 thread/start|resume|fork 的 `config` 里。
func (s *shim) threadConfig() map[string]any {
	cfg := map[string]any{}
	if s.uiProvider && s.providerBaseURL != "" {
		provider := map[string]any{
			"name":     "UI Provider",
			"base_url": s.providerBaseURL,
			"wire_api": s.providerWireAPI,
		}
		if s.providerKey != "" {
			headers := map[string]string{"Authorization": "Bearer " + s.providerKey}
			if !s.providerBearer {
				headers["x-api-key"] = s.providerKey
			}
			provider["http_headers"] = headers
		}
		cfg["model_provider"] = "ui"
		cfg["model_providers"] = map[string]any{"ui": provider}
		if s.model != "" {
			cfg["model"] = s.model
		}
		if s.contextWindowOverride > 0 {
			cfg["model_context_window"] = s.contextWindowOverride
		}
	}
	if servers := s.mcpServersConfig(); len(servers) > 0 {
		cfg["mcp_servers"] = servers
	}
	if len(cfg) == 0 {
		return nil
	}
	return cfg
}

func (s *shim) mcpServersConfig() map[string]any {
	project := s.projectMCPServers()
	out := map[string]any{}
	names := make([]string, 0, len(project))
	for name := range project {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !validMCPName(name) {
			continue
		}
		out[name] = project[name].CodexFields()
	}
	// 预放行工具只传审批模式覆盖，不重发用户级服务本体（用户配置由 Codex 自己读）。
	for _, rule := range s.opt.allowedTools {
		server, tool, ok := parseAllowedMCPRule(rule)
		if !ok {
			continue
		}
		entry, _ := out[server].(map[string]any)
		if entry == nil {
			entry = map[string]any{}
			out[server] = entry
		}
		if tool == "*" {
			entry["default_tools_approval_mode"] = "approve"
			continue
		}
		tools, _ := entry["tools"].(map[string]any)
		if tools == nil {
			tools = map[string]any{}
			entry["tools"] = tools
		}
		toolEntry, _ := tools[tool].(map[string]any)
		if toolEntry == nil {
			toolEntry = map[string]any{}
			tools[tool] = toolEntry
		}
		toolEntry["approval_mode"] = "approve"
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// applyMCPConfig 把项目级 `<cwd>/.codex/config.toml` 的 mcp_servers 翻成 Codex 的
// `-c mcp_servers.<name>.*` 配置覆盖；用户级配置由 Codex 自己读 $CODEX_HOME/config.toml。
// allowedTools 只追加审批模式覆盖（不重发用户级服务本体）。
func (s *shim) applyMCPConfig() []string {
	project := s.projectMCPServers()
	var args []string
	names := make([]string, 0, len(project))
	for name := range project {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !validMCPName(name) {
			continue
		}
		fields := project[name].CodexFields()
		keys := make([]string, 0, len(fields))
		for k := range fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		prefix := "mcp_servers." + name
		for _, key := range keys {
			args = appendMCPFieldArgs(args, prefix, key, fields[key], false)
		}
	}
	// 预放行工具：把 ccweb 的 `mcp__<server>__<tool>` / `mcp__<server>__*` 规则
	// 翻成 Codex 的 MCP 工具审批模式 `approve`（否则每次内置搜索/浏览器/提醒都弹卡）。
	for _, rule := range s.opt.allowedTools {
		server, tool, ok := parseAllowedMCPRule(rule)
		if !ok {
			continue
		}
		if tool == "*" {
			args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.default_tools_approval_mode=%q", server, "approve"))
			continue
		}
		args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.tools.%s.approval_mode=%q", server, tool, "approve"))
	}
	return args
}

// appendMCPFieldArgs 把字段编码成 `-c <prefix>.<key>=<toml>`；tools 下的嵌套表
// 拍平成点分路径，避免同一工具既被内联表定义又被点分覆盖。
func appendMCPFieldArgs(args []string, prefix, key string, v any, flatten bool) []string {
	full := prefix + "." + key
	if m, ok := v.(map[string]any); ok && (flatten || key == "tools") {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !validMCPName(k) {
				continue
			}
			args = appendMCPFieldArgs(args, full, k, m[k], true)
		}
		return args
	}
	return append(args, "-c", full+"="+mcp.FormatTOMLValue(v))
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
