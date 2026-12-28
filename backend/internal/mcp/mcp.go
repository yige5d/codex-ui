// Package mcp 管理 Codex 原生 MCP server 配置（config.toml 的 [mcp_servers.<name>]）。
//
// 真源只有两份 Codex 配置：
//   - 用户级：$CODEX_HOME/config.toml（本项目里由 CODEXUI_CODEX_HOME 决定）
//   - 项目级：<工作区>/.codex/config.toml（跟随仓库，可入库共享）
//
// Codex 0.180 的 app-server 与 CLI 都原生读取 config.toml；本包只做面向界面的
// 读写、校验与探测，不碰网络。旧的 Claude 配置（<ClaudeHome>/.claude.json、
// <cwd>/.mcp.json 与本应用自己的 mcp-disabled.json）在首次访问时一次性导入，
// 旧文件不删除；导入记录写在 <DataDir>/mcp-migration.json，删掉迁移后的条目
// 不会再次自动导入。

package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"codexui/backend/internal/atomicfile"
)

// 作用域。与界面的「用户级 / 项目级」一一对应。
const (
	// ScopeUser 是 $CODEX_HOME/config.toml 里的 mcp_servers，对所有项目生效。
	ScopeUser = "user"
	// ScopeProject 是 <cwd>/.codex/config.toml 里的 mcp_servers，只对该工作区生效。
	ScopeProject = "project"
)

// 传输类型。Codex 只支持 stdio 与 streamable HTTP；旧配置里的 sse 在读取/校验时
// 归一到 http。
const (
	TypeStdio = "stdio"
	TypeSSE   = "sse"
	TypeHTTP  = "http"
)

var (
	// ErrInvalidName 表示 server 名不合法（它会成为配置里的 key 与工具名前缀）。
	ErrInvalidName = errors.New("非法的 MCP 服务名")
	// ErrInvalidSpec 表示配置内容不完整或字段非法。
	ErrInvalidSpec = errors.New("MCP 配置不完整")
	// ErrNotFound 表示该作用域下没有这个 server。
	ErrNotFound = errors.New("MCP 服务不存在")
	// ErrDisabled 表示服务处于停用状态（配置里 enabled = false）。
	ErrDisabled = errors.New("MCP 服务已停用")
	// ErrSymlink 表示目标文件或工作区内的某一层上级是符号链接。
	ErrSymlink = errors.New("配置路径经过符号链接，拒绝读写")
	// ErrBadScope 表示作用域不合法。
	ErrBadScope = errors.New("未知的作用域")
)

// maxConfig 是配置文件大小上限。别读进来一个 GB。
const maxConfig = 8 << 20

// OAuthConfig 是 Codex 原生 `[mcp_servers.<name>.oauth]` 客户端配置。
type OAuthConfig struct {
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	CallbackURL  string `json:"callback_url,omitempty"`
}

// Server 是界面上的一条 MCP 服务。
//
// 字段名与 Codex config.toml 的 mcp_servers 表一致（API JSON 用 snake_case）。
// Disabled/ConfigPath/Builtin 是展示信息，不直接写回配置文件。
type Server struct {
	Name              string            `json:"name"`
	Scope             string            `json:"scope"`
	Type              string            `json:"type"`
	Command           string            `json:"command,omitempty"`
	Args              []string          `json:"args,omitempty"`
	URL               string            `json:"url,omitempty"`
	Env               map[string]string `json:"env,omitempty"`
	Headers           map[string]string `json:"headers,omitempty"`
	EnvVars           []string          `json:"env_vars,omitempty"`
	Cwd               string            `json:"cwd,omitempty"`
	BearerTokenEnvVar string            `json:"bearer_token_env_var,omitempty"`
	EnvHTTPHeaders    map[string]string `json:"env_http_headers,omitempty"`
	EnabledTools      []string          `json:"enabled_tools,omitempty"`
	DisabledTools     []string          `json:"disabled_tools,omitempty"`
	StartupTimeoutSec *int              `json:"startup_timeout_sec,omitempty"`
	ToolTimeoutSec    *int              `json:"tool_timeout_sec,omitempty"`
	OAuth             *OAuthConfig      `json:"oauth,omitempty"`
	OAuthResource     string            `json:"oauth_resource,omitempty"`
	Disabled          bool              `json:"disabled"`
	ConfigPath        string            `json:"config_path"`
	// Builtin 表示这条服务由 codexui 自己注册、由启动流程维护。它不是配置文件里的
	// 字段，也不由本包判定：网关列出结果时打标，界面据此不给「删除」按钮。
	Builtin bool `json:"builtin,omitempty"`
	// Extra 保留配置表里本包不认识的字段（例如手写的 tools / experimental），
	// 编辑其它字段时不丢。不参与 JSON 输出。
	Extra map[string]any `json:"-"`
}

