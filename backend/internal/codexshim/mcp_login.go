package codexshim

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Codex 0.180.0 的 app-server 没有「提交 OAuth 回调 URL」的 RPC：`mcpServer/oauth/login`
// 只监听本机 loopback 等浏览器回调，NAS 部署下远程浏览器的 localhost 指向用户自己的
// 机器，回调永远到不了这里。Codex CLI 的 `codex mcp login --no-browser` 则官方支持
// 「打印授权 URL + 从 stdin 读回粘贴的完整回调 URL」。这里由 shim 托管该子进程：
//   - 用同一个 CODEX_HOME 与同一组 `-c mcp_servers.*` 覆盖（与 app-server 看到的一致）；
//   - 从 stdout 取授权 URL，解析 state 交回网关做 pending 关联；
//   - 浏览器跳到 127.0.0.1 打不开时，用户复制地址栏完整链接贴回面板，这里写进子进程
//     stdin，由 Codex 自己校验 state/PKCE 并换 token、写凭据；
//   - 成功/失败后清理子进程，成功时让 app-server 重载 MCP 配置（它自己不会知道外部
//     CLI 进程刚写了新 token）。
const (
	mcpCredentialStoreArg  = `mcp_oauth_credentials_store="file"`
	mcpLoginStartTimeout   = 25 * time.Second
	mcpCallbackWaitTimeout = 20 * time.Second
	mcpReloadTimeout       = 5 * time.Second
	mcpLoginMaxLifetime    = 6 * time.Minute
	mcpLogoutTimeout       = 30 * time.Second
	maxMCPCallbackBytes    = 64 * 1024
)

type mcpLogin struct {
	name    string
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stderr  *mcpStderrBuffer
	authURL chan string
	done    chan struct{}
	waitErr error
	timer   *time.Timer

	mu        sync.Mutex
	submitted bool
	stopped   bool
}

// mcpStderrBuffer 只保留最后一段 stderr 用于脱敏后的错误提示，避免管道写满阻塞子进程。
type mcpStderrBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *mcpStderrBuffer) Write(p []byte) (int, error) {
	n := len(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		b.limit = 16 << 10
	}
	if rem := b.limit - b.buf.Len(); rem > 0 {
		if len(p) > rem {
			p = p[:rem]
		}
		_, _ = b.buf.Write(p)
	}
	return n, nil
}

