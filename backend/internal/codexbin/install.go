package codexbin

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"codexui/backend/internal/claudebin"
)

const maxFileBytes = 1 << 30 // 1 GiB

type distInfo struct {
	Tarball      string `json:"tarball"`
	Integrity    string `json:"integrity"`
	UnpackedSize int64  `json:"unpackedSize"`
	Size         int64  `json:"size"`
}

type manifest struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Dist    distInfo `json:"dist"`
}

// install 取平台包 → 流式下载并解包 → 校验 sha512 → 试运行 → 落盘。
func (m *Manager) install(ctx context.Context, version, source string) error {
	if m.platform == "" {
		return fmt.Errorf("codexbin: 当前平台不支持 codex 平台包")
	}
	man, err := m.fetchManifest(ctx, source, version)
	if err != nil {
		return err
	}
	wantVersion := version + "-" + m.platform
	if man.Version != wantVersion {
		return fmt.Errorf("codexbin: registry 返回的版本是 %s，与请求的 %s 不一致", man.Version, wantVersion)
	}
	if man.Dist.Tarball == "" {
		return errors.New("codexbin: registry 没有返回 tarball 地址")
	}
	if man.Dist.Integrity == "" {
		return errors.New("codexbin: registry 没有提供 dist.integrity，拒绝安装未校验的二进制")
	}
	tarball, err := resolveTarball(m.registries[source], man.Dist.Tarball)
	if err != nil {
		return err
	}
	man.Dist.Tarball = tarball

	stage, err := os.MkdirTemp(m.root, ".stage-")
	if err != nil {
		return fmt.Errorf("codexbin: 创建临时目录: %w", err)
	}
	defer os.RemoveAll(stage)

	if err := m.downloadAndExtract(ctx, man, stage); err != nil {
		return err
	}
	bin := filepath.Join(stage, "bin", "codex")
	if err := os.Chmod(bin, 0o755); err != nil {
		return fmt.Errorf("codexbin: 设置可执行位: %w", err)
	}
	m.setPhase(claudebin.PhaseVerifying)
	if err := verifyBinary(ctx, bin, version); err != nil {
		return err
	}
	if err := os.Chmod(stage, 0o755); err != nil {
		return fmt.Errorf("codexbin: 设置版本目录权限: %w", err)
	}
	final := filepath.Join(m.root, version)
	if err := os.RemoveAll(final); err != nil {
		return fmt.Errorf("codexbin: 清理残留目录: %w", err)
	}
	if err := os.Rename(stage, final); err != nil {
		return fmt.Errorf("codexbin: 落盘版本目录: %w", err)
	}
	return nil
}

func resolveTarball(registry, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "//") {
		return "", errors.New("codexbin: tarball 地址不能是协议相对地址")
	}
	u, err := neturl.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("codexbin: 解析 tarball 地址: %w", err)
	}
	if !u.IsAbs() {
		base := strings.TrimRight(registry, "/")
		if strings.HasPrefix(u.Path, "/") {
			u, err = neturl.Parse(base + u.Path)
		} else {
			b, berr := neturl.Parse(base + "/")
			if berr != nil {
				return "", fmt.Errorf("codexbin: 解析下载源地址: %w", berr)
			}
			u = b.ResolveReference(u)
		}
		if err != nil {
			return "", fmt.Errorf("codexbin: 解析 tarball 地址: %w", err)
		}
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return "", fmt.Errorf("codexbin: tarball 地址必须是 http/https，实际 %q", u.Scheme)
	}
	base, err := neturl.Parse(strings.TrimSpace(registry))
	if err != nil {
		return "", fmt.Errorf("codexbin: 解析下载源地址: %w", err)
	}
	if base.Host == "" || !strings.EqualFold(u.Host, base.Host) {
		return "", fmt.Errorf("codexbin: tarball 主机 %q 与下载源 %q 不一致，拒绝下载", u.Host, base.Host)
	}
	return u.String(), nil
}

// fetchManifest 取平台包元数据：@openai/codex 的版本号带平台后缀，例如 0.180.0-linux-x64。
func (m *Manager) fetchManifest(ctx context.Context, source, version string) (manifest, error) {
	reg := strings.TrimRight(m.registries[source], "/")
	pkgVersion := version + "-" + m.platform
	url := fmt.Sprintf("%s/@openai/codex/%s", reg, pkgVersion)
	var man manifest
	if err := m.getJSON(ctx, url, &man); err != nil {
		return manifest{}, err
	}
	if man.Name == "" || man.Dist.Tarball == "" {
		return manifest{}, fmt.Errorf("codexbin: %s 没有返回有效的包元数据", url)
	}
	return man, nil
}

