// Package codex 驱动常驻的 `codex app-server` 子进程。
//
// app-server 走 stdio 上的换行分隔 JSON-RPC：每行一条 JSON 消息，响应与通知都没有
// `jsonrpc` 字段；客户端用 `initialize` 开握手，随后可以复用同一个连接处理所有
// Thread。本包只负责进程生命周期与请求/响应分发，Thread/Turn 的领域语义在上层。
package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"codexui/backend/internal/wsframe"
)

// ErrNotInstalled 表示找不到可执行的 codex 二进制。
var ErrNotInstalled = errors.New("codex 二进制不存在")

// Client 是一个 `codex app-server` 连接。
type Client struct {
	bin        string
	home       string
	unixSocket string // 非空表示共享 app-server 的 Unix WebSocket 连接，不启子进程

	ws *wsUnixConn

	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *ringBuffer

	wmu    sync.Mutex // 串行化 stdin 写入
	nextID atomic.Int64

	pmu     sync.Mutex
	pending map[string]chan response

	closeOnce sync.Once
	closed    chan struct{}
	readDone  chan struct{}

	// onNotification 处理服务端主动推送。
	onNotification func(method string, params json.RawMessage)
	// onRequest 处理服务端发起的请求（审批等）；未设置时统一回 unsupported。
	onRequest func(id json.RawMessage, method string, params json.RawMessage)
	// appServerArgs 追加在 `app-server` 之后的启动参数（主要是 `-c key=value`）。
	appServerArgs []string
}

type response struct {
	Result json.RawMessage
	Error  *rpcError
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// RPCErrorData 返回 JSON-RPC 错误里的结构化 data（没有时返回 nil）。
// 上层用它识别 Codex 的 AuthRequired / UnsupportedAuthMode 等错误类型，
// 不把原始错误内容直接展示给用户。
func RPCErrorData(err error) json.RawMessage {
	var rpcErr *rpcError
	if !errors.As(err, &rpcErr) || len(rpcErr.Data) == 0 {
		return nil
	}
	return rpcErr.Data
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return fmt.Sprintf("codex app-server: %s (code %d)", e.Message, e.Code)
	}
	return fmt.Sprintf("codex app-server: error code %d", e.Code)
}

type wireMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// NewClient 准备一个尚未启动的 stdio 连接。home 是 CODEX_HOME。
func NewClient(bin, home string) *Client {
	return &Client{
		bin:      bin,
		home:     home,
		pending:  make(map[string]chan response),
		closed:   make(chan struct{}),
		readDone: make(chan struct{}),
	}
}

// NewUnixClient 准备一个连接共享 `codex app-server --listen unix://...` 的连接。
// 连接上仍走与 stdio 相同的 JSON-RPC，只是传输层换成 Unix socket 上的 WebSocket。
func NewUnixClient(socketPath string) *Client {
	return &Client{
		unixSocket: socketPath,
		pending:    make(map[string]chan response),
		closed:     make(chan struct{}),
		readDone:   make(chan struct{}),
	}
}

// SetNotificationHandler 注册服务端通知回调。必须在 Start 之前调用。
func (c *Client) SetNotificationHandler(fn func(method string, params json.RawMessage)) {
	c.onNotification = fn
}

// SetAppServerArgs 设置追加在 `app-server` 之后的启动参数（如 `-c key=value`）。
// 必须在 Start 之前调用。
func (c *Client) SetAppServerArgs(args ...string) {
	c.appServerArgs = append([]string(nil), args...)
}

// SetRequestHandler 注册服务端请求回调。回调在独立 goroutine 里执行；调用方
// 必须用 Respond / RespondError 回包，否则对端会一直等。
func (c *Client) SetRequestHandler(fn func(id json.RawMessage, method string, params json.RawMessage)) {
	c.onRequest = fn
}

// Respond 回复一条服务端请求。
func (c *Client) Respond(id json.RawMessage, result any) error {
	return c.writeLine(map[string]any{"id": id, "result": result})
}

// RespondError 以错误回复一条服务端请求。
func (c *Client) RespondError(id json.RawMessage, code int, message string) error {
	return c.writeLine(map[string]any{
		"id":    id,
		"error": map[string]any{"code": code, "message": message},
	})
}

