package codexbin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codexui/backend/internal/claudebin"
)

func TestCompareAndValidVersion(t *testing.T) {
	if Compare("0.180.0", "0.179.9") <= 0 || Compare("1.0.0", "0.99.99") <= 0 {
		t.Fatal("语义版本比较应按数值而不是字典序")
	}
	if Compare("0.180.0", "0.180.0") != 0 {
		t.Fatal("相同版本应返回 0")
	}
	for _, v := range []string{"0.180.0", "1.2.3"} {
		if !validVersion(v) {
			t.Errorf("validVersion(%q) = false", v)
		}
	}
	for _, v := range []string{"0.180.0-alpha.1", "v0.180.0", "1.2", "", "01.2.3"} {
		if validVersion(v) {
			t.Errorf("validVersion(%q) = true", v)
		}
	}
}

func TestResolveTarball(t *testing.T) {
	const reg = "https://registry.npmmirror.com"
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{reg + "/@openai/codex/-/codex-0.180.0-linux-x64.tgz", "https://registry.npmmirror.com/@openai/codex/-/codex-0.180.0-linux-x64.tgz", true},
		{"/@openai/codex/-/x.tgz", "https://registry.npmmirror.com/@openai/codex/-/x.tgz", true},
		{"//evil.example/x.tgz", "", false},
		{"ftp://registry.npmmirror.com/x.tgz", "", false},
		{"https://evil.example/x.tgz", "", false},
	}
	for _, c := range cases {
		got, err := resolveTarball(reg, c.raw)
		if c.ok && (err != nil || got != c.want) {
			t.Errorf("resolveTarball(%q) = %q, %v", c.raw, got, err)
		}
		if !c.ok && err == nil {
			t.Errorf("resolveTarball(%q) 应拒绝，实际 %q", c.raw, got)
		}
	}
}

func makeTarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInstallFromFakeRegistry(t *testing.T) {
	platform := Platform()
	if platform == "" {
		t.Skip("当前平台不支持 codex 平台包")
	}
	const version = "9.9.9"
	script := "#!/bin/sh\necho 'codex-cli " + version + "'\n"
	payload := makeTarball(t, map[string]string{
		"package/vendor/" + platform + "/bin/codex":         script,
		"package/vendor/" + platform + "/codex-resources/a": "ok",
	})
	sum := sha512.Sum512(payload)
	integrity := "sha512-" + base64.StdEncoding.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/@openai/codex":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"dist-tags": map[string]string{"latest": version},
				"versions": map[string]any{
					version: "{}", "9.9.8": "{}", "9.9.10": "{}", version + "-alpha.1": "{}",
				},
			})
		case "/@openai/codex/" + version + "-" + platform:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "@openai/codex", "version": version + "-" + platform,
				"dist": map[string]any{
					"tarball": srv.URL + "/tarball.tgz", "integrity": integrity, "size": len(payload),
				},
			})
		case "/tarball.tgz":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	m, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.client = srv.Client()
	m.registries[SourceOfficial] = srv.URL
	if err := m.SetSource(SourceOfficial); err != nil {
		t.Fatal(err)
	}

	check, err := m.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if check.Latest != version {
		t.Fatalf("latest = %q, want %q", check.Latest, version)
	}
	if len(check.Versions) != 3 || check.Versions[0] != version {
		t.Fatalf("versions = %v，应过滤预发布版并按版本倒序", check.Versions)
	}

	if err := m.StartInstall(version, SourceOfficial); err != nil {
		t.Fatalf("StartInstall: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		st := m.Status()
		if st.Job != nil && isFinal(st.Job.Phase) {
			if st.Job.Phase != claudebin.PhaseDone {
				t.Fatalf("安装失败: phase=%s error=%s", st.Job.Phase, st.Job.Error)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("安装超时，当前 job=%+v", st.Job)
		}
		time.Sleep(20 * time.Millisecond)
	}
	bin, err := m.BinPath()
	if err != nil {
		t.Fatalf("BinPath: %v", err)
	}
	wantBin := filepath.Join(dir, version, "bin", "codex")
	if bin != wantBin {
		t.Fatalf("bin = %q, want %q", bin, wantBin)
	}
	if m.Active() != version {
		t.Fatalf("active = %q, want %q", m.Active(), version)
	}
	if _, err := os.Stat(filepath.Join(dir, version, "codex-resources", "a")); err != nil {
		t.Fatalf("平台包内其它资源也应解出: %v", err)
	}
	if err := m.StartInstall(version, SourceOfficial); err != claudebin.ErrInstalled {
		t.Fatalf("重复安装应返回 ErrInstalled，实际 %v", err)
	}
	if err := m.Delete(version); err != claudebin.ErrActive {
		t.Fatalf("删除生效版本应返回 ErrActive，实际 %v", err)
	}
}

func TestInstallRejectsBadIntegrity(t *testing.T) {
	platform := Platform()
	if platform == "" {
		t.Skip("当前平台不支持 codex 平台包")
	}
	const version = "9.9.7"
	payload := makeTarball(t, map[string]string{
		"package/vendor/" + platform + "/bin/codex": "#!/bin/sh\necho codex-cli " + version + "\n",
	})
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/@openai/codex/" + version + "-" + platform:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "@openai/codex", "version": version + "-" + platform,
				"dist": map[string]any{
					"tarball":   srv.URL + "/tarball.tgz",
					"integrity": "sha512-" + base64.StdEncoding.EncodeToString(make([]byte, 64)),
				},
			})
		case "/tarball.tgz":
			_, _ = io.Copy(w, bytes.NewReader(payload))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.client = srv.Client()
	m.registries[SourceOfficial] = srv.URL
	if err := m.StartInstall(version, SourceOfficial); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		st := m.Status()
		if st.Job != nil && isFinal(st.Job.Phase) {
			if st.Job.Phase != claudebin.PhaseError || !strings.Contains(st.Job.Error, "完整性校验失败") {
				t.Fatalf("应因校验失败报错，实际 phase=%s error=%q", st.Job.Phase, st.Job.Error)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("超时")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(m.root, version)); !os.IsNotExist(err) {
		t.Fatalf("校验失败不应落盘版本目录: %v", err)
	}
}

func TestManagerInstalledAndActivation(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"0.9.0", "0.10.0", "0.2.0"} {
		p := filepath.Join(dir, v, "bin")
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "codex"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 非版本目录与坏版本目录不应被列为已安装
	_ = os.MkdirAll(filepath.Join(dir, "tmp"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, "0.1.0"), 0o755)

	m, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	installed := m.Installed()
	if len(installed) != 3 || installed[0].Version != "0.10.0" || installed[2].Version != "0.2.0" {
		t.Fatalf("installed = %+v，应按版本号倒序且只列有效版本", installed)
	}
	if m.Active() != "0.10.0" {
		t.Fatalf("active = %q，应默认选最新已装版本", m.Active())
	}
	if err := m.SetActive("0.9.0"); err != nil {
		t.Fatal(err)
	}
	if m.Active() != "0.9.0" {
		t.Fatalf("after SetActive: %q", m.Active())
	}
	if err := m.SetActive("9.9.9"); err == nil {
		t.Fatal("切换到未安装版本应报错")
	}
	if err := m.Delete("0.9.0"); err != claudebin.ErrActive {
		t.Fatalf("删除 active 应返回 ErrActive，实际 %v", err)
	}
	if err := m.Delete("0.2.0"); err != nil {
		t.Fatal(err)
	}
	if len(m.Installed()) != 2 {
		t.Fatalf("删除后 installed = %+v", m.Installed())
	}
	// 状态持久化到 state.json
	m2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m2.Active() != "0.9.0" {
		t.Fatalf("重开后 active = %q，应保留 %q", m2.Active(), "0.9.0")
	}
	_ = fmt.Sprintf("%v", m2.Status())
}