// Payload 是 GET /api/mcp 的返回。
type Payload struct {
	User    []Server `json:"user"`
	Project []Server `json:"project"`
	// ProjectRoot 是项目级配置所在的工作区；空表示没传或未授权。
	ProjectRoot string `json:"project_root"`
	// UserPath / ProjectPath 供界面显示「配置实际写在哪」。
	UserPath    string `json:"user_path"`
	ProjectPath string `json:"project_path"`
}

// ProbeResult 是探测结果。只报真拿到的数据，不猜。
type ProbeResult struct {
	OK            bool   `json:"ok"`
	LatencyMs     int64  `json:"latency_ms"`
	Error         string `json:"error,omitempty"`
	ServerName    string `json:"server_name,omitempty"`
	ServerVersion string `json:"server_version,omitempty"`
	Protocol      string `json:"protocol,omitempty"`
}

// Manager 指向 Codex 用户级配置、迁移状态与旧 Claude 配置文件。
type Manager struct {
	userConfig string
	// migrationFile 记录一次性迁移是否已完成（用户级 + 按工作区）。
	migrationFile string
	// legacyClaudeConfig / legacyDisabled 只在迁移时读取，旧文件不删除。
	legacyClaudeConfig string
	legacyDisabled     string
	// mu 串行化「读整份配置 → 改 → 写回」与迁移状态写入。
	mu sync.Mutex
}

// New 构造管理器。
//
// userConfig 是 <CodexHome>/config.toml；migrationFile 是应用状态文件
// （<DataDir>/mcp-migration.json）；legacyClaudeConfig 是旧
// <ClaudeHome>/.claude.json；legacyDisabled 是旧 <DataDir>/mcp-disabled.json
// （只读一次用于迁移）。
func New(userConfig, migrationFile, legacyClaudeConfig, legacyDisabled string) *Manager {
	return &Manager{
		userConfig:         userConfig,
		migrationFile:      migrationFile,
		legacyClaudeConfig: legacyClaudeConfig,
		legacyDisabled:     legacyDisabled,
	}
}

// UserPath 返回用户级配置文件路径，供界面显示。
func (m *Manager) UserPath() string { return m.userConfig }

// projectPath 返回工作区里的 Codex 项目配置。
func projectPath(cwd string) string { return filepath.Join(cwd, ".codex", "config.toml") }

// configFor 解析作用域 → 配置文件路径。
func (m *Manager) configFor(scope, cwd string) (string, error) {
	switch scope {
	case ScopeUser:
		return m.userConfig, nil
	case ScopeProject:
		if cwd == "" {
			return "", fmt.Errorf("%w: 缺少工作目录", ErrBadScope)
		}
		return projectPath(cwd), nil
	default:
		return "", fmt.Errorf("%w: %q", ErrBadScope, scope)
	}
}

// baseFor 返回「可以信任的起点」：用户级是 CodexHome，项目级是被授权的工作区。
func (m *Manager) baseFor(scope, cwd string) (string, error) {
	switch scope {
	case ScopeUser:
		return filepath.Dir(m.userConfig), nil
	case ScopeProject:
		return cwd, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrBadScope, scope)
	}
}

// nameRE 限制服务名：它会成为配置里的 key 与工具名前缀（mcp__<name>__<tool>）。
var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidName 报告服务名是否可以写进配置。
func ValidName(name string) bool { return nameRE.MatchString(name) }

// envKeyRE 限制环境变量名：写进子进程环境时等号与空白会被拆错。
var envKeyRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// headerKeyRE 是 HTTP field-name（RFC 7230 token 字符集）。
var headerKeyRE = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_` + "`" + `|~-]+$`)