// Start 启动进程或连接共享 daemon，并完成 initialize / initialized 握手。
func (c *Client) Start(ctx context.Context) (InitializeResponse, error) {
	var out InitializeResponse
	if c.unixSocket != "" {
		return c.startUnix(ctx)
	}
	if c.bin == "" {
		return out, ErrNotInstalled
	}
	if st, err := os.Stat(c.bin); err != nil || st.IsDir() {
		return out, fmt.Errorf("%w: %s", ErrNotInstalled, c.bin)
	}
	if c.home != "" {
		if err := os.MkdirAll(c.home, 0o700); err != nil {
			return out, fmt.Errorf("创建 CODEX_HOME 失败: %w", err)
		}
	}
	cmdArgs := append([]string{"app-server"}, c.appServerArgs...)
	cmd := exec.Command(c.bin, cmdArgs...)
	cmd.Env = append(os.Environ(), "CODEX_HOME="+c.home)
	// 独立进程组：关闭时把 app-server 派生的子进程一并收掉。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return out, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return out, err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return out, err
	}
	if err := cmd.Start(); err != nil {
		return out, fmt.Errorf("启动 codex app-server 失败: %w", err)
	}
	c.cmd = cmd
	c.stdin = stdin
	c.stderr = newRingBuffer(8 << 10)
	go c.drainStderr(stderrPipe)
	go c.readLoop(stdout)

	params := map[string]any{
		"clientInfo": map[string]any{
			"name":    "codex-ui",
			"title":   "Codex UI",
			"version": ClientVersion,
		},
		"capabilities": map[string]any{
			"experimentalApi":                true,
			"requestAttestation":             false,
			"mcpServerOpenaiFormElicitation": true,
			"extensions": map[string]any{
				"openai/form": map[string]any{},
			},
		},
	}
	initCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw, err := c.Request(initCtx, "initialize", params)
	if err != nil {
		c.Close()
		return out, fmt.Errorf("codex app-server initialize 失败: %w%s", err, c.stderrTail())
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		c.Close()
		return out, fmt.Errorf("解析 initialize 响应失败: %w", err)
	}
	if err := c.Notify("initialized", nil); err != nil {
		c.Close()
		return out, err
	}
	return out, nil
}

// startUnix 连接共享 app-server 的 Unix WebSocket 并完成握手。
func (c *Client) startUnix(ctx context.Context) (InitializeResponse, error) {
	var out InitializeResponse
	ws, err := dialUnixWebSocket(ctx, c.unixSocket)
	if err != nil {
		return out, err
	}
	c.ws = ws
	go c.readLoopWS()

	params := map[string]any{
		"clientInfo": map[string]any{
			"name":    "codex-ui",
			"title":   "Codex UI",
			"version": ClientVersion,
		},
		"capabilities": map[string]any{
			"experimentalApi":                true,
			"requestAttestation":             false,
			"mcpServerOpenaiFormElicitation": true,
			"extensions": map[string]any{
				"openai/form": map[string]any{},
			},
		},
	}
	initCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw, err := c.Request(initCtx, "initialize", params)
	if err != nil {
		c.Close()
		return out, fmt.Errorf("共享 codex app-server initialize 失败: %w", err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		c.Close()
		return out, fmt.Errorf("解析 initialize 响应失败: %w", err)
	}
	if err := c.Notify("initialized", nil); err != nil {
		c.Close()
		return out, err
	}
	return out, nil
}

// ClientVersion 是 initialize 里报的客户端版本（main 会按构建版本覆盖）。
var ClientVersion = "0.1.1"

// InitializeResponse 是 initialize 的回包。
type InitializeResponse struct {
	UserAgent      string `json:"userAgent"`
	CodexHome      string `json:"codexHome"`
	PlatformFamily string `json:"platformFamily"`
	PlatformOS     string `json:"platformOs"`
}

// Request 发一条 JSON-RPC 请求并等待响应。
func (c *Client) Request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	key := fmt.Sprintf("%d", id)
	ch := make(chan response, 1)
	c.pmu.Lock()
	select {
	case <-c.closed:
		c.pmu.Unlock()
		return nil, c.closedErr()
	default:
	}
	c.pending[key] = ch
	c.pmu.Unlock()

	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if err := c.writeLine(msg); err != nil {
		c.pmu.Lock()
		delete(c.pending, key)
		c.pmu.Unlock()
		return nil, err
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return nil, c.closedErr()
		}
		if r.Error != nil {
			return nil, r.Error
		}
		return r.Result, nil
	case <-ctx.Done():
		c.pmu.Lock()
		delete(c.pending, key)
		c.pmu.Unlock()
		return nil, ctx.Err()
	case <-c.closed:
		return nil, c.closedErr()
	}
}

// Notify 发一条 JSON-RPC 通知（无响应）。
func (c *Client) Notify(method string, params any) error {
	msg := map[string]any{"method": method}
	if params != nil {
		msg["params"] = params
	}
	return c.writeLine(msg)
}

func (c *Client) writeLine(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	select {
	case <-c.closed:
		return c.closedErr()
	default:
	}
	if c.ws != nil {
		if err := c.ws.WriteText(b); err != nil {
			return err
		}
		return nil
	}
	b = append(b, '\n')
	if _, err := c.stdin.Write(b); err != nil {
		return fmt.Errorf("写入 codex app-server 失败: %w", err)
	}
	return nil
}

func (c *Client) readLoop(r io.Reader) {
	defer close(c.readDone)
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			c.handleLine(line)
		}
		if err != nil {
			c.shutdown(fmt.Errorf("codex app-server 连接结束: %w", err))
			return
		}
	}
}

