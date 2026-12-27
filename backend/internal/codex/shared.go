package codex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// SharedServer 管理由 CodexUI 主进程托管的唯一 `codex app-server --listen unix://...`。
//
// 管理服务和共享模式下的 codex-shim 都通过 WebSocket-over-Unix 连接它；进程生命周期
// 归本进程所有：主进程退出即停止（另设 Pdeathsig 兜底），Codex 版本切换时 Restart 重建。
// 进程本身不在这里做 initialize——每个连接各自握手，与真实 app-server 的协议一致。
type SharedServer struct {
	binFn      func() string
	home       string
	socketPath string
	args       []string

	mu          sync.Mutex
	proc        *sharedProc
	closed      bool
	everStarted bool
	closeCh     chan struct{}
	kick        chan struct{}
}

type sharedProc struct {
	cmd     *exec.Cmd
	done    chan struct{}
	exitErr error // done 关闭后可读
	stderr  *ringBuffer
	bin     string
}

// NewSharedServer 构造共享服务器管理器。binFn 每次启动时现取，支持部署页切换版本。
func NewSharedServer(binFn func() string, home, socketPath string, args ...string) *SharedServer {
	s := &SharedServer{
		binFn:      binFn,
		home:       home,
		socketPath: socketPath,
		args:       append([]string(nil), args...),
		closeCh:    make(chan struct{}),
		kick:       make(chan struct{}, 1),
	}
	go s.watchLoop()
	return s
}

func (s *SharedServer) watchLoop() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.closeCh:
			return
		case <-s.kick:
			// 给异常退出一个很短的防抖窗口，避免与 Restart/Ensure 抢锁。
			select {
			case <-s.closeCh:
				return
			case <-time.After(150 * time.Millisecond):
			}
		case <-ticker.C:
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		if p := s.proc; p != nil {
			select {
			case <-p.done:
				s.proc = nil
			default:
			}
		}
		if s.everStarted && s.proc == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			_ = s.startLocked(ctx)
			cancel()
		}
		s.mu.Unlock()
	}
}

// SocketPath 返回共享 app-server 的 Unix socket 路径（也是 WebSocket URL 的连接点）。
func (s *SharedServer) SocketPath() string { return s.socketPath }

// PID 返回当前共享 app-server 进程 pid；未运行时返回 0。
func (s *SharedServer) PID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc != nil && s.proc.cmd != nil && s.proc.cmd.Process != nil {
		return s.proc.cmd.Process.Pid
	}
	return 0
}

// Ensure 确保共享 app-server 正在监听 socket；已运行则直接返回。
func (s *SharedServer) Ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("共享 codex app-server 已关闭")
	}
	if p := s.proc; p != nil {
		select {
		case <-p.done:
			// 进程已退出：清掉残留后重启。
			s.proc = nil
		default:
			// SIGKILL 之后 cmd.Wait 可能还没来得及关闭 done，而 socket 已经拒绝连接。
			// 只看 done 会把空窗期当成“仍在运行”，调用方随后拨号旧 socket 直接失败。
			if isUnixSocketAlive(s.socketPath) {
				return nil
			}
			s.stopLocked()
		}
	}
	return s.startLocked(ctx)
}

// Restart 停止当前进程并按当前 binFn 重新启动；用于 Codex 版本切换。
func (s *SharedServer) Restart(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("共享 codex app-server 已关闭")
	}
	s.stopLocked()
	return s.startLocked(ctx)
}

// Close 停止共享 app-server（主进程退出时调用）。
func (s *SharedServer) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	close(s.closeCh)
	s.stopLocked()
	_ = os.Remove(s.socketPath)
	return nil
}

func (s *SharedServer) startLocked(ctx context.Context) error {
	bin := ""
	if s.binFn != nil {
		bin = s.binFn()
	}
	if bin == "" {
		return ErrNotInstalled
	}
	if st, err := os.Stat(bin); err != nil || st.IsDir() {
		return fmt.Errorf("%w: %s", ErrNotInstalled, bin)
	}
	if s.home != "" {
		if err := os.MkdirAll(s.home, 0o700); err != nil {
			return fmt.Errorf("创建 CODEX_HOME 失败: %w", err)
		}
	}
	sockDir := filepath.Dir(s.socketPath)
	if err := os.MkdirAll(sockDir, 0o700); err != nil {
		return fmt.Errorf("创建共享 app-server socket 目录失败: %w", err)
	}
	// 数据目录下专门放 socket 的子目录收紧到 0700，和现有 unix 通道边界一致。
	_ = os.Chmod(sockDir, 0o700)
	_ = os.Remove(s.socketPath)

	cmdArgs := append([]string{"app-server"}, s.args...)
	cmdArgs = append(cmdArgs, "--listen", "unix://"+s.socketPath)
	cmd := exec.Command(bin, cmdArgs...)
	cmd.Env = append(os.Environ(), "CODEX_HOME="+s.home)
	// 独立进程组：停止时把它派生的子进程一并收掉；Pdeathsig 防止主进程异常退出后留孤儿。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	rb := newRingBuffer(16 << 10)
	cmd.Stdout = rb
	cmd.Stderr = rb
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动共享 codex app-server 失败: %w", err)
	}
	p := &sharedProc{cmd: cmd, done: make(chan struct{}), stderr: rb, bin: bin}
	s.proc = p
	go func() {
		p.exitErr = cmd.Wait()
		close(p.done)
		select {
		case s.kick <- struct{}{}:
		default:
		}
	}()

	// 等到 socket 真正可连接再返回；期间进程退出或超时都算启动失败。
	waitCtx := ctx
	var cancel context.CancelFunc
	if _, ok := ctx.Deadline(); !ok {
		waitCtx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		if isUnixSocketAlive(s.socketPath) {
			s.everStarted = true
			return nil
		}
		select {
		case <-p.done:
			s.proc = nil
			_ = os.Remove(s.socketPath)
			return fmt.Errorf("共享 codex app-server 启动后退出: %v%s", p.exitErr, stderrSuffix(rb))
		case <-t.C:
		case <-waitCtx.Done():
			s.stopLocked()
			return fmt.Errorf("等待共享 codex app-server 就绪超时: %w%s", waitCtx.Err(), stderrSuffix(rb))
		}
	}
}

func (s *SharedServer) stopLocked() {
	p := s.proc
	if p == nil {
		return
	}
	s.proc = nil
	select {
	case <-p.done:
		_ = os.Remove(s.socketPath)
		return
	default:
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
	}
	select {
	case <-p.done:
	case <-time.After(2 * time.Second):
		if p.cmd != nil && p.cmd.Process != nil {
			_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
			_ = p.cmd.Process.Kill()
		}
		// Wait 由等待协程负责；这里再给一个短窗口收尸，避免留下僵尸。
		select {
		case <-p.done:
		case <-time.After(time.Second):
		}
	}
	_ = os.Remove(s.socketPath)
}

func stderrSuffix(rb *ringBuffer) string {
	if rb == nil {
		return ""
	}
	if s := rb.String(); s != "" {
		return "；stderr: " + s
	}
	return ""
}