// Normalize 校验并补全一条配置。旧 sse 归一成 http；标准输入输出必须有 command、
// 远程必须有 http(s) URL；高级字段（环境变量名、头名、超时、OAuth 回调）在这里校验。
func Normalize(s Server) (Server, error) {
	if !ValidName(s.Name) {
		return Server{}, ErrInvalidName
	}
	s.Type = strings.ToLower(strings.TrimSpace(s.Type))
	if s.Type == TypeSSE {
		s.Type = TypeHTTP
	}
	if s.Type == "" {
		s.Type = TypeStdio
	}
	switch s.Type {
	case TypeStdio:
		s.Command = strings.TrimSpace(s.Command)
		if s.Command == "" {
			return Server{}, fmt.Errorf("%w: stdio 需要 command", ErrInvalidSpec)
		}
		s.URL = ""
		s.Headers = nil
		s.Args = cleanList(s.Args)
	case TypeHTTP:
		s.URL = strings.TrimSpace(s.URL)
		if !strings.HasPrefix(s.URL, "http://") && !strings.HasPrefix(s.URL, "https://") {
			return Server{}, fmt.Errorf("%w: %s 需要 http(s) 地址", ErrInvalidSpec, s.Type)
		}
		s.Command = ""
		s.Args = nil
		s.Env = nil
	default:
		return Server{}, fmt.Errorf("%w: 未知类型 %q", ErrInvalidSpec, s.Type)
	}
	s.Cwd = strings.TrimSpace(s.Cwd)
	s.BearerTokenEnvVar = strings.TrimSpace(s.BearerTokenEnvVar)
	s.OAuthResource = strings.TrimSpace(s.OAuthResource)
	s.EnvVars = cleanList(s.EnvVars)
	s.EnabledTools = cleanList(s.EnabledTools)
	s.DisabledTools = cleanList(s.DisabledTools)
	for k := range s.Env {
		if !envKeyRE.MatchString(k) {
			return Server{}, fmt.Errorf("%w: 非法环境变量名 %q", ErrInvalidSpec, k)
		}
	}
	for _, name := range s.EnvVars {
		if !envKeyRE.MatchString(name) {
			return Server{}, fmt.Errorf("%w: 非法环境变量名 %q", ErrInvalidSpec, name)
		}
	}
	if s.BearerTokenEnvVar != "" && !envKeyRE.MatchString(s.BearerTokenEnvVar) {
		return Server{}, fmt.Errorf("%w: 非法环境变量名 %q", ErrInvalidSpec, s.BearerTokenEnvVar)
	}
	for k := range s.Headers {
		if !headerKeyRE.MatchString(k) {
			return Server{}, fmt.Errorf("%w: 非法请求头名 %q", ErrInvalidSpec, k)
		}
	}
	for k, v := range s.EnvHTTPHeaders {
		if !headerKeyRE.MatchString(k) {
			return Server{}, fmt.Errorf("%w: 非法请求头名 %q", ErrInvalidSpec, k)
		}
		if !envKeyRE.MatchString(v) {
			return Server{}, fmt.Errorf("%w: 非法环境变量名 %q", ErrInvalidSpec, v)
		}
	}
	for _, spec := range []struct {
		name string
		ptr  *int
	}{
		{"startup_timeout_sec", s.StartupTimeoutSec},
		{"tool_timeout_sec", s.ToolTimeoutSec},
	} {
		if spec.ptr != nil {
			if *spec.ptr < 0 {
				return Server{}, fmt.Errorf("%w: %s 不能为负数", ErrInvalidSpec, spec.name)
			}
			v := *spec.ptr
			if spec.name == "startup_timeout_sec" {
				s.StartupTimeoutSec = &v
			} else {
				s.ToolTimeoutSec = &v
			}
		}
	}
	if s.OAuth != nil {
		o := &OAuthConfig{
			ClientID:     strings.TrimSpace(s.OAuth.ClientID),
			ClientSecret: strings.TrimSpace(s.OAuth.ClientSecret),
			CallbackURL:  strings.TrimSpace(s.OAuth.CallbackURL),
		}
		if o.CallbackURL != "" &&
			!strings.HasPrefix(o.CallbackURL, "http://") && !strings.HasPrefix(o.CallbackURL, "https://") {
			return Server{}, fmt.Errorf("%w: oauth.callback_url 需要 http(s) 地址", ErrInvalidSpec)
		}
		if o.ClientID == "" && o.ClientSecret == "" && o.CallbackURL == "" {
			s.OAuth = nil
		} else {
			s.OAuth = o
		}
	}
	return s, nil
}

