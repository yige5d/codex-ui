package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"codexui/backend/internal/codex"
)

// Codex 原生插件管理接口。
//
// 三个结构约束：
//  1. 只调用共享 codex.Service（app-server JSON-RPC），不启 `codex plugin` 子进程；
//  2. 所有写操作串行进入单槽后台任务，返回 job 让前端轮询，避免长 Git 操作
//     撞上 HTTP 超时，也避免并发读改写 Codex 的配置与插件缓存；
//  3. 失败文案按操作翻译成人话，原始 RPC 错误只记服务日志，不直接糊到界面。

const (
	pluginJobRunning = "running"
	pluginJobDone    = "done"
	pluginJobError   = "error"
)

// 变量而非常量：单测可以缩短它验证任务超时路径。
var pluginJobTimeout = 5 * time.Minute

var errPluginBusy = errors.New("已有插件任务在进行，等它结束再试")

// pluginUserError 是可直接展示给用户的插件操作错误（例如找不到可分享的本地路径）。
// 原始 Codex RPC 错误仍然只进日志，避免把内部细节糊到界面。
type pluginUserError struct {
	msg string
}

func (e *pluginUserError) Error() string { return e.msg }

var pluginURLCredentialsRE = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/@\s]+@`)

// redactPluginDiagnostics 去掉 URL 中的 userinfo，避免来源凭据进日志或任务展示。
func redactPluginDiagnostics(s string) string {
	return pluginURLCredentialsRE.ReplaceAllString(s, "${1}***@")
}

// pluginJobView 是插件后台任务的公开状态。
type pluginJobView struct {
	ID                    string               `json:"id"`
	Kind                  string               `json:"kind"`
	Target                string               `json:"target,omitempty"`
	Phase                 string               `json:"phase"`
	Message               string               `json:"message,omitempty"`
	Warning               string               `json:"warning,omitempty"`
	Error                 string               `json:"error,omitempty"`
	AuthPolicy            string               `json:"auth_policy,omitempty"`
	AppsNeedingAuth       []codexPluginAppView `json:"apps_needing_auth,omitempty"`
	MarketplaceName       string               `json:"marketplace_name,omitempty"`
	ShareURL              string               `json:"share_url,omitempty"`
	RemotePluginID        string               `json:"remote_plugin_id,omitempty"`
	CanPublishToWorkspace *bool                `json:"can_publish_to_workspace,omitempty"`
	StartedAt             time.Time            `json:"started_at"`
	FinishedAt            *time.Time           `json:"finished_at,omitempty"`
}

type pluginJobResult struct {
	Message               string
	Warning               string
	AuthPolicy            string
	AppsNeedingAuth       []codexPluginAppView
	MarketplaceName       string
	ShareURL              string
	RemotePluginID        string
	CanPublishToWorkspace *bool
}

func (s *Server) pluginUnavailable(w http.ResponseWriter) bool {
	if s.d.Codex == nil {
		writeErr(w, "Codex 服务未装配", http.StatusServiceUnavailable)
		return true
	}
	return false
}

func pluginUnsupported(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "method not found") ||
		strings.Contains(low, "unsupported request method") ||
		strings.Contains(low, "unknown method") ||
		strings.Contains(low, "-32601")
}

// pluginErrorMessage 返回界面可读的错误与 HTTP 状态。
func pluginErrorMessage(err error, fallback string) (string, int) {
	var userErr *pluginUserError
	if errors.As(err, &userErr) {
		return userErr.msg, http.StatusBadRequest
	}
	if pluginUnsupported(err) {
		return "当前 Codex 版本不支持插件管理，请在部署页升级 Codex", http.StatusNotImplemented
	}
	if pluginAuthRequired(err) {
		return "需要先登录 ChatGPT 官方账号（设置 → 模型）", http.StatusForbidden
	}
	if strings.Contains(strings.ToLower(err.Error()), "plugin sharing is disabled") {
		return "当前 Codex 未启用插件分享（请升级或在配置中启用 plugin_sharing）", http.StatusNotImplemented
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "操作超时，请稍后重试", http.StatusGatewayTimeout
	}
	return fallback, http.StatusBadGateway
}

func pluginJobErrorMessage(err error) string {
	msg, _ := pluginErrorMessage(err, "插件操作失败，请检查来源、网络或 Codex 配置后重试")
	return msg
}

func (s *Server) writePluginReadError(w http.ResponseWriter, err error, fallback string) {
	s.log.Printf("%s: %v", fallback, err)
	msg, status := pluginErrorMessage(err, fallback)
	writeErr(w, msg, status)
}

// handleCodexPlugins 返回市场目录 + 已安装插件 + 当前任务状态。
// 手动刷新用 ?refresh=1，让 Codex 重新拉取远程目录；cwd 用于发现当前工作区的仓库市场。
func (s *Server) handleCodexPlugins(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	force := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	var cwds []string
	if cwd := strings.TrimSpace(r.URL.Query().Get("cwd")); cwd != "" {
		real, err := s.authorizedCwd(cwd)
		if err != nil {
			s.writeCwdError(w, err)
			return
		}
		cwds = []string{real}
	}

	type rpcResult struct {
		raw json.RawMessage
		err error
	}
	listCh := make(chan rpcResult, 1)
	installedCh := make(chan rpcResult, 1)
	sharedCh := make(chan rpcResult, 1)
	userCh := make(chan rpcResult, 1)
	go func() {
		raw, err := s.d.Codex.PluginListWithOptions(ctx, codex.PluginListOptions{ForceRefetch: force, Cwds: cwds})
		listCh <- rpcResult{raw: raw, err: err}
	}()
	go func() {
		raw, err := s.d.Codex.PluginInstalledWithCwds(ctx, cwds)
		installedCh <- rpcResult{raw: raw, err: err}
	}()
	go func() {
		raw, err := s.d.Codex.PluginListWithOptions(ctx, codex.PluginListOptions{
			ForceRefetch:     force,
			MarketplaceKinds: []string{"shared-with-me"},
		})
		sharedCh <- rpcResult{raw: raw, err: err}
	}()
	// 带 cwds 的 plugin/list 会同时返回用户级与工作区市场；再查一次不带 cwds 的
	// 用户级列表，用于区分「用户级注册但路径在仓库内」与真正的工作区市场。
	if len(cwds) > 0 {
		go func() {
			raw, err := s.d.Codex.PluginListWithOptions(ctx, codex.PluginListOptions{})
			userCh <- rpcResult{raw: raw, err: err}
		}()
	} else {
		userCh <- rpcResult{}
	}
	listRes := <-listCh
	installedRes := <-installedCh
	sharedRes := <-sharedCh
	userRes := <-userCh

	var listPayload, installedPayload, sharedPayload codexPluginsPayload
	var listErr, installedErr error
	authRequired := false
	if listRes.err != nil {
		listErr = listRes.err
	} else {
		listPayload, listErr = parseCodexPluginList(listRes.raw)
	}
	if installedRes.err != nil {
		installedErr = installedRes.err
	} else {
		installedPayload, installedErr = parseCodexPluginInstalled(installedRes.raw)
	}
	if listErr != nil && pluginAuthRequired(listErr) {
		authRequired = true
	}
	if installedErr != nil && pluginAuthRequired(installedErr) {
		authRequired = true
	}
	if sharedRes.err != nil {
		if pluginAuthRequired(sharedRes.err) {
			authRequired = true
		} else if !pluginUnsupported(sharedRes.err) {
			s.log.Printf("读取共享插件目录失败: %s", redactPluginDiagnostics(sharedRes.err.Error()))
		}
	} else {
		var err error
		sharedPayload, err = parseCodexPluginList(sharedRes.raw)
		if err != nil {
			s.log.Printf("解析共享插件目录失败: %v", err)
		}
	}
	if listErr != nil && installedErr != nil {
		if pluginAuthRequired(listErr) && pluginAuthRequired(installedErr) {
			writeJSON(w, codexPluginsPayload{
				Marketplaces:          []codexPluginMarketplaceView{},
				Installed:             []codexPluginView{},
				MarketplaceLoadErrors: []codexMarketplaceLoadError{},
				FeaturedPluginIDs:     []string{},
				AuthRequired:          true,
				Job:                   s.pluginJobSnapshot(),
			})
			return
		}
		preferred := listErr
		if pluginUnsupported(installedErr) {
			preferred = installedErr
		}
		s.writePluginReadError(w, preferred, "读取 Codex 插件列表失败，请稍后重试")
		return
	}

	userMarketPaths := map[string]bool{}
	if len(cwds) > 0 {
		if userRes.err == nil {
			if parsed, err := parseCodexPluginList(userRes.raw); err == nil {
				userMarketPaths = marketplacePathSet(parsed.Marketplaces)
			} else {
				s.log.Printf("解析用户级插件市场列表失败，工作区来源退回路径判定: %v", err)
			}
		} else if !pluginAuthRequired(userRes.err) && !pluginUnsupported(userRes.err) {
			s.log.Printf("读取用户级插件市场列表失败，工作区来源退回路径判定: %v", userRes.err)
		}
	}

	payload := codexPluginsPayload{
		Marketplaces:          []codexPluginMarketplaceView{},
		Installed:             []codexPluginView{},
		MarketplaceLoadErrors: []codexMarketplaceLoadError{},
		FeaturedPluginIDs:     []string{},
		AuthRequired:          authRequired,
		Job:                   s.pluginJobSnapshot(),
	}
	if listErr == nil {
		payload.Marketplaces = tagPluginMarketplaceOrigins(listPayload.Marketplaces, cwds, "user", userMarketPaths)
		payload.MarketplaceLoadErrors = listPayload.MarketplaceLoadErrors
		payload.FeaturedPluginIDs = listPayload.FeaturedPluginIDs
	} else {
		s.log.Printf("读取 Codex 插件市场列表失败，退回已安装视图: %v", listErr)
		payload.Marketplaces = tagPluginMarketplaceOrigins(installedPayload.Marketplaces, cwds, "user", userMarketPaths)
		payload.MarketplaceLoadErrors = installedPayload.MarketplaceLoadErrors
	}
	if sharedRes.err == nil {
		seen := make(map[string]bool, len(payload.Marketplaces))
		for _, m := range payload.Marketplaces {
			seen[m.Name] = true
		}
		for _, m := range tagPluginMarketplaceOrigins(sharedPayload.Marketplaces, nil, "shared", nil) {
			if !seen[m.Name] {
				seen[m.Name] = true
				payload.Marketplaces = append(payload.Marketplaces, m)
			}
		}
		payload.MarketplaceLoadErrors = append(payload.MarketplaceLoadErrors, sharedPayload.MarketplaceLoadErrors...)
	}
	seenInstalled := map[string]bool{}
	if installedErr == nil {
		for _, p := range installedPayload.Installed {
			if p.ID == "" || seenInstalled[p.ID] {
				continue
			}
			seenInstalled[p.ID] = true
			payload.Installed = append(payload.Installed, p)
		}
	}
	for _, p := range installedFromMarketplaces(payload.Marketplaces) {
		if p.ID == "" || seenInstalled[p.ID] {
			continue
		}
		seenInstalled[p.ID] = true
		payload.Installed = append(payload.Installed, p)
	}
	writeJSON(w, payload)
}

// tagPluginMarketplaceOrigins 标出市场来源：工作区仓库市场、共享给我或用户级配置。
// userMarketPaths 是不带 cwds 查到的用户级市场路径集合；用户级注册在仓库内的
// 本地市场仍归 user，不能被路径前缀误判成 workspace。
func tagPluginMarketplaceOrigins(markets []codexPluginMarketplaceView, cwds []string, base string, userMarketPaths map[string]bool) []codexPluginMarketplaceView {
	out := make([]codexPluginMarketplaceView, len(markets))
	for i, m := range markets {
		origin := base
		if base == "user" && pathWithinAnyCwd(m.Path, cwds) && !userMarketPaths[marketplacePathKey(m.Path)] {
			origin = "workspace"
		}
		m.Origin = origin
		out[i] = m
	}
	return out
}

func marketplacePathSet(markets []codexPluginMarketplaceView) map[string]bool {
	out := make(map[string]bool, len(markets))
	for _, m := range markets {
		if key := marketplacePathKey(m.Path); key != "" {
			out[key] = true
		}
	}
	return out
}

func marketplacePathKey(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	return resolvePathBestEffort(filepath.Clean(path))
}

func pathWithinAnyCwd(path string, cwds []string) bool {
	path = strings.TrimSpace(path)
	if path == "" || len(cwds) == 0 {
		return false
	}
	path = resolvePathBestEffort(path)
	for _, cwd := range cwds {
		cwd = strings.TrimSpace(cwd)
		if cwd == "" {
			continue
		}
		root := resolvePathBestEffort(cwd)
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return true
		}
	}
	return false
}

// resolvePathBestEffort 解析符号链接后的真实路径；市场声明文件通常还不存在，
// 所以从最深的已存在祖先开始解析，再把剩余部分拼回去。避免词法前缀把
// 工作区内的软链指向工作区外时误判成工作区市场（或反向误判）。
func resolvePathBestEffort(p string) string {
	clean := filepath.Clean(p)
	if real, err := filepath.EvalSymlinks(clean); err == nil {
		return real
	}
	tail := []string{}
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(append([]string{real}, tail...)...)
		}
	}
	return clean
}

func installedFromMarketplaces(marketplaces []codexPluginMarketplaceView) []codexPluginView {
	out := make([]codexPluginView, 0)
	seen := map[string]bool{}
	for _, m := range marketplaces {
		for _, p := range m.Plugins {
			if !p.Installed || seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			out = append(out, p)
		}
	}
	return out
}

// handleCodexPluginDetail 读取单个插件详情。
func (s *Server) handleCodexPluginDetail(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	q := r.URL.Query()
	pluginName := strings.TrimSpace(q.Get("plugin"))
	marketplacePath := strings.TrimSpace(q.Get("marketplace_path"))
	remoteMarketplaceName := strings.TrimSpace(q.Get("remote_marketplace_name"))
	if !validPluginName(pluginName) {
		writeErr(w, "缺少合法的插件名", http.StatusBadRequest)
		return
	}
	if !validPluginSource(marketplacePath, remoteMarketplaceName) {
		writeErr(w, "marketplace_path 与 remote_marketplace_name 必须二选一；本地路径必须是绝对路径", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	raw, err := s.d.Codex.PluginRead(ctx, marketplacePath, remoteMarketplaceName, pluginName)
	if err != nil {
		s.writePluginReadError(w, err, "读取插件详情失败，请稍后重试")
		return
	}
	payload, err := parseCodexPluginDetail(raw)
	if err != nil {
		s.writePluginReadError(w, err, "读取插件详情失败，请稍后重试")
		return
	}
	writeJSON(w, payload)
}

// handleCodexPluginSearch 搜索插件目录。
func (s *Server) handleCodexPluginSearch(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, codexPluginSearchPayload{Items: []codexPluginSearchResultView{}})
		return
	}
	if len(q) > 500 {
		writeErr(w, "搜索词过长", http.StatusBadRequest)
		return
	}
	cursor := strings.TrimSpace(r.URL.Query().Get("cursor"))
	if len(cursor) > 4096 {
		writeErr(w, "cursor 过长", http.StatusBadRequest)
		return
	}
	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 50 {
			writeErr(w, "limit 必须是 1 到 50 之间的整数", http.StatusBadRequest)
			return
		}
		limit = n
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var cwds []string
	if cwd := strings.TrimSpace(r.URL.Query().Get("cwd")); cwd != "" {
		real, err := s.authorizedCwd(cwd)
		if err != nil {
			s.writeCwdError(w, err)
			return
		}
		cwds = []string{real}
	}
	raw, err := s.d.Codex.PluginSearchWithCwds(ctx, q, cursor, limit, cwds)
	if err != nil {
		s.writePluginReadError(w, err, "搜索插件失败，请稍后重试")
		return
	}
	payload, err := parseCodexPluginSearch(raw)
	if err != nil {
		s.writePluginReadError(w, err, "搜索插件失败，请稍后重试")
		return
	}
	writeJSON(w, payload)
}

func (s *Server) handleCodexPluginJob(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"job": s.pluginJobSnapshot()})
}

type pluginInstallRequest struct {
	PluginName            string `json:"plugin_name"`
	MarketplacePath       string `json:"marketplace_path"`
	RemoteMarketplaceName string `json:"remote_marketplace_name"`
}

func (s *Server) handleCodexPluginInstall(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	var req pluginInstallRequest
	if !decodePluginBody(w, r, &req) {
		return
	}
	pluginName := strings.TrimSpace(req.PluginName)
	path := strings.TrimSpace(req.MarketplacePath)
	remote := strings.TrimSpace(req.RemoteMarketplaceName)
	if !validPluginName(pluginName) {
		writeErr(w, "缺少合法的插件名", http.StatusBadRequest)
		return
	}
	if !validPluginSource(path, remote) {
		writeErr(w, "marketplace_path 与 remote_marketplace_name 必须二选一；本地路径必须是绝对路径", http.StatusBadRequest)
		return
	}
	job, err := s.startPluginJob("install", pluginName, func(ctx context.Context) (*pluginJobResult, error) {
		raw, err := s.d.Codex.PluginInstall(ctx, path, remote, pluginName)
		if err != nil {
			return nil, err
		}
		res, err := parseCodexPluginInstall(raw)
		if err != nil {
			return nil, err
		}
		result := &pluginJobResult{
			Message:         "插件已安装",
			AuthPolicy:      res.AuthPolicy,
			AppsNeedingAuth: res.AppsNeedingAuth,
		}
		if len(res.AppsNeedingAuth) > 0 {
			result.Warning = fmt.Sprintf("有 %d 个应用仍需在 ChatGPT 应用页完成授权", len(res.AppsNeedingAuth))
		}
		return result, nil
	})
	if err != nil {
		s.writePluginJobStartError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

type pluginUninstallRequest struct {
	PluginID string `json:"plugin_id"`
}

func (s *Server) handleCodexPluginUninstall(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	var req pluginUninstallRequest
	if !decodePluginBody(w, r, &req) {
		return
	}
	pluginID := strings.TrimSpace(req.PluginID)
	if !validPluginID(pluginID) {
		writeErr(w, "缺少合法的 plugin_id", http.StatusBadRequest)
		return
	}
	job, err := s.startPluginJob("uninstall", pluginID, func(ctx context.Context) (*pluginJobResult, error) {
		if _, err := s.d.Codex.PluginUninstall(ctx, pluginID); err != nil {
			return nil, err
		}
		return &pluginJobResult{Message: "插件已卸载"}, nil
	})
	if err != nil {
		s.writePluginJobStartError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

type pluginEnabledRequest struct {
	PluginID string `json:"plugin_id"`
	Enabled  *bool  `json:"enabled"`
}

func (s *Server) handleCodexPluginEnabled(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	var req pluginEnabledRequest
	if !decodePluginBody(w, r, &req) {
		return
	}
	pluginID := strings.TrimSpace(req.PluginID)
	if !validPluginID(pluginID) {
		writeErr(w, "缺少合法的 plugin_id", http.StatusBadRequest)
		return
	}
	if req.Enabled == nil {
		writeErr(w, "缺少 enabled 字段", http.StatusBadRequest)
		return
	}
	desired := *req.Enabled
	kind := "disable"
	message := "插件已停用"
	if desired {
		kind = "enable"
		message = "插件已启用"
	}
	job, err := s.startPluginJob(kind, pluginID, func(ctx context.Context) (*pluginJobResult, error) {
		if err := s.d.Codex.PluginSetEnabled(ctx, pluginID, desired); err != nil {
			return nil, err
		}
		// 写回 config.toml 后重新读列表，确认 Codex 真正按这个值生效。
		raw, err := s.d.Codex.PluginList(ctx, false)
		if err != nil {
			return nil, err
		}
		list, err := parseCodexPluginList(raw)
		if err != nil {
			return nil, err
		}
		found := findPluginInMarketplaces(list.Marketplaces, pluginID)
		if found == nil {
			return nil, errors.New("写入配置后在插件列表中找不到该插件")
		}
		if found.Enabled != desired {
			return nil, errors.New("写入配置后插件启用状态未生效")
		}
		return &pluginJobResult{Message: message}, nil
	})
	if err != nil {
		s.writePluginJobStartError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

func findPluginInMarketplaces(marketplaces []codexPluginMarketplaceView, pluginID string) *codexPluginView {
	for i := range marketplaces {
		for j := range marketplaces[i].Plugins {
			if marketplaces[i].Plugins[j].ID == pluginID {
				return &marketplaces[i].Plugins[j]
			}
		}
	}
	return nil
}

type pluginMarketplaceRequest struct {
	Action      string   `json:"action"`
	Source      string   `json:"source"`
	Ref         string   `json:"ref"`
	SparsePaths []string `json:"sparse_paths"`
	Name        string   `json:"name"`
}

func (s *Server) handleCodexPluginMarketplace(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	var req pluginMarketplaceRequest
	if !decodePluginBody(w, r, &req) {
		return
	}
	action := strings.TrimSpace(strings.ToLower(req.Action))
	var (
		kind   string
		target string
		fn     func(context.Context) (*pluginJobResult, error)
	)
	switch action {
	case "add":
		source := strings.TrimSpace(req.Source)
		ref := strings.TrimSpace(req.Ref)
		if !validMarketplaceSourceInput(source) {
			writeErr(w, "请输入合法的 marketplace 来源（本地绝对路径、owner/repo 或 Git URL）", http.StatusBadRequest)
			return
		}
		if !validOptionalText(ref, 256) {
			writeErr(w, "ref 不合法或过长", http.StatusBadRequest)
			return
		}
		sparse, ok := cleanSparsePaths(req.SparsePaths)
		if !ok {
			writeErr(w, "sparse_paths 格式不合法", http.StatusBadRequest)
			return
		}
		kind, target = "marketplace-add", redactPluginDiagnostics(source)
		fn = func(ctx context.Context) (*pluginJobResult, error) {
			raw, err := s.d.Codex.MarketplaceAdd(ctx, source, ref, sparse)
			if err != nil {
				return nil, err
			}
			res, err := parseCodexMarketplaceAdd(raw)
			if err != nil {
				return nil, err
			}
			msg := "市场已添加"
			if res.AlreadyAdded {
				msg = "市场已存在，未重复添加"
			}
			return &pluginJobResult{Message: msg, MarketplaceName: res.MarketplaceName}, nil
		}
	case "remove":
		name := strings.TrimSpace(req.Name)
		if !validName(name, 256) {
			writeErr(w, "缺少合法的市场名称", http.StatusBadRequest)
			return
		}
		kind, target = "marketplace-remove", name
		fn = func(ctx context.Context) (*pluginJobResult, error) {
			if _, err := s.d.Codex.MarketplaceRemove(ctx, name); err != nil {
				return nil, err
			}
			return &pluginJobResult{Message: "市场已移除", MarketplaceName: name}, nil
		}
	case "upgrade":
		name := strings.TrimSpace(req.Name)
		if name != "" && !validName(name, 256) {
			writeErr(w, "市场名称不合法或过长", http.StatusBadRequest)
			return
		}
		target = name
		if target == "" {
			target = "全部"
		}
		kind = "marketplace-upgrade"
		fn = func(ctx context.Context) (*pluginJobResult, error) {
			raw, err := s.d.Codex.MarketplaceUpgrade(ctx, name)
			if err != nil {
				return nil, err
			}
			res, err := parseCodexMarketplaceUpgrade(raw)
			if err != nil {
				return nil, err
			}
			result := &pluginJobResult{
				Message: fmt.Sprintf("市场刷新完成（选中 %d 个，更新 %d 个）", len(res.SelectedMarketplaces), len(res.UpgradedRoots)),
			}
			if len(res.Errors) > 0 {
				result.Warning = fmt.Sprintf("有 %d 个市场刷新失败", len(res.Errors))
			}
			return result, nil
		}
	default:
		writeErr(w, "未知的 action（支持 add / remove / upgrade）", http.StatusBadRequest)
		return
	}

	job, err := s.startPluginJob(kind, target, fn)
	if err != nil {
		s.writePluginJobStartError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

func (s *Server) writePluginJobStartError(w http.ResponseWriter, err error) {
	if errors.Is(err, errPluginBusy) {
		writeErr(w, err.Error(), http.StatusConflict)
		return
	}
	writeErr(w, "启动插件任务失败: "+err.Error(), http.StatusInternalServerError)
}

// startPluginJob 启动单槽插件后台任务；返回的 view 是任务初始状态。
func (s *Server) startPluginJob(kind, target string, fn func(context.Context) (*pluginJobResult, error)) (pluginJobView, error) {
	s.pluginMu.Lock()
	if s.pluginJob != nil && s.pluginJob.Phase == pluginJobRunning {
		s.pluginMu.Unlock()
		return pluginJobView{}, errPluginBusy
	}
	s.pluginJobSeq++
	job := &pluginJobView{
		ID:        fmt.Sprintf("plugin-job-%d", s.pluginJobSeq),
		Kind:      kind,
		Target:    target,
		Phase:     pluginJobRunning,
		StartedAt: time.Now(),
	}
	s.pluginJob = job
	view := *job
	s.pluginMu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginJobTimeout)
		defer cancel()
		res, err := fn(ctx)
		now := time.Now()
		if err != nil {
			s.log.Printf("插件任务失败（%s）: %s", kind, redactPluginDiagnostics(err.Error()))
			s.pluginMu.Lock()
			job.Phase = pluginJobError
			job.Error = pluginJobErrorMessage(err)
			job.FinishedAt = &now
			s.pluginMu.Unlock()
			return
		}
		s.pluginMu.Lock()
		job.Phase = pluginJobDone
		job.FinishedAt = &now
		if res != nil {
			job.Message = res.Message
			job.Warning = res.Warning
			job.AuthPolicy = res.AuthPolicy
			job.MarketplaceName = res.MarketplaceName
			job.ShareURL = res.ShareURL
			job.RemotePluginID = res.RemotePluginID
			job.CanPublishToWorkspace = res.CanPublishToWorkspace
			if len(res.AppsNeedingAuth) > 0 {
				job.AppsNeedingAuth = append([]codexPluginAppView(nil), res.AppsNeedingAuth...)
			}
		}
		s.pluginMu.Unlock()
	}()
	return view, nil
}

func (s *Server) pluginJobSnapshot() *pluginJobView {
	s.pluginMu.Lock()
	defer s.pluginMu.Unlock()
	if s.pluginJob == nil {
		return nil
	}
	cp := *s.pluginJob
	if cp.AppsNeedingAuth != nil {
		cp.AppsNeedingAuth = append([]codexPluginAppView(nil), cp.AppsNeedingAuth...)
	}
	return &cp
}

func decodePluginBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(dst); err != nil {
		writeErr(w, "请求格式错误", http.StatusBadRequest)
		return false
	}
	return true
}

// validPluginIdentifier 校验插件名、远程插件 ID、共享主体 ID 这类不含空白的标识。
func validPluginIdentifier(s string, max int) bool {
	s = strings.TrimSpace(s)
	return s != "" && len(s) <= max && !strings.ContainsAny(s, " \t\r\n") && !hasControl(s)
}

func validPluginName(s string) bool {
	return validPluginIdentifier(s, 256)
}

func validPluginID(s string) bool {
	s = strings.TrimSpace(s)
	if !validPluginIdentifier(s, 300) {
		return false
	}
	at := strings.IndexByte(s, '@')
	return at > 0 && at < len(s)-1 && strings.Count(s, "@") == 1
}

func validName(s string, max int) bool {
	s = strings.TrimSpace(s)
	return s != "" && len(s) <= max && !hasControl(s)
}

func validOptionalText(s string, max int) bool {
	return len(s) <= max && !hasControl(s)
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func validPluginSource(marketplacePath, remoteMarketplaceName string) bool {
	path := strings.TrimSpace(marketplacePath)
	remote := strings.TrimSpace(remoteMarketplaceName)
	if (path == "") == (remote == "") {
		return false
	}
	if path != "" {
		return len(path) <= 4096 && !hasControl(path) && filepath.IsAbs(path)
	}
	return validPluginIdentifier(remote, 256)
}

func validMarketplaceSourceInput(source string) bool {
	source = strings.TrimSpace(source)
	if source == "" || len(source) > 4096 || hasControl(source) {
		return false
	}
	// 相对路径会被 Codex 按它自己的 cwd 解析，语义不明确；要求写绝对路径。
	if strings.HasPrefix(source, "./") || strings.HasPrefix(source, "../") || strings.HasPrefix(source, "~") {
		return false
	}
	return true
}

func cleanSparsePaths(in []string) ([]string, bool) {
	if len(in) == 0 {
		return nil, true
	}
	if len(in) > 20 {
		return nil, false
	}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if len(p) > 512 || hasControl(p) {
			return nil, false
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, true
	}
	return out, true
}
