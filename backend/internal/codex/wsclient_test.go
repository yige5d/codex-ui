package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"codexui/backend/internal/wsframe"
)

// fakeWSServer 是 Unix socket 上的最小 WebSocket 服务端，供传输层测试使用。
type fakeWSServer struct {
	path string
	ln   net.Listener
	wg   sync.WaitGroup
}

func startFakeWSServer(t *testing.T, onConn func(conn net.Conn, br *bufio.Reader)) *fakeWSServer {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeWSServer{path: path, ln: ln}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer conn.Close()
				br := bufio.NewReader(conn)
				req, err := http.ReadRequest(br)
				if err != nil {
					return // isUnixSocketAlive 这类裸探测连接
				}
				key := req.Header.Get("Sec-WebSocket-Key")
				if key == "" {
					return
				}
				resp := "HTTP/1.1 101 Switching Protocols\r\n" +
					"Upgrade: websocket\r\n" +
					"Connection: Upgrade\r\n" +
					"Sec-WebSocket-Accept: " + wsframe.AcceptKey(key) + "\r\n\r\n"
				if _, err := io.WriteString(conn, resp); err != nil {
					return
				}
				onConn(conn, br)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		_ = os.Remove(path)
		s.wg.Wait()
	})
	return s
}

func writeTestWS(conn net.Conn, payload []byte) error {
	_, err := conn.Write(wsframe.Encode(wsframe.OpText, payload))
	return err
}