func (c *Client) readLoopWS() {
	defer close(c.readDone)
	for {
		op, payload, err := c.ws.ReadMessage(wsframe.DefaultMaxMessageBytes)
		if err != nil {
			c.shutdown(fmt.Errorf("共享 codex app-server 连接结束: %w", err))
			return
		}
		switch op {
		case wsframe.OpText, wsframe.OpBinary:
			if len(payload) == 0 {
				continue
			}
			// 兼容一帧里带换行分隔的多条消息（正常实现是一帧一条）。
			for _, line := range splitLines(payload) {
				if len(line) > 0 {
					c.handleLine(line)
				}
			}
		case wsframe.OpPing:
			_ = c.ws.writeControl(wsframe.OpPong, payload)
		case wsframe.OpPong:
		case wsframe.OpClose:
			c.shutdown(errors.New("共享 codex app-server 已关闭连接"))
			return
		}
	}
}

func splitLines(b []byte) [][]byte {
	out := make([][]byte, 0, 1)
	start := 0
	for i, ch := range b {
		if ch == '\n' {
			if i > start {
				out = append(out, b[start:i])
			}
			start = i + 1
		}
	}
	if start < len(b) {
		out = append(out, b[start:])
	}
	if len(out) == 0 {
		out = append(out, b)
	}
	return out
}

func (c *Client) handleLine(line []byte) {
	var msg wireMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		return
	}
	if msg.Method != "" {
		if len(msg.ID) > 0 && string(msg.ID) != "null" {
			// 服务端发起的请求（审批等）：有订阅者就交给它异步回包，没有就明确
			// 回 unsupported，不让对端干等。不能在这里同步跑回调——会卡住读循环。
			if c.onRequest != nil {
				id := append(json.RawMessage(nil), msg.ID...)
				params := append(json.RawMessage(nil), msg.Params...)
				go c.onRequest(id, msg.Method, params)
				return
			}
			_ = c.RespondError(msg.ID, -32601, "unsupported request method")
			return
		}
		if c.onNotification != nil {
			c.onNotification(msg.Method, msg.Params)
		}
		return
	}
	if len(msg.ID) == 0 {
		return
	}
	key := string(trimQuotes(msg.ID))
	c.pmu.Lock()
	ch, ok := c.pending[key]
	if ok {
		delete(c.pending, key)
	}
	c.pmu.Unlock()
	if !ok {
		return
	}
	ch <- response{Result: msg.Result, Error: msg.Error}
}

func (c *Client) writeRaw(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.ws != nil {
		_ = c.ws.WriteText(b)
		return
	}
	b = append(b, '\n')
	_, _ = c.stdin.Write(b)
}

func (c *Client) drainStderr(r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 && c.stderr != nil {
			c.stderr.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

func (c *Client) stderrTail() string {
	if c.stderr == nil {
		return ""
	}
	s := c.stderr.String()
	if s == "" {
		return ""
	}
	return "；stderr: " + s
}

func (c *Client) closedErr() error {
	return fmt.Errorf("codex app-server 已关闭%s", c.stderrTail())
}

func (c *Client) shutdown(cause error) {
	c.closeOnce.Do(func() {
		_ = cause
		close(c.closed)
		c.pmu.Lock()
		for k, ch := range c.pending {
			close(ch)
			delete(c.pending, k)
		}
		c.pmu.Unlock()
		if c.ws != nil {
			_ = c.ws.Close()
			return
		}
		if c.cmd != nil && c.cmd.Process != nil {
			_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGTERM)
			_ = c.cmd.Process.Kill()
			_ = c.cmd.Wait()
		}
	})
}

// Close 结束子进程/连接并等待读循环退出。
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		close(c.closed)
		c.pmu.Lock()
		for k, ch := range c.pending {
			close(ch)
			delete(c.pending, k)
		}
		c.pmu.Unlock()
		if c.ws != nil {
			_ = c.ws.Close()
			return
		}
		if c.stdin != nil {
			_ = c.stdin.Close()
		}
		if c.cmd != nil && c.cmd.Process != nil {
			_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGTERM)
			_ = c.cmd.Process.Kill()
			_ = c.cmd.Wait()
		}
	})
	return nil
}

// Alive 表示连接是否仍然可用。
func (c *Client) Alive() bool {
	select {
	case <-c.closed:
		return false
	default:
		return true
	}
}

// PID 返回该连接拉起的 stdio app-server 子进程 pid；共享连接或未启动时返回 0。
func (c *Client) PID() int {
	if c == nil || c.cmd == nil || c.cmd.Process == nil {
		return 0
	}
	return c.cmd.Process.Pid
}

func trimQuotes(b []byte) []byte {
	if len(b) >= 2 && b[0] == '"' && b[len(b)-1] == '"' {
		return b[1 : len(b)-1]
	}
	return b
}

// ringBuffer 保留 stderr 末尾的有限字节，失败时随错误一起报出。
type ringBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func newRingBuffer(max int) *ringBuffer { return &ringBuffer{max: max} }

func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	if len(r.buf) > r.max {
		r.buf = r.buf[len(r.buf)-r.max:]
	}
	return len(p), nil
}

func (r *ringBuffer) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(append([]byte(nil), r.buf...))
}