func (b *mcpStderrBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func validMCPLoginServerName(name string) bool {
	return validMCPName(name) && !strings.HasPrefix(name, "-")
}

// extractMCPAuthURL 从子进程 stdout 的一行里取出授权 URL。
// 实测输出是一行裸 URL：
//
//	Authorize the MCP server by opening this URL in your browser:
//	http://127.0.0.1:43881/authorize?response_type=code&...
func extractMCPAuthURL(line string) string {
	s := strings.TrimSpace(line)
	for _, scheme := range []string{"https://", "http://"} {
		idx := strings.Index(s, scheme)
		if idx < 0 {
			continue
		}
		candidate := s[idx:]
		if cut := strings.IndexAny(candidate, " \t\r\n"); cut >= 0 {
			candidate = candidate[:cut]
		}
		candidate = strings.TrimRight(candidate, ".,;)]}>'\"")
		u, err := url.Parse(candidate)
		if err != nil || u.Scheme == "" || u.Host == "" {
			continue
		}
		if u.RawQuery == "" {
			continue
		}
		return candidate
	}
	return ""
}

// parseMCPOAuthState 从授权 URL 的 query 取 state；取不到再试 redirect_uri 里的 state。
func parseMCPOAuthState(authURL string) string {
	u, err := url.Parse(strings.TrimSpace(authURL))
	if err != nil {
		return ""
	}
	if state := strings.TrimSpace(u.Query().Get("state")); state != "" {
		return state
	}
	redirect := strings.TrimSpace(u.Query().Get("redirect_uri"))
	if redirect == "" {
		return ""
	}
	ru, err := url.Parse(redirect)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(ru.Query().Get("state"))
}

// validateMCPCallbackURL 校验用户粘贴的回调地址，返回 trim 后的值。
//
// 真正的 OAuth 参数校验（state/PKCE/redirect_uri 严格匹配/重复参数）仍由 Codex CLI
// 自己做；这里只挡掉明显非法或危险的输入。错误信息绝不回显输入内容（里面含 code/state）。
func validateMCPCallbackURL(raw string) (string, error) {
	if strings.ContainsAny(raw, "\r\n\x00") {
		return "", errors.New("回调链接包含非法控制字符")
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("请粘贴完整的回调链接")
	}
	if len(s) > maxMCPCallbackBytes {
		return "", errors.New("回调链接过长（超过 64 KiB）")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("回调链接不是有效的完整 URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("回调链接必须是 http 或 https 地址")
	}
	if u.User != nil || u.Fragment != "" {
		return "", errors.New("回调链接不能包含凭据或片段")
	}
	return s, nil
}

func mcpExitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// sanitizeMCPLoginStderr 从 stderr 里挑一行可读原因，过滤掉 URL 与含 code/state 的行，
// 避免把授权码或回调地址带进界面/日志。
func sanitizeMCPLoginStderr(stderr string) string {
	lines := strings.Split(stderr, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(line, "://") ||
			strings.Contains(lower, "code=") ||
			strings.Contains(lower, "state=") ||
			strings.Contains(lower, "callback url (input hidden)") ||
			strings.Contains(lower, "warning: proceeding") {
			continue
		}
		if len(line) > 240 {
			line = line[:240] + "…"
		}
		return line
	}
	return ""
}

func mcpLoginFailure(prefix string, err error, stderr string) string {
	code := mcpExitCode(err)
	detail := sanitizeMCPLoginStderr(stderr)
	switch {
	case detail != "" && code >= 0:
		return fmt.Sprintf("%s（退出码 %d）：%s", prefix, code, detail)
	case detail != "":
		return prefix + "：" + detail
	case code >= 0:
		return fmt.Sprintf("%s（退出码 %d）", prefix, code)
	default:
		return prefix
	}
}

// mcpBaseArgs 是登录/登出子进程的配置覆盖：用户级 config.toml 由 CLI 自己读，
// 这里只补项目级覆盖（applyMCPConfig）与工具审批模式覆盖。
func (s *shim) mcpBaseArgs() []string {
	args := []string{"-c", mcpCredentialStoreArg}
	return append(args, s.applyMCPConfig()...)
}

func (s *shim) mcpLoginArgs(serverName string) []string {
	args := []string{"mcp", "login", "--no-browser"}
	args = append(args, s.mcpBaseArgs()...)
	// `--` 之后只可能是服务名，避免以 - 开头的名字被 clap 当成参数（前面已再挡一次）。
	args = append(args, "--", serverName)
	return args
}

func (s *shim) mcpLogoutArgs(serverName string) []string {
	args := []string{"mcp", "logout"}
	args = append(args, s.mcpBaseArgs()...)
	args = append(args, "--", serverName)
	return args
}

func (s *shim) commandEnv() []string {
	return append(os.Environ(), "CODEX_HOME="+s.home)
}

func (s *shim) putMCPLogin(login *mcpLogin) *mcpLogin {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	if s.mcpLogins == nil {
		s.mcpLogins = map[string]*mcpLogin{}
	}
	old := s.mcpLogins[login.name]
	s.mcpLogins[login.name] = login
	return old
}

func (s *shim) getMCPLogin(name string) *mcpLogin {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	return s.mcpLogins[name]
}

func (s *shim) takeMCPLogin(name string) *mcpLogin {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	login := s.mcpLogins[name]
	if login != nil {
		delete(s.mcpLogins, name)
	}
	return login
}

func (s *shim) removeMCPLogin(login *mcpLogin) {
	if login == nil {
		return
	}
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	if s.mcpLogins[login.name] == login {
		delete(s.mcpLogins, login.name)
	}
}

// stopMCPLogin 幂等地结束子进程并关闭 stdin。
func stopMCPLogin(login *mcpLogin) {
	if login == nil {
		return
	}
	login.mu.Lock()
	if login.stopped {
		login.mu.Unlock()
		return
	}
	login.stopped = true
	if login.stdin != nil {
		_ = login.stdin.Close()
	}
	login.mu.Unlock()
	if login.timer != nil {
		login.timer.Stop()
	}
	if login.cmd != nil && login.cmd.Process != nil {
		_ = login.cmd.Process.Kill()
	}
}

// closeMCPLogins 在 shim 退出时终结所有还没完成的登录子进程。
func (s *shim) closeMCPLogins() {
	s.mcpMu.Lock()
	logins := make([]*mcpLogin, 0, len(s.mcpLogins))
	for _, login := range s.mcpLogins {
		logins = append(logins, login)
	}
	s.mcpLogins = nil
	s.mcpMu.Unlock()
	for _, login := range logins {
		stopMCPLogin(login)
	}
}

func (s *shim) waitMCPLogin(login *mcpLogin, stdout io.Reader) {
	br := bufio.NewReaderSize(stdout, 64*1024)
	sent := false
	for {
		line, err := br.ReadString('\n')
		if !sent && line != "" {
			if authURL := extractMCPAuthURL(line); authURL != "" {
				sent = true
				select {
				case login.authURL <- authURL:
				default:
				}
			}
		}
		if err != nil {
			break
		}
	}
	err := login.cmd.Wait()
	login.waitErr = err
	if login.timer != nil {
		login.timer.Stop()
	}
	close(login.done)
	s.removeMCPLogin(login)
}

// startMCPLogin 启动 `codex mcp login --no-browser <name>`，返回授权 URL 与 state。
func (s *shim) startMCPLogin(serverName string) (string, string, error) {
	name := strings.TrimSpace(serverName)
	if !validMCPLoginServerName(name) {
		return "", "", errors.New("非法的 MCP 服务名")
	}
	if strings.TrimSpace(s.bin) == "" {
		return "", "", errors.New("找不到 codex 二进制")
	}
	cmd := exec.Command(s.bin, s.mcpLoginArgs(name)...)
	cmd.Env = s.commandEnv()
	if s.opt.cwd != "" {
		cmd.Dir = s.opt.cwd
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", "", errors.New("无法启动 Codex MCP 授权进程")
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", "", errors.New("无法启动 Codex MCP 授权进程")
	}
	stderr := &mcpStderrBuffer{limit: 16 << 10}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return "", "", errors.New("无法启动 Codex MCP 授权进程")
	}
	login := &mcpLogin{
		name:    name,
		cmd:     cmd,
		stdin:   stdin,
		stderr:  stderr,
		authURL: make(chan string, 1),
		done:    make(chan struct{}),
	}
	login.timer = time.AfterFunc(mcpLoginMaxLifetime, func() {
		s.removeMCPLogin(login)
		stopMCPLogin(login)
	})
	if old := s.putMCPLogin(login); old != nil && old != login {
		stopMCPLogin(old)
	}
	go s.waitMCPLogin(login, stdout)

	timeout := time.NewTimer(mcpLoginStartTimeout)
	defer timeout.Stop()
	select {
	case authURL := <-login.authURL:
		state := parseMCPOAuthState(authURL)
		if state == "" {
			s.removeMCPLogin(login)
			stopMCPLogin(login)
			return "", "", errors.New("Codex 返回的授权地址里没有 state，无法关联回调")
		}
		return authURL, state, nil
	case <-login.done:
		select {
		case authURL := <-login.authURL:
			state := parseMCPOAuthState(authURL)
			if state != "" {
				return authURL, state, nil
			}
		default:
		}
		s.removeMCPLogin(login)
		if login.waitErr != nil {
			return "", "", errors.New(mcpLoginFailure("Codex MCP 授权失败", login.waitErr, login.stderr.String()))
		}
		return "", "", errors.New("Codex MCP 授权进程提前退出")
	case <-timeout.C:
		s.removeMCPLogin(login)
		stopMCPLogin(login)
		return "", "", errors.New("启动 Codex MCP 授权超时")
	}
}

func (s *shim) reloadMCPServers() {
	if s.getClient() == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), mcpReloadTimeout)
	defer cancel()
	_, _ = s.requestRPC(ctx, "config/mcpServer/reload", nil)
}