// cleanList 去掉字符串列表里的首尾空白与空项；顺序保持原样。
func cleanList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Spec 返回这条服务的 JSON 形式（聊天模式内联 `--mcp-config` 用）。
func (s Server) Spec() (json.RawMessage, error) {
	return s.marshalSpec()
}

// InlineConfig 把 user 级配置里指定的几条服务编成内联 JSON：
// `{"mcpServers":{...}}`。只认用户级，找不到的服务忽略。
func InlineConfig(servers []Server, names ...string) (string, error) {
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	raw := map[string]json.RawMessage{}
	for _, srv := range servers {
		if srv.Scope != ScopeUser || !want[srv.Name] {
			continue
		}
		spec, err := srv.marshalSpec()
		if err != nil {
			return "", err
		}
		raw[srv.Name] = spec
	}
	if len(raw) == 0 {
		return "", nil
	}
	b, err := json.Marshal(map[string]map[string]json.RawMessage{"mcpServers": raw})
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// marshalSpec 按聊天模式/旧内联 JSON 认得的形状序列化。
func (s Server) marshalSpec() (json.RawMessage, error) {
	out := map[string]any{}
	if s.Type != "" && s.Type != TypeStdio {
		out["type"] = s.Type
	}
	if s.Command != "" {
		out["command"] = s.Command
	}
	if len(s.Args) > 0 {
		out["args"] = s.Args
	}
	if s.URL != "" {
		out["url"] = s.URL
	}
	if len(s.Env) > 0 {
		out["env"] = s.Env
	}
	if len(s.Headers) > 0 {
		out["headers"] = s.Headers
	}
	if len(s.EnvVars) > 0 {
		out["env_vars"] = s.EnvVars
	}
	if s.Cwd != "" {
		out["cwd"] = s.Cwd
	}
	if s.BearerTokenEnvVar != "" {
		out["bearer_token_env_var"] = s.BearerTokenEnvVar
	}
	if len(s.EnvHTTPHeaders) > 0 {
		out["env_http_headers"] = s.EnvHTTPHeaders
	}
	if len(s.EnabledTools) > 0 {
		out["enabled_tools"] = s.EnabledTools
	}
	if len(s.DisabledTools) > 0 {
		out["disabled_tools"] = s.DisabledTools
	}
	if s.StartupTimeoutSec != nil {
		out["startup_timeout_sec"] = *s.StartupTimeoutSec
	}
	if s.ToolTimeoutSec != nil {
		out["tool_timeout_sec"] = *s.ToolTimeoutSec
	}
	if s.OAuth != nil {
		out["oauth"] = s.OAuth
	}
	if s.OAuthResource != "" {
		out["oauth_resource"] = s.OAuthResource
	}
	return json.Marshal(out)
}

// ensureWritable 从 base 起逐层拒绝符号链接，并保证目标父目录存在。
func ensureWritable(base, target string) error {
	if base == "" {
		base = filepath.Dir(target)
	}
	clean := filepath.Clean(target)
	rel, err := filepath.Rel(filepath.Clean(base), clean)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: 目标不在受管目录内", ErrSymlink)
	}
	if rel == "." {
		return nil
	}
	// 顺序很重要：**先走软链检查、再建目录**，避免在拒绝之前跟随软链在受管范围外建目录。
	cur := filepath.Clean(base)
	missing := false
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			missing = true
			break
		}
		if err != nil {
			return fmt.Errorf("mcp: 检查路径: %w", err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return ErrSymlink
		}
	}
	if missing {
		if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
			return fmt.Errorf("mcp: 建目录: %w", err)
		}
	}
	return nil
}