// fetchVersions 取最新版本与近期可用版本：只保留正式版（x.y.z），过滤 alpha 等标签。
func (m *Manager) fetchVersions(ctx context.Context, source string) ([]string, string, error) {
	reg := strings.TrimRight(m.registries[source], "/")
	var pk struct {
		DistTags map[string]string          `json:"dist-tags"`
		Versions map[string]json.RawMessage `json:"versions"`
	}
	if err := m.getJSON(ctx, reg+"/@openai/codex", &pk); err != nil {
		return nil, "", err
	}
	all := make([]string, 0, len(pk.Versions))
	for v := range pk.Versions {
		if validVersion(v) {
			all = append(all, v)
		}
	}
	if len(all) == 0 {
		return nil, "", errors.New("codexbin: registry 没有返回任何可用版本")
	}
	sort.Slice(all, func(i, j int) bool { return Compare(all[i], all[j]) > 0 })
	latest := pk.DistTags["latest"]
	if !validVersion(latest) {
		latest = all[0]
	}
	all = append([]string{latest}, removeString(all, latest)...)
	if len(all) > 40 {
		all = all[:40]
	}
	return all, latest, nil
}

func (m *Manager) getJSON(ctx context.Context, url string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("codexbin: 构造请求: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.npm.install-v1+json")
	resp, err := m.client.Do(req)
	if err != nil {
		return fmt.Errorf("codexbin: 请求 %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("codexbin: %s 返回 HTTP %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("codexbin: 读取响应: %w", err)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("codexbin: 解析响应: %w", err)
	}
	return nil
}

// downloadAndExtract 流式解包平台包里的 vendor/<target>/ 内容到 dst，同时校验整个
// 压缩包的 sha512。
func (m *Manager) downloadAndExtract(ctx context.Context, man manifest, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, man.Dist.Tarball, nil)
	if err != nil {
		return fmt.Errorf("codexbin: 构造下载请求: %w", err)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return fmt.Errorf("codexbin: 下载 %s: %w", man.Dist.Tarball, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("codexbin: 下载 %s 返回 HTTP %d", man.Dist.Tarball, resp.StatusCode)
	}
	total := resp.ContentLength
	if total <= 0 {
		total = man.Dist.Size
	}
	m.setProgress(total)

	hash := sha512.New()
	stream := io.TeeReader(&progressReader{r: resp.Body, m: m}, hash)
	gz, err := gzip.NewReader(stream)
	if err != nil {
		return fmt.Errorf("codexbin: 解压失败（不是有效的 gzip 包）: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	found := false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("codexbin: 解析 tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		name := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		parts := strings.Split(name, "/")
		// 包内布局：package/vendor/<target>/bin/codex、codex-path/rg、codex-resources/...
		if len(parts) < 4 || parts[0] != "package" || parts[1] != "vendor" {
			continue
		}
		rel := path.Join(parts[3:]...)
		if rel == "" || rel == "." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) || strings.ContainsRune(rel, 0) {
			continue
		}
		if hdr.Size <= 0 || hdr.Size > maxFileBytes {
			return fmt.Errorf("codexbin: 包内文件 %s 大小异常（%d 字节）", rel, hdr.Size)
		}
		m.setPhase(claudebin.PhaseExtracting)
		out := filepath.Join(dst, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return fmt.Errorf("codexbin: 创建目录: %w", err)
		}
		mode := hdr.FileInfo().Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		f, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return fmt.Errorf("codexbin: 写入 %s: %w", rel, err)
		}
		_, copyErr := io.CopyN(f, tr, hdr.Size)
		closeErr := f.Close()
		if copyErr != nil {
			return fmt.Errorf("codexbin: 解包 %s: %w", rel, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("codexbin: 关闭 %s: %w", rel, closeErr)
		}
		if rel == "bin/codex" {
			found = true
		}
	}
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return fmt.Errorf("codexbin: 读取剩余数据: %w", err)
	}
	if !found {
		return errors.New("codexbin: 压缩包里没有 bin/codex")
	}
	got := "sha512-" + base64.StdEncoding.EncodeToString(hash.Sum(nil))
	if got != man.Dist.Integrity {
		return fmt.Errorf("codexbin: 完整性校验失败（期望 %s，实际 %s）；可能是镜像内容与官方不一致", man.Dist.Integrity, got)
	}
	return nil
}

func verifyBinary(ctx context.Context, bin, version string) error {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, bin, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("codexbin: 下载的二进制无法运行: %v；输出: %s", err, tailText(string(out), 300))
	}
	if !strings.Contains(string(out), version) {
		return fmt.Errorf("codexbin: 版本校验失败，期望 %s，实际输出 %q", version, tailText(string(out), 200))
	}
	return nil
}

type progressReader struct {
	r io.Reader
	m *Manager
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.m.addProgress(int64(n))
	}
	return n, err
}