// submitMCPCallback 把粘贴的完整回调 URL 交给等待中的 codex mcp login 子进程。
func (s *shim) submitMCPCallback(serverName, callbackURL string) error {
	name := strings.TrimSpace(serverName)
	if !validMCPLoginServerName(name) {
		return errors.New("非法的 MCP 服务名")
	}
	callback, err := validateMCPCallbackURL(callbackURL)
	if err != nil {
		return err
	}
	login := s.getMCPLogin(name)
	if login == nil {
		return errors.New("这次 MCP 授权已过期或已结束，请重新发起")
	}
	login.mu.Lock()
	if login.stopped {
		login.mu.Unlock()
		return errors.New("这次 MCP 授权已结束，请重新发起")
	}
	if login.submitted {
		login.mu.Unlock()
		return errors.New("这次授权的回调已经提交过了")
	}
	login.submitted = true
	var writeErr error
	if login.stdin == nil {
		writeErr = errors.New("stdin unavailable")
	} else {
		_, writeErr = io.WriteString(login.stdin, callback+"\n")
	}
	login.mu.Unlock()
	if writeErr != nil {
		s.removeMCPLogin(login)
		stopMCPLogin(login)
		return errors.New("提交回调失败：授权进程已结束，请重新发起")
	}

	timeout := time.NewTimer(mcpCallbackWaitTimeout)
	defer timeout.Stop()
	select {
	case <-login.done:
		if login.waitErr != nil {
			return errors.New(mcpLoginFailure("Codex MCP 授权失败", login.waitErr, login.stderr.String()))
		}
	case <-timeout.C:
		s.removeMCPLogin(login)
		stopMCPLogin(login)
		return errors.New("等待 Codex 完成授权超时，请重新发起")
	}
	s.reloadMCPServers()
	return nil
}

