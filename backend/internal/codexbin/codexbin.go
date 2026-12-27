// Package codexbin 管理托管 codex 二进制的版本目录：从 npm 平台包下载、按版本隔离、
// 切换生效版本与删除，供网关的「设置 → 部署」页直接使用。
package codexbin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"codexui/backend/internal/atomicfile"
	"codexui/backend/internal/netproxy"
)

// 支持的 npm 源标识。字符串直接落盘，改名会让老配置失效。
const (
	SourceNpmmirror = "npmmirror"
	SourceTencent   = "tencent"
	SourceHuawei    = "huawei"
	SourceOfficial  = "official"
)

// Sources 是允许选择的源，顺序即设置页展示顺序。
var Sources = []string{SourceNpmmirror, SourceTencent, SourceHuawei, SourceOfficial}

// 安装任务的阶段。前端按字符串映射文案，不要改成数字。
const (
	PhaseDownloading = "downloading"
	PhaseExtracting  = "extracting"
	PhaseVerifying   = "verifying"
	PhaseDone        = "done"
	PhaseError       = "error"
	PhaseCancelled   = "cancelled"
)

var (
	// ErrNotInstalled 表示还没有可用的托管版本。
	ErrNotInstalled = errors.New("codexui: 未安装 Codex 运行时")
	// ErrBusy 表示已有安装任务在跑：同一时刻只允许一个，避免抢带宽与写目录。
	ErrBusy = errors.New("codexui: 已有安装任务在进行")
	// ErrInstalled 表示该版本已经装好。
	ErrInstalled = errors.New("codexui: 该版本已安装")
	// ErrActive 表示要删除的版本正在生效。
	ErrActive = errors.New("codexui: 正在使用的版本不能删除")
)

// Version 是已安装的一个版本。
type Version struct {
	Version     string    `json:"version"`
	Path        string    `json:"path"`
	Size        int64     `json:"size"`
	InstalledAt time.Time `json:"installed_at"`
	// InUse 是仍从这个二进制跑的会话数。codexbin 不知道会话，这一栏由网关
	// （gateway.codexRuntimeStatus）装配后填充；前端据此在删除前说清会打断几个对话。
	InUse int `json:"in_use"`
}