// ensureReadable 与 ensureWritable 同样逐层拒绝符号链接，但不创建任何目录。
// 读取项目配置时要避免「看一眼列表就把 .codex 建出来」。
func ensureReadable(base, target string) error {
	if base == "" {
		base = filepath.Dir(target)
	}
	clean := filepath.Clean(target)
	rel, err := filepath.Rel(filepath.Clean(base), clean)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: 目标不在受管目录内", ErrSymlink)
	}
	if rel == "." {
		return nil
	}
	cur := filepath.Clean(base)
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("mcp: 检查路径: %w", err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return ErrSymlink
		}
	}
	if fi, err := os.Lstat(clean); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("mcp: %s 不是普通文件", clean)
	}
	return nil
}

// writeTOMLDoc 把文档里的 mcp_servers 写回文件，只替换 mcp_servers 区间。
func (m *Manager) writeTOMLDoc(scope, cwd string, doc *tomlMCPDoc) error {
	path, err := m.configFor(scope, cwd)
	if err != nil {
		return err
	}
	base, err := m.baseFor(scope, cwd)
	if err != nil {
		return err
	}
	if err := ensureWritable(base, path); err != nil {
		return err
	}
	// 用户级配置里常有密钥，固定 0600；项目级是仓库文件（可能入库），沿用现有权限
	// 或 0644。
	opts := atomicfile.Options{Prefix: ".mcp-"}
	if scope == ScopeUser {
		opts.Perm = 0o600
	} else {
		opts.KeepPerm = true
		opts.Perm = 0o644
	}
	out := spliceMCPBlock(doc.content, doc.spans, doc.servers)
	if err := atomicfile.Write(path, out, opts); err != nil {
		return fmt.Errorf("mcp: %w", err)
	}
	doc.content = out
	doc.spans = nil
	return nil
}

// readScope 读出某个作用域下所有 server（含停用的，通过 Server.Disabled 标记）。
func (m *Manager) readScope(scope, cwd string) (map[string]Server, error) {
	path, err := m.configFor(scope, cwd)
	if err != nil {
		return nil, err
	}
	base, err := m.baseFor(scope, cwd)
	if err != nil {
		return nil, err
	}
	doc, err := loadTOMLDoc(path, base)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Server, len(doc.servers))
	for name, entry := range doc.servers {
		srv, err := parseTOMLServer(name, scope, path, entry)
		if err != nil {
			return nil, err
		}
		out[name] = srv
	}
	return out, nil
}

// update 在指定作用域里改写 mcp_servers（调用方持锁；mutate 拿到当前通用 map）。
func (m *Manager) update(scope, cwd string, mutate func(map[string]map[string]any) error) error {
	path, err := m.configFor(scope, cwd)
	if err != nil {
		return err
	}
	base, err := m.baseFor(scope, cwd)
	if err != nil {
		return err
	}
	doc, err := loadTOMLDoc(path, base)
	if err != nil {
		return err
	}
	if err := mutate(doc.servers); err != nil {
		return err
	}
	return m.writeTOMLDoc(scope, cwd, doc)
}

// List 列出用户级与项目级的服务（含 enabled=false 的停用项）。
func (m *Manager) List(cwd string) (Payload, error) {
	out := Payload{User: []Server{}, Project: []Server{}, UserPath: m.userConfig}
	if err := m.ensureUserMigrated(); err != nil {
		return out, err
	}
	if cwd != "" {
		if err := m.EnsureProject(cwd); err != nil {
			return out, err
		}
	}
	user, err := m.readScope(ScopeUser, "")
	if err != nil {
		return out, err
	}
	out.User = sortedServers(user)
	if cwd != "" {
		out.ProjectRoot = cwd
		out.ProjectPath = projectPath(cwd)
		project, err := m.readScope(ScopeProject, cwd)
		if err != nil {
			return out, err
		}
		out.Project = sortedServers(project)
	}
	return out, nil
}

