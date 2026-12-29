package officebin

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// stubRuntime 是 officebin.RuntimeProvider 的最小替身。
type stubRuntime struct {
	nodeInstalled bool
	nodeBin       string
	npmBin        string
}

func (s *stubRuntime) NodeBin() string     { return s.nodeBin }
func (s *stubRuntime) NpmBin() string      { return s.npmBin }
func (s *stubRuntime) NodeInstalled() bool { return s.nodeInstalled }
func (s *stubRuntime) VenvPython() string  { return "" }
func (s *stubRuntime) VenvInstalled() bool { return false }
func (s *stubRuntime) PathDirs() []string  { return nil }
func (s *stubRuntime) PyPkgs() []PyPkgRef  { return nil }

// 造一份「文件在」的最小 Office 安装（只供 Installed() 判定）。
func fakeInstalledOffice(t *testing.T, m *Manager) {
	t.Helper()
	if EnginePackage() == "" {
		t.Skip("当前平台没有预编译引擎包")
	}
	cli := m.CLIPath()
	if err := os.MkdirAll(filepath.Dir(cli), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cli, []byte("// cli"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(m.nodeModulesDir(), filepath.FromSlash(EnginePackage())), 0o755); err != nil {
		t.Fatal(err)
	}
}

// 找不到 node 时自检只能回答「未检测」，不能把 unavailable 缓存下去；
// 之后 node 就绪，探测要能恢复成真实后端。
func TestProbeMissingNodeIsNotCachedUnavailable(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fakeInstalledOffice(t, m)

	m.SetRuntimes(&stubRuntime{nodeInstalled: false})
	if got := m.Probe(context.Background()); got != "" {
		t.Fatalf("缺 node 时 Probe 应返回空串，得到 %q", got)
	}
	if st := m.Status(); st.Backend != "" {
		t.Fatalf("缺 node 不该把 backend 缓存成 unavailable: %+v", st)
	}

	// 换上一个会打印 capabilities 结果的假 node，探测应恢复成 native。
	node := filepath.Join(t.TempDir(), "node")
	script := "#!/bin/sh\nprintf '{\"runtime\":{\"backend\":\"native\"}}'\n"
	if err := os.WriteFile(node, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	m.SetRuntimes(&stubRuntime{nodeInstalled: true, nodeBin: node})
	if got := m.Probe(context.Background()); got != "native" {
		t.Fatalf("node 就绪后 Probe = %q，want native", got)
	}
	if st := m.Status(); st.Backend != "native" {
		t.Fatalf("Status.Backend = %q，want native", st.Backend)
	}
}

// 应用启动时 Node 还没装好，Status 查询可能先走到 NpmPath；之后用户在运行时页
// 装好 Node，NpmPath 必须恢复，不能因为早期一次空结果就永久报「缺少 npm」。
func TestNpmPathRecoversAfterNodeInstalled(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.SetRuntimes(&stubRuntime{nodeInstalled: false})
	if _, err := m.NpmPath(); err == nil {
		t.Fatal("缺 Node 时 NpmPath 应报错")
	}
	if st := m.Status(); st.NpmPath != "" {
		t.Fatalf("缺 Node 时 Status.NpmPath 应为空，得到 %q", st.NpmPath)
	}

	dir := t.TempDir()
	node := filepath.Join(dir, "node")
	if err := os.WriteFile(node, []byte("#!/bin/sh\nprintf 'v26.15.1\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	npm := filepath.Join(dir, "npm")
	if err := os.WriteFile(npm, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m.SetRuntimes(&stubRuntime{nodeInstalled: true, nodeBin: node, npmBin: npm})
	if got, err := m.NpmPath(); err != nil || got != npm {
		t.Fatalf("Node 装好后 NpmPath = %q, %v；want %q", got, err, npm)
	}
	st := m.Status()
	if st.NpmPath != npm {
		t.Fatalf("Node 装好后 Status.NpmPath = %q，want %q", st.NpmPath, npm)
	}
	if st.NodeVersion != "v26.15.1" {
		t.Fatalf("Node 装好后 Status.NodeVersion = %q，want v26.15.1", st.NodeVersion)
	}

	// npm 被删掉后不能继续返回陈旧路径。
	if err := os.Remove(npm); err != nil {
		t.Fatal(err)
	}
	if _, err := m.NpmPath(); err == nil {
		t.Fatal("npm 文件不存在时 NpmPath 应报错")
	}
}

// 托管 Node 升级后路径会变化，版本号缓存必须跟着新路径刷新。
func TestNodeVersionRefreshesWhenNodePathChanges(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeNode := func(version string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "node")
		script := "#!/bin/sh\nprintf '" + version + "\\n'\n"
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := writeNode("v26.15.1")
	m.SetRuntimes(&stubRuntime{nodeInstalled: true, nodeBin: first})
	if got := m.NodeVersion(); got != "v26.15.1" {
		t.Fatalf("第一次 NodeVersion = %q，want v26.15.1", got)
	}
	second := writeNode("v26.16.0")
	m.SetRuntimes(&stubRuntime{nodeInstalled: true, nodeBin: second})
	if got := m.NodeVersion(); got != "v26.16.0" {
		t.Fatalf("切换 Node 后 NodeVersion = %q，want v26.16.0", got)
	}
}

// Warmup 由装配层在 SetRuntimes 之后调用：后台补跑自检并写入真实后端。
func TestWarmupRunsAfterRuntimeWired(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	fakeInstalledOffice(t, m)
	node := filepath.Join(t.TempDir(), "node")
	script := "#!/bin/sh\nprintf '{\"runtime\":{\"backend\":\"native\"}}'\n"
	if err := os.WriteFile(node, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	m.SetRuntimes(&stubRuntime{nodeInstalled: true, nodeBin: node})
	m.Warmup()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if m.Status().Backend == "native" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Warmup 后 backend 未变为 native: %+v", m.Status())
}