// cancelMCPLogin 结束某服务正在等待回调的登录子进程；没有进行中的登录时静默成功。
func (s *shim) cancelMCPLogin(serverName string) {
	name := strings.TrimSpace(serverName)
	if !validMCPLoginServerName(name) {
		return
	}
	if login := s.takeMCPLogin(name); login != nil {
		stopMCPLogin(login)
	}
}

// clearMCPAuth 走 CLI 登出（app-server 0.180 没有 MCP logout RPC），再重载配置。
func (s *shim) clearMCPAuth(serverName string) error {
	name := strings.TrimSpace(serverName)
	if !validMCPLoginServerName(name) {
		return errors.New("非法的 MCP 服务名")
	}
	if strings.TrimSpace(s.bin) == "" {
		return errors.New("找不到 codex 二进制")
	}
	if pending := s.takeMCPLogin(name); pending != nil {
		stopMCPLogin(pending)
	}
	ctx, cancel := context.WithTimeout(context.Background(), mcpLogoutTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.bin, s.mcpLogoutArgs(name)...)
	cmd.Env = s.commandEnv()
	if s.opt.cwd != "" {
		cmd.Dir = s.opt.cwd
	}
	_, err := cmd.Output()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errors.New("Codex MCP 登出超时")
		}
		stderr := ""
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			stderr = string(ee.Stderr)
		}
		return errors.New(mcpLoginFailure("Codex MCP 登出失败", err, stderr))
	}
	s.reloadMCPServers()
	return nil
}