// Find 按作用域 + 名字取一条服务（含停用中的）。
func (m *Manager) Find(cwd, scope, name string) (Server, error) {
	if !ValidName(name) {
		return Server{}, ErrInvalidName
	}
	switch scope {
	case ScopeUser:
		if err := m.ensureUserMigrated(); err != nil {
			return Server{}, err
		}
	case ScopeProject:
		if err := m.EnsureProject(cwd); err != nil {
			return Server{}, err
		}
	default:
		return Server{}, fmt.Errorf("%w: %q", ErrBadScope, scope)
	}
	servers, err := m.readScope(scope, cwd)
	if err != nil {
		return Server{}, err
	}
	if srv, ok := servers[name]; ok {
		return srv, nil
	}
	return Server{}, ErrNotFound
}

// Save 新增或覆盖一条服务。停用状态按输入里的 Disabled 写 enabled=false 或清除；
// 已有表里不认识的字段会保留。
func (m *Manager) Save(cwd string, in Server) (Server, error) {
	srv, err := Normalize(in)
	if err != nil {
		return Server{}, err
	}
	switch srv.Scope {
	case ScopeUser, ScopeProject:
	default:
		return Server{}, fmt.Errorf("%w: %q", ErrBadScope, srv.Scope)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if srv.Scope == ScopeUser {
		if err := m.ensureUserMigratedLocked(); err != nil {
			return Server{}, err
		}
	} else {
		if err := m.ensureProjectMigratedLocked(cwd); err != nil {
			return Server{}, err
		}
	}
	path, err := m.configFor(srv.Scope, cwd)
	if err != nil {
		return Server{}, err
	}
	base, err := m.baseFor(srv.Scope, cwd)
	if err != nil {
		return Server{}, err
	}
	doc, err := loadTOMLDoc(path, base)
	if err != nil {
		return Server{}, err
	}
	doc.servers[srv.Name] = applyServerToMap(doc.servers[srv.Name], srv)
	if err := m.writeTOMLDoc(srv.Scope, cwd, doc); err != nil {
		return Server{}, err
	}
	srv.ConfigPath = path
	return srv, nil
}

// Delete 从配置里删掉一条服务。
func (m *Manager) Delete(cwd, scope, name string) error {
	if !ValidName(name) {
		return ErrInvalidName
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if scope == ScopeUser {
		if err := m.ensureUserMigratedLocked(); err != nil {
			return err
		}
	} else if scope == ScopeProject {
		if err := m.ensureProjectMigratedLocked(cwd); err != nil {
			return err
		}
	} else {
		return fmt.Errorf("%w: %q", ErrBadScope, scope)
	}
	path, err := m.configFor(scope, cwd)
	if err != nil {
		return err
	}
	base, err := m.baseFor(scope, cwd)
	if err != nil {
		return err
	}
	doc, err := loadTOMLDoc(path, base)
	if err != nil {
		return err
	}
	if _, ok := doc.servers[name]; !ok {
		return ErrNotFound
	}
	delete(doc.servers, name)
	return m.writeTOMLDoc(scope, cwd, doc)
}

// SetEnabled 停用 / 启用一条服务（Codex 原生 enabled 字段）。
func (m *Manager) SetEnabled(cwd, scope, name string, enabled bool) error {
	if !ValidName(name) {
		return ErrInvalidName
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if scope == ScopeUser {
		if err := m.ensureUserMigratedLocked(); err != nil {
			return err
		}
	} else if scope == ScopeProject {
		if err := m.ensureProjectMigratedLocked(cwd); err != nil {
			return err
		}
	} else {
		return fmt.Errorf("%w: %q", ErrBadScope, scope)
	}
	path, err := m.configFor(scope, cwd)
	if err != nil {
		return err
	}
	base, err := m.baseFor(scope, cwd)
	if err != nil {
		return err
	}
	doc, err := loadTOMLDoc(path, base)
	if err != nil {
		return err
	}
	entry, ok := doc.servers[name]
	if !ok {
		return ErrNotFound
	}
	if enabled {
		delete(entry, "enabled")
	} else {
		entry["enabled"] = false
	}
	doc.servers[name] = entry
	return m.writeTOMLDoc(scope, cwd, doc)
}

// EnsureProject 触发某个工作区的一次性项目级旧配置导入。
//
// 除了 MCP 面板访问，装配层还会在会话创建/恢复前调用它：用户可能从来不打开
// MCP 设置页，但工作区里已有的 .mcp.json 仍应在首次会话前迁进
// .codex/config.toml。失败对调用方是非致命的。
func (m *Manager) EnsureProject(cwd string) error {
	if strings.TrimSpace(cwd) == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ensureProjectMigratedLocked(cwd)
}

// ---- 旧 Claude 配置一次性迁移 ----

type migrationState struct {
	User     bool            `json:"user_imported"`
	Projects map[string]bool `json:"projects,omitempty"`
}

func (m *Manager) readMigrationState() (migrationState, error) {
	var st migrationState
	if m.migrationFile == "" {
		return st, nil
	}
	b, err := os.ReadFile(m.migrationFile)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("mcp: 读取迁移状态: %w", err)
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return st, nil
	}
	if err := json.Unmarshal(b, &st); err != nil {
		// 状态文件坏了不能让设置页打不开；当作没迁移过，原有 Codex 条目仍优先。
		return migrationState{}, nil
	}
	if st.Projects == nil {
		st.Projects = map[string]bool{}
	}
	return st, nil
}

func (m *Manager) writeMigrationState(st migrationState) error {
	if m.migrationFile == "" {
		return nil
	}
	if err := ensureWritable(filepath.Dir(m.migrationFile), m.migrationFile); err != nil {
		return err
	}
	if err := atomicfile.WriteJSON(m.migrationFile, st, atomicfile.Options{
		Perm:   0o600,
		Prefix: ".mcp-",
	}); err != nil {
		return fmt.Errorf("mcp: %w", err)
	}
	return nil
}

func (m *Manager) ensureUserMigrated() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ensureUserMigratedLocked()
}

func (m *Manager) ensureUserMigratedLocked() error {
	if m.userConfig == "" {
		return nil
	}
	st, err := m.readMigrationState()
	if err != nil {
		return err
	}
	if st.User {
		return nil
	}
	candidates := map[string]Server{}
	if m.legacyClaudeConfig != "" {
		for name, raw := range readLegacyClaudeServers(m.legacyClaudeConfig, filepath.Dir(m.legacyClaudeConfig)) {
			if !ValidName(name) {
				continue
			}
			srv, err := parseLegacyServer(name, ScopeUser, "", raw)
			if err != nil {
				continue
			}
			candidates[name] = srv
		}
	}
	for _, e := range m.readLegacyStash() {
		if e.Scope != ScopeUser || !ValidName(e.Name) {
			continue
		}
		if _, exists := candidates[e.Name]; exists {
			continue
		}
		srv, err := parseLegacyServer(e.Name, ScopeUser, "", e.Spec)
		if err != nil {
			continue
		}
		srv.Disabled = true
		candidates[e.Name] = srv
	}
	imported, err := m.importCandidates(ScopeUser, "", candidates)
	if err != nil {
		return err
	}
	_ = imported
	st.User = true
	return m.writeMigrationState(st)
}

func (m *Manager) ensureProjectMigratedLocked(cwd string) error {
	if strings.TrimSpace(cwd) == "" {
		return nil
	}
	key := filepath.Clean(cwd)
	st, err := m.readMigrationState()
	if err != nil {
		return err
	}
	if st.Projects[key] {
		return nil
	}
	candidates := map[string]Server{}
	for name, raw := range readLegacyClaudeServers(filepath.Join(cwd, ".mcp.json"), cwd) {
		if !ValidName(name) {
			continue
		}
		srv, err := parseLegacyServer(name, ScopeProject, "", raw)
		if err != nil {
			continue
		}
		candidates[name] = srv
	}
	for _, e := range m.readLegacyStash() {
		if e.Scope != ScopeProject || !ValidName(e.Name) {
			continue
		}
		if e.Cwd != "" && filepath.Clean(e.Cwd) != key {
			continue
		}
		if _, exists := candidates[e.Name]; exists {
			continue
		}
		srv, err := parseLegacyServer(e.Name, ScopeProject, "", e.Spec)
		if err != nil {
			continue
		}
		srv.Disabled = true
		candidates[e.Name] = srv
	}
	if _, err := m.importCandidates(ScopeProject, cwd, candidates); err != nil {
		return err
	}
	if st.Projects == nil {
		st.Projects = map[string]bool{}
	}
	st.Projects[key] = true
	return m.writeMigrationState(st)
}

// importCandidates 把旧配置条目写进 Codex 配置；Codex 里已有的同名条目优先。
func (m *Manager) importCandidates(scope, cwd string, candidates map[string]Server) (int, error) {
	if len(candidates) == 0 {
		return 0, nil
	}
	path, err := m.configFor(scope, cwd)
	if err != nil {
		return 0, err
	}
	base, err := m.baseFor(scope, cwd)
	if err != nil {
		return 0, err
	}
	doc, err := loadTOMLDoc(path, base)
	if err != nil {
		return 0, err
	}
	names := make([]string, 0, len(candidates))
	for name := range candidates {
		names = append(names, name)
	}
	sort.Strings(names)
	imported := 0
	for _, name := range names {
		if _, exists := doc.servers[name]; exists {
			continue
		}
		srv := candidates[name]
		doc.servers[name] = applyServerToMap(nil, srv)
		imported++
	}
	if imported == 0 {
		return 0, nil
	}
	if err := m.writeTOMLDoc(scope, cwd, doc); err != nil {
		return 0, err
	}
	return imported, nil
}

// readLegacyClaudeServers 读取旧 Claude JSON 的 mcpServers；缺失/损坏/软链都按空处理
// （迁移是尽力而为，不能因为旧文件坏掉把 MCP 页面整个打不开）。
func readLegacyClaudeServers(path, base string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	if path == "" {
		return out
	}
	if err := ensureReadable(base, path); err != nil {
		return out
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) > maxConfig || len(strings.TrimSpace(string(b))) == 0 {
		return out
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		return out
	}
	raw, ok := top["mcpServers"]
	if !ok {
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]json.RawMessage{}
	}
	return out
}