// Job 是一次安装任务的状态快照；前端轮询 /api/codex/runtime/status 拿它画进度条。
type Job struct {
	Version    string    `json:"version"`
	Source     string    `json:"source"`
	Phase      string    `json:"phase"`
	Downloaded int64     `json:"downloaded"`
	Total      int64     `json:"total"`
	Error      string    `json:"error,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
}

// Status 是「部署」页与启动检查共用的状态。
type Status struct {
	// Platform 是本机对应的 npm 平台包后缀（linux-x64 / linux-arm64）。
	Platform  string    `json:"platform"`
	Dir       string    `json:"dir"`
	Installed []Version `json:"installed"`
	Active    string    `json:"active"`
	Source    string    `json:"source"`
	// Latest 是最近一次检查得到的 registry 最新版本，空表示还没查过。
	Latest string `json:"latest"`
	// UpdateAvailable 表示最新版本高于当前生效版本。
	UpdateAvailable bool `json:"update_available"`
	// Job 为空表示没有正在跑或最近跑过的任务。
	Job *Job `json:"job"`
}

// CheckResult 是「检查更新」的返回：最新版本 + 可安装的近期版本列表。
type CheckResult struct {
	Source   string   `json:"source"`
	Latest   string   `json:"latest"`
	Versions []string `json:"versions"`
}

var defaultRegistries = map[string]string{
	SourceNpmmirror: "https://registry.npmmirror.com",
	SourceTencent:   "https://mirrors.cloud.tencent.com/npm",
	SourceHuawei:    "https://repo.huaweicloud.com/repository/npm",
	SourceOfficial:  "https://registry.npmjs.org",
}

type state struct {
	Active        string    `json:"active"`
	Source        string    `json:"source"`
	Latest        string    `json:"latest,omitempty"`
	LatestChecked time.Time `json:"latest_checked,omitzero"`
}

// Manager 管理 codex 版本目录与安装任务。
type Manager struct {
	root       string
	statePath  string
	platform   string
	client     *http.Client
	registries map[string]string

	writeMu sync.Mutex

	mu      sync.Mutex
	st      state
	job     *Job
	cancel  context.CancelFunc
	avail   []string
	availAt time.Time
}

// Open 准备版本目录并读取持久化状态。
func Open(dir string) (*Manager, error) {
	m := &Manager{
		root:      dir,
		statePath: filepath.Join(dir, "state.json"),
		platform:  Platform(),
		client: &http.Client{Transport: &http.Transport{
			Proxy:                 proxyForRequest,
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			IdleConnTimeout:       90 * time.Second,
		}},
		registries: map[string]string{},
	}
	for k, v := range defaultRegistries {
		m.registries[k] = v
	}
	if err := os.MkdirAll(m.root, 0o755); err != nil {
		return nil, fmt.Errorf("codexbin: 创建版本目录: %w", err)
	}
	m.load()

	installed := m.Installed()
	if m.st.Active != "" && !hasVersion(installed, m.st.Active) {
		m.st.Active = ""
	}
	if m.st.Active == "" && len(installed) > 0 {
		m.st.Active = installed[0].Version
	}
	_ = m.persist()
	return m, nil
}

func (m *Manager) load() {
	st := state{Source: SourceNpmmirror}
	if b, err := os.ReadFile(m.statePath); err == nil {
		var got state
		if json.Unmarshal(b, &got) == nil {
			st = got
		}
	}
	if !validSource(st.Source) {
		st.Source = SourceNpmmirror
	}
	m.st = st
}

func (m *Manager) persist() error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	m.mu.Lock()
	st := m.st
	m.mu.Unlock()
	if err := atomicfile.WriteJSON(m.statePath, st, atomicfile.Options{
		Perm:   0o644,
		Prefix: ".state-",
	}); err != nil {
		return fmt.Errorf("codexbin: %w", err)
	}
	return nil
}

// BinPath 返回当前生效版本的 codex 二进制；没有安装时返回 ErrNotInstalled。
func (m *Manager) BinPath() (string, error) {
	m.mu.Lock()
	active := m.st.Active
	m.mu.Unlock()
	if active == "" {
		return "", ErrNotInstalled
	}
	p := filepath.Join(m.root, active, "bin", "codex")
	st, err := os.Stat(p)
	if err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
		return "", ErrNotInstalled
	}
	return p, nil
}

// Active 返回当前生效版本号（可能为空）。
func (m *Manager) Active() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st.Active
}

// Installed 列出已安装版本，按版本号倒序。
func (m *Manager) Installed() []Version {
	entries, err := os.ReadDir(m.root)
	if err != nil {
		return []Version{}
	}
	out := make([]Version, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() || !validVersion(e.Name()) {
			continue
		}
		p := filepath.Join(m.root, e.Name(), "bin", "codex")
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			continue
		}
		v := Version{Version: e.Name(), Path: p, Size: st.Size()}
		if info, err := e.Info(); err == nil {
			v.InstalledAt = info.ModTime()
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return Compare(out[i].Version, out[j].Version) > 0 })
	return out
}

// Status 返回当前状态快照。
func (m *Manager) Status() Status {
	installed := m.Installed()
	m.mu.Lock()
	active, source, latest := m.st.Active, m.st.Source, m.st.Latest
	job := cloneJob(m.job)
	m.mu.Unlock()
	if active != "" && !hasVersion(installed, active) {
		active = ""
	}
	update := active != "" && latest != "" && Compare(latest, active) > 0
	return Status{
		Platform:        m.platform,
		Dir:             m.root,
		Installed:       installed,
		Active:          active,
		Source:          source,
		Latest:          latest,
		UpdateAvailable: update,
		Job:             job,
	}
}

// SetActive 切换生效版本。
func (m *Manager) SetActive(version string) error {
	version = trimVersion(version)
	if !hasVersion(m.Installed(), version) {
		return fmt.Errorf("codexbin: 版本 %s 未安装", version)
	}
	m.mu.Lock()
	m.st.Active = version
	m.mu.Unlock()
	return m.persist()
}

// CancelInstall 取消正在进行的安装任务。
func (m *Manager) CancelInstall() error {
	m.mu.Lock()
	job := cloneJob(m.job)
	cancel := m.cancel
	m.mu.Unlock()
	if job == nil || isFinal(job.Phase) || cancel == nil {
		return nil
	}
	cancel()
	return nil
}

// ClearJob 清掉最近一次安装任务状态。
func (m *Manager) ClearJob() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return nil
	}
	if !isFinal(m.job.Phase) {
		return ErrBusy
	}
	m.job = nil
	return nil
}

// Delete 删除一个未生效的已安装版本。
func (m *Manager) Delete(version string) error {
	version = trimVersion(version)
	if !validVersion(version) {
		return fmt.Errorf("codexbin: 非法的版本号 %q", version)
	}
	if !hasVersion(m.Installed(), version) {
		return fmt.Errorf("codexbin: 版本 %s 未安装", version)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.Active == version {
		return ErrActive
	}
	if err := os.RemoveAll(filepath.Join(m.root, version)); err != nil {
		return fmt.Errorf("codexbin: 删除版本 %s: %w", version, err)
	}
	return nil
}

// SetSource 记住下载源偏好。
func (m *Manager) SetSource(source string) error {
	if !validSource(source) {
		return fmt.Errorf("codexbin: 未知的下载源 %q", source)
	}
	m.mu.Lock()
	m.st.Source = source
	m.avail = nil
	m.availAt = time.Time{}
	m.mu.Unlock()
	return m.persist()
}

// Check 查询 registry 的最新版本与近期版本列表（带 5 分钟缓存）。
func (m *Manager) Check(ctx context.Context) (CheckResult, error) {
	m.mu.Lock()
	source := m.st.Source
	cached := append([]string(nil), m.avail...)
	at := m.availAt
	m.mu.Unlock()
	if len(cached) > 0 && time.Since(at) < 5*time.Minute {
		return CheckResult{Source: source, Latest: cached[0], Versions: cached}, nil
	}
	versions, latest, err := m.fetchVersions(ctx, source)
	if err != nil {
		return CheckResult{}, err
	}
	m.mu.Lock()
	m.avail = versions
	m.availAt = time.Now()
	m.st.Latest = latest
	m.st.LatestChecked = time.Now()
	m.mu.Unlock()
	_ = m.persist()
	return CheckResult{Source: source, Latest: latest, Versions: versions}, nil
}

// StartInstall 启动后台安装任务。
func (m *Manager) StartInstall(version, source string) error {
	version = trimVersion(version)
	if !validVersion(version) {
		return fmt.Errorf("codexbin: 非法的版本号 %q", version)
	}
	if source == "" {
		m.mu.Lock()
		source = m.st.Source
		m.mu.Unlock()
	}
	if !validSource(source) {
		return fmt.Errorf("codexbin: 未知的下载源 %q", source)
	}
	if hasVersion(m.Installed(), version) {
		return ErrInstalled
	}
	m.mu.Lock()
	if m.job != nil && !isFinal(m.job.Phase) {
		m.mu.Unlock()
		return ErrBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.job = &Job{
		Version:   version,
		Source:    source,
		Phase:     PhaseDownloading,
		StartedAt: time.Now(),
	}
	m.mu.Unlock()
	go m.run(ctx, version, source)
	return nil
}

func (m *Manager) run(ctx context.Context, version, source string) {
	m.mu.Lock()
	prevActive := m.st.Active
	m.mu.Unlock()
	err := m.install(ctx, version, source)
	m.mu.Lock()
	if m.job == nil {
		m.job = &Job{Version: version, Source: source}
	}
	m.job.FinishedAt = time.Now()
	m.cancel = nil
	if err != nil {
		if errors.Is(err, context.Canceled) {
			m.job.Phase = PhaseCancelled
			m.job.Error = "已取消"
		} else {
			m.job.Phase = PhaseError
			m.job.Error = err.Error()
		}
	} else {
		m.job.Phase = PhaseDone
		m.job.Downloaded = m.job.Total
		if prevActive == "" {
			m.st.Active = version
		}
	}
	m.mu.Unlock()
	if err == nil {
		_ = m.persist()
		m.mu.Lock()
		m.avail = nil
		m.mu.Unlock()
	}
}

func (m *Manager) setPhase(phase string) {
	m.mu.Lock()
	if m.job != nil {
		m.job.Phase = phase
	}
	m.mu.Unlock()
}

func (m *Manager) setProgress(total int64) {
	m.mu.Lock()
	if m.job != nil && total > 0 {
		m.job.Total = total
	}
	m.mu.Unlock()
}

func (m *Manager) addProgress(n int64) {
	m.mu.Lock()
	if m.job != nil {
		m.job.Downloaded += n
	}
	m.mu.Unlock()
}

func cloneJob(j *Job) *Job {
	if j == nil {
		return nil
	}
	cp := *j
	return &cp
}

func isFinal(phase string) bool {
	return phase == PhaseDone || phase == PhaseError || phase == PhaseCancelled
}

func hasVersion(list []Version, version string) bool {
	for _, v := range list {
		if v.Version == version {
			return true
		}
	}
	return false
}

func validSource(s string) bool {
	for _, v := range Sources {
		if v == s {
			return true
		}
	}
	return false
}

func trimVersion(v string) string {
	if len(v) > 1 && v[0] == 'v' {
		return v[1:]
	}
	return v
}

var proxySource func() string

// SetProxySource 注册面板设置里的代理来源。
func SetProxySource(fn func() string) { proxySource = fn }

func proxyForRequest(req *http.Request) (*url.URL, error) {
	if proxySource != nil {
		if p := strings.TrimSpace(proxySource()); p != "" {
			return netproxy.Func(p)(req)
		}
	}
	return http.ProxyFromEnvironment(req)
}

// Platform 返回 Codex npm 平台包后缀（linux-x64 / linux-arm64）。
func Platform() string {
	switch runtime.GOOS {
	case "linux":
		switch runtime.GOARCH {
		case "amd64":
			return "linux-x64"
		case "arm64":
			return "linux-arm64"
		}
	}
	return ""
}