func readTestWS(conn net.Conn, rd *wsframe.Reader) (map[string]any, error) {
	op, payload, err := rd.ReadMessage(conn, wsframe.DefaultMaxMessageBytes)
	if err != nil {
		return nil, err
	}
	if op != wsframe.OpText {
		return nil, fmt.Errorf("unexpected opcode %d", op)
	}
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func TestUnixClientRPCNotificationAndServerRequest(t *testing.T) {
	type seenRequest struct {
		id     json.RawMessage
		method string
		params json.RawMessage
	}
	reqCh := make(chan seenRequest, 1)
	responded := make(chan map[string]any, 1)

	srv := startFakeWSServer(t, func(conn net.Conn, br *bufio.Reader) {
		rd := &wsframe.Reader{}
		// initialize
		m, err := readTestWS(conn, rd)
		if err != nil {
			return
		}
		id := m["id"]
		_ = writeTestWS(conn, []byte(`{"id":`+mustJSON(id)+`,"result":{"userAgent":"codex/0.180.0 (test)","codexHome":"/tmp/home","platformFamily":"unix","platformOs":"linux"}}`))
		// initialized
		if _, err := readTestWS(conn, rd); err != nil {
			return
		}
		// ping request + broadcast notification + server request
		m, err = readTestWS(conn, rd)
		if err != nil {
			return
		}
		_ = writeTestWS(conn, []byte(`{"method":"turn/started","params":{"threadId":"t1","turn":{"id":"turn1"}}}`))
		_ = writeTestWS(conn, []byte(`{"id":"srv-1","method":"item/commandExecution/requestApproval","params":{"threadId":"t1","itemId":"i1"}}`))
		_ = writeTestWS(conn, []byte(`{"id":`+mustJSON(m["id"])+`,"result":{"ok":true}}`))
		// wait for response to server request
		for {
			resp, err := readTestWS(conn, rd)
			if err != nil {
				return
			}
			if fmt.Sprint(resp["id"]) == "srv-1" {
				responded <- resp
				return
			}
		}
	})

	client := NewUnixClient(srv.path)
	notify := make(chan string, 1)
	client.SetNotificationHandler(func(method string, params json.RawMessage) {
		select {
		case notify <- method:
		default:
		}
	})
	var clientPtr atomic.Pointer[Client]
	client.SetRequestHandler(func(id json.RawMessage, method string, params json.RawMessage) {
		reqCh <- seenRequest{id: append(json.RawMessage(nil), id...), method: method, params: append(json.RawMessage(nil), params...)}
		_ = clientPtr.Load().Respond(id, map[string]any{"decision": "accept"})
	})
	clientPtr.Store(client)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	init, err := client.Start(ctx)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if init.PlatformOS != "linux" {
		t.Fatalf("init = %+v", init)
	}
	if _, err := client.Request(ctx, "ping", map[string]any{"x": 1}); err != nil {
		t.Fatalf("Request: %v", err)
	}
	select {
	case method := <-notify:
		if method != "turn/started" {
			t.Fatalf("notification = %q", method)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到广播通知")
	}
	select {
	case r := <-reqCh:
		if r.method != "item/commandExecution/requestApproval" {
			t.Fatalf("server request = %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到服务端请求")
	}
	select {
	case resp := <-responded:
		res := resp["result"].(map[string]any)
		if res["decision"] != "accept" {
			t.Fatalf("响应内容不对: %+v", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("服务端请求回包未到达")
	}
	_ = client.Close()
	if client.Alive() {
		t.Fatal("Close 后 Alive 仍为 true")
	}
}

func TestUnixClientStartMissingSocket(t *testing.T) {
	client := NewUnixClient(filepath.Join(t.TempDir(), "missing.sock"))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := client.Start(ctx); err == nil {
		t.Fatal("socket 不存在时应报错")
	}
}

func mustJSON(v any) string {
	if v == nil {
		return "null"
	}
	b, _ := json.Marshal(v)
	if len(b) == 0 {
		return "null"
	}
	return string(b)
}

// TestFakeSharedCodexServerHelper 在子进程里充当 `codex app-server --listen unix://...`，
// 用于测试 SharedServer 的启动、连接与自动重启（不依赖真实 Codex 二进制）。
func TestFakeSharedCodexServerHelper(t *testing.T) {
	if os.Getenv("GO_WANT_FAKE_SHARED_CODEX") != "1" {
		return
	}
	socketPath := ""
	for _, a := range os.Args {
		if strings.HasPrefix(a, "unix://") {
			socketPath = strings.TrimPrefix(a, "unix://")
			break
		}
	}
	if socketPath == "" {
		fmt.Fprintln(os.Stderr, "fake shared codex: missing --listen unix:// path")
		os.Exit(2)
	}
	_ = os.Remove(socketPath)
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake shared codex listen:", err)
		os.Exit(1)
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			os.Exit(0)
		}
		go fakeSharedCodexConn(conn)
	}
}

func fakeSharedCodexConn(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	key := req.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		return
	}
	_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+wsframe.AcceptKey(key)+"\r\n\r\n")
	rd := &wsframe.Reader{}
	for {
		op, payload, err := rd.ReadMessage(br, wsframe.DefaultMaxMessageBytes)
		if err != nil || op == wsframe.OpClose {
			return
		}
		if op != wsframe.OpText {
			continue
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(payload, &m) != nil {
			continue
		}
		if m.Method == "test/exit" {
			os.Exit(0)
		}
		if len(m.ID) == 0 || string(m.ID) == "null" {
			continue
		}
		var result any = map[string]any{}
		switch m.Method {
		case "initialize":
			result = map[string]any{
				"userAgent":      "codex/0.180.0 (fake-shared)",
				"codexHome":      os.Getenv("CODEX_HOME"),
				"platformFamily": "unix",
				"platformOs":     "linux",
			}
		case "account/read":
			result = map[string]any{"account": nil, "requiresOpenaiAuth": false}
		case "model/list":
			result = map[string]any{"data": []any{}}
		}
		b, _ := json.Marshal(map[string]any{"id": m.ID, "result": result})
		_, _ = conn.Write(wsframe.Encode(wsframe.OpText, b))
	}
}

func writeFakeSharedCodexBin(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-codex")
	script := "#!/bin/sh\nexec \"$FAKE_SHARED_CODEX_TEST_BIN\" -test.run '^TestFakeSharedCodexServerHelper$' -- \"$@\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GO_WANT_FAKE_SHARED_CODEX", "1")
	t.Setenv("FAKE_SHARED_CODEX_TEST_BIN", os.Args[0])
	return bin
}

func TestSharedServerEnsureConnectRestartAndClose(t *testing.T) {
	bin := writeFakeSharedCodexBin(t)
	base := t.TempDir()
	home := filepath.Join(base, "codex-home")
	sock := filepath.Join(base, "run", "app-server.sock")
	srv := NewSharedServer(func() string { return bin }, home, sock, "-c", `mcp_oauth_credentials_store="file"`)
	t.Cleanup(func() { _ = srv.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Ensure(ctx); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	pid1 := srv.PID()
	if pid1 == 0 {
		t.Fatal("Ensure 后应记录进程 PID")
	}
	// 权限：socket 目录 0700（目录文件本身是 symlink，权限看目录）。
	if st, err := os.Stat(filepath.Dir(sock)); err != nil || st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("socket 目录权限应只允许本用户: %v %v", st, err)
	}
	svc := NewService(bin, home)
	svc.SetSharedServer(srv)
	t.Cleanup(svc.Close)
	st := svc.Snapshot(ctx)
	if st.State != "ready" {
		t.Fatalf("Service.Snapshot 共享模式应 ready: %+v", st)
	}

	// 首次连接用于触发 fake 进程退出，检验自动重启。
	c1 := NewUnixClient(srv.SocketPath())
	if _, err := c1.Start(ctx); err != nil {
		t.Fatalf("client1 Start: %v", err)
	}
	if err := c1.Notify("test/exit", nil); err != nil {
		t.Fatalf("Notify exit: %v", err)
	}
	_ = c1.Close()
	// 等旧进程退出并由 watcher 拉起新进程（PID 必须变化）。
	time.Sleep(300 * time.Millisecond)

	deadline := time.Now().Add(6 * time.Second)
	var lastErr error
	restarted := false
	for time.Now().Before(deadline) {
		if pid2 := srv.PID(); pid2 != 0 && pid2 != pid1 {
			c2 := NewUnixClient(srv.SocketPath())
			if _, err := c2.Start(context.Background()); err == nil {
				_ = c2.Close()
				restarted = true
				break
			} else {
				lastErr = err
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !restarted {
		t.Fatalf("共享 app-server 异常退出后未自动重启: %v", lastErr)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("Close 后应清理 socket: %v", err)
	}
}