func parseLegacyServer(name, scope, path string, raw json.RawMessage) (Server, error) {
	var spec struct {
		Type      string            `json:"type"`
		Transport string            `json:"transport"`
		Command   string            `json:"command"`
		Args      []string          `json:"args"`
		URL       string            `json:"url"`
		Env       map[string]string `json:"env"`
		Headers   map[string]string `json:"headers"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		return Server{}, fmt.Errorf("mcp: 解析旧配置: %w", err)
	}
	typ := strings.ToLower(strings.TrimSpace(spec.Type))
	if typ == "" {
		typ = strings.ToLower(strings.TrimSpace(spec.Transport))
	}
	if typ == "" {
		if spec.URL != "" {
			typ = TypeHTTP
		} else {
			typ = TypeStdio
		}
	}
	if typ == TypeSSE {
		typ = TypeHTTP
	}
	srv, err := Normalize(Server{
		Name:       name,
		Scope:      scope,
		Type:       typ,
		Command:    spec.Command,
		Args:       spec.Args,
		URL:        spec.URL,
		Env:        spec.Env,
		Headers:    spec.Headers,
		ConfigPath: path,
	})
	if err != nil {
		return Server{}, err
	}
	return srv, nil
}

// 旧的停用暂存结构只保留读取用途。
type legacyStashEntry struct {
	Scope string          `json:"scope"`
	Cwd   string          `json:"cwd,omitempty"`
	Name  string          `json:"name"`
	Spec  json.RawMessage `json:"spec"`
}

type legacyStashFile struct {
	Servers []legacyStashEntry `json:"servers"`
}

// readLegacyStash 读取旧 mcp-disabled.json（只读；迁移后不再写入或删除它）。
func (m *Manager) readLegacyStash() []legacyStashEntry {
	if m.legacyDisabled == "" {
		return nil
	}
	b, err := os.ReadFile(m.legacyDisabled)
	if err != nil || len(b) > maxConfig || len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	var sf legacyStashFile
	if err := json.Unmarshal(b, &sf); err != nil {
		return nil
	}
	return sf.Servers
}

// sortedServers 把 map 转成按名字排序的切片。
func sortedServers(in map[string]Server) []Server {
	out := make([]Server, 0, len(in))
	for _, v := range in {
		out = append(out, v)
	}
	sortServers(out)
	return out
}

func sortServers(s []Server) {
	sort.Slice(s, func(i, j int) bool { return s[i].Name < s[j].Name })
}
