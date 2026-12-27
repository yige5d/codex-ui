// WebSocket-over-Unix 客户端：连接由 CodexUI 主进程托管的共享 `codex app-server`。
//
// Codex 的 `app-server --listen unix://...` 在 Unix socket 上说 WebSocket（RFC 6455），
// 不是裸 NDJSON 行。这里只实现客户端方向需要的最小子集：握手、文本帧（出站掩码）、
// 接收分片聚合、ping/pong/close；与仓库零依赖风格一致，不引入第三方 WebSocket 库。

package codex

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"codexui/backend/internal/wsframe"
)

const wsHandshakeTimeout = 10 * time.Second

// wsUnixConn 是一条连到 app-server Unix socket 的 WebSocket 客户端连接。
type wsUnixConn struct {
	conn net.Conn
	br   *bufio.Reader
	rd   wsframe.Reader
	wmu  sync.Mutex
}

// dialUnixWebSocket 连接 Unix socket 并完成 RFC 6455 握手。
func dialUnixWebSocket(ctx context.Context, socketPath string) (*wsUnixConn, error) {
	path := socketPath
	if resolved, err := filepath.EvalSymlinks(path); err == nil && resolved != "" {
		path = resolved
	}
	d := net.Dialer{Timeout: wsHandshakeTimeout}
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("连接共享 codex app-server 失败: %w", err)
	}
	// 握手阶段统一用有界 deadline，避免对端不回应时卡死启动。
	deadline := time.Now().Add(wsHandshakeTimeout)
	if d, ok := ctx.Deadline(); ok && time.Now().Before(d) && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(nonce[:])
	req := "GET / HTTP/1.1\r\n" +
		"Host: localhost\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + key + "\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if _, err := io.WriteString(conn, req); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("共享 codex app-server WebSocket 握手写入失败: %w", err)
	}
	br := bufio.NewReaderSize(conn, 64<<10)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("共享 codex app-server WebSocket 握手响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = resp.Body.Close()
		_ = conn.Close()
		return nil, fmt.Errorf("共享 codex app-server WebSocket 握手被拒: %s", resp.Status)
	}
	if got := wsframe.AcceptKey(key); got != resp.Header.Get("Sec-WebSocket-Accept") {
		_ = conn.Close()
		return nil, errors.New("共享 codex app-server WebSocket accept 校验失败")
	}
	_ = conn.SetDeadline(time.Time{})
	return &wsUnixConn{conn: conn, br: br}, nil
}

func (w *wsUnixConn) WriteText(payload []byte) error {
	return w.writeFrame(wsframe.OpText, payload)
}

func (w *wsUnixConn) writeControl(op byte, payload []byte) error {
	if len(payload) > wsframe.MaxControlPayload {
		payload = payload[:wsframe.MaxControlPayload]
	}
	return w.writeFrame(op, payload)
}

func (w *wsUnixConn) writeFrame(op byte, payload []byte) error {
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	frame := wsframe.EncodeMasked(op, payload, mask)
	w.wmu.Lock()
	defer w.wmu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := w.conn.Write(frame); err != nil {
		return fmt.Errorf("写入共享 codex app-server 失败: %w", err)
	}
	return nil
}

func (w *wsUnixConn) ReadMessage(maxBytes int) (byte, []byte, error) {
	return w.rd.ReadMessage(w.br, maxBytes)
}

func (w *wsUnixConn) Close() error {
	// 尽量发一个 close 帧，失败不影响关闭。
	_ = w.writeControl(wsframe.OpClose, []byte{0x03, 0xe8})
	return w.conn.Close()
}

// isUnixSocketAlive 判断 socket 路径当前是否至少能建立 Unix 连接（用于启动前的残留清理）。
func isUnixSocketAlive(path string) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	d := net.Dialer{Timeout: 300 * time.Millisecond}
	c, err := d.Dial("unix", path)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}
