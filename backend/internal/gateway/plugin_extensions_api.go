package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"codexui/backend/internal/codex"
)

// 插件市场扩展：分享（plugin/share/*）、共享市场检出与应用（connectors）授权引导。
//
// 边界：
//   - 分享所需的本地 pluginPath 由后端从 Codex 返回的插件元数据解析，不信任请求体；
//   - 所有写操作仍走单槽后台任务，对外发布/删除/改权限由前端先确认；
//   - ChatGPT 账号缺失（AuthRequired / UnsupportedAuthMode）返回结构化标记，
//     不把本地与工作区插件页打成错误。

const pluginAppsMaxPages = 20

type pluginShareSaveRequest struct {
	PluginID        string                     `json:"plugin_id"`
	Cwd             string                     `json:"cwd"`
	RemotePluginID  string                     `json:"remote_plugin_id"`
	Discoverability string                     `json:"discoverability"`
	ShareTargets    []pluginShareTargetRequest `json:"share_targets"`
}

type pluginShareTargetRequest struct {
	PrincipalType string `json:"principal_type"`
	PrincipalID   string `json:"principal_id"`
	Role          string `json:"role"`
}

type pluginShareTargetsRequest struct {
	RemotePluginID  string                     `json:"remote_plugin_id"`
	Discoverability string                     `json:"discoverability"`
	ShareTargets    []pluginShareTargetRequest `json:"share_targets"`
}

type pluginShareRemoteRequest struct {
	RemotePluginID string `json:"remote_plugin_id"`
}

// pluginAuthRequired 识别 Codex 返回的「需要 ChatGPT 官方账号」类错误。
// 分享、共享目录与 app/list 依赖官方账号；API key 模式不支持远程目录。
// 优先识别 JSON-RPC error.data 里的结构化标记，错误文本匹配只作兜底。
func pluginAuthRequired(err error) bool {
	if err == nil {
		return false
	}
	if raw := codex.RPCErrorData(err); len(raw) > 0 && pluginAuthErrorData(raw) {
		return true
	}
	low := strings.ToLower(err.Error())
	for _, needle := range []string{
		"authentication required",
		"authrequired",
		"unsupported auth mode",
		"unsupportedauth",
		"chatgpt authentication",
		"sign in with chatgpt",
		"not signed in",
		"api key auth cannot",
		"requires chatgpt auth",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

func pluginAuthErrorData(raw json.RawMessage) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	return pluginAuthErrorValue(v)
}

func pluginAuthErrorValue(v any) bool {
	switch x := v.(type) {
	case string:
		return authTokenRequiresChatGPT(x)
	case map[string]any:
		for k, val := range x {
			if b, ok := val.(bool); ok {
				if b && authTokenRequiresChatGPT(k) {
					return true
				}
				continue
			}
			if pluginAuthErrorValue(val) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if pluginAuthErrorValue(item) {
				return true
			}
		}
	}
	return false
}

func authTokenRequiresChatGPT(s string) bool {
	norm := normalizeAuthToken(s)
	return strings.Contains(norm, "authrequired") ||
		strings.Contains(norm, "unsupportedauthmode") ||
		strings.Contains(norm, "authenticationrequired")
}

func normalizeAuthToken(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func cleanPluginShareTargets(in []pluginShareTargetRequest) ([]codex.PluginShareTarget, bool) {
	if len(in) > 50 {
		return nil, false
	}
	out := make([]codex.PluginShareTarget, 0, len(in))
	for _, t := range in {
		pt := strings.ToLower(strings.TrimSpace(t.PrincipalType))
		id := strings.TrimSpace(t.PrincipalID)
		role := strings.ToLower(strings.TrimSpace(t.Role))
		if pt == "" || id == "" || role == "" {
			return nil, false
		}
		if pt != "user" && pt != "group" {
			return nil, false
		}
		if role != "reader" && role != "editor" {
			return nil, false
		}
		if !validPluginIdentifier(id, 256) {
			return nil, false
		}
		out = append(out, codex.PluginShareTarget{
			PrincipalType: pt,
			PrincipalID:   id,
			Role:          role,
		})
	}
	return out, true
}

func (s *Server) handleCodexPluginShares(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	raw, err := s.d.Codex.PluginShareList(ctx)
	if err != nil {
		if pluginAuthRequired(err) {
			writeJSON(w, codexPluginSharesPayload{Items: []codexPluginShareItemView{}, AuthRequired: true})
			return
		}
		s.writePluginReadError(w, err, "读取插件分享列表失败，请稍后重试")
		return
	}
	payload, err := parseCodexPluginShares(raw)
	if err != nil {
		s.writePluginReadError(w, err, "读取插件分享列表失败，请稍后重试")
		return
	}
	if payload.Items == nil {
		payload.Items = []codexPluginShareItemView{}
	}
	writeJSON(w, payload)
}

func (s *Server) handleCodexPluginApps(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	q := r.URL.Query()
	var wanted map[string]bool
	if rawIDs := strings.TrimSpace(q.Get("ids")); rawIDs != "" {
		parts := strings.Split(rawIDs, ",")
		if len(parts) > 100 {
			writeErr(w, "一次最多查询 100 个应用", http.StatusBadRequest)
			return
		}
		wanted = make(map[string]bool, len(parts))
		for _, raw := range parts {
			id := strings.TrimSpace(raw)
			if id == "" {
				continue
			}
			if len(id) > 300 || hasControl(id) || strings.ContainsAny(id, " \t\r\n") {
				writeErr(w, "应用 id 不合法", http.StatusBadRequest)
				return
			}
			wanted[id] = true
		}
	}
	refresh := q.Get("refresh") == "1" || q.Get("refresh") == "true"
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	apps := make([]codexPluginAppStatusView, 0)
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < pluginAppsMaxPages; page++ {
		raw, err := s.d.Codex.AppList(ctx, cursor, 100, refresh && page == 0)
		if err != nil {
			if page == 0 {
				if pluginAuthRequired(err) {
					writeJSON(w, codexPluginAppsPayload{Apps: []codexPluginAppStatusView{}, AuthRequired: true})
					return
				}
				if pluginUnsupported(err) {
					writeErr(w, "当前 Codex 版本不支持应用列表，请在部署页升级 Codex", http.StatusNotImplemented)
					return
				}
				s.writePluginReadError(w, err, "读取应用列表失败，请稍后重试")
				return
			}
			s.writePluginReadError(w, err, "读取应用列表失败，请稍后重试")
			return
		}
		items, next, err := parseCodexAppListPage(raw)
		if err != nil {
			s.writePluginReadError(w, err, "读取应用列表失败，请稍后重试")
			return
		}
		for _, a := range items {
			if a.ID == "" || seen[a.ID] {
				continue
			}
			if wanted != nil && !wanted[a.ID] {
				continue
			}
			seen[a.ID] = true
			apps = append(apps, a)
		}
		if wanted != nil && len(seen) >= len(wanted) {
			break
		}
		if next == "" {
			break
		}
		cursor = next
	}
	writeJSON(w, codexPluginAppsPayload{Apps: apps})
}

func (s *Server) handleCodexPluginShareSave(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	var req pluginShareSaveRequest
	if !decodePluginBody(w, r, &req) {
		return
	}
	pluginID := strings.TrimSpace(req.PluginID)
	if !validPluginID(pluginID) {
		writeErr(w, "缺少合法的 plugin_id", http.StatusBadRequest)
		return
	}
	remoteID := strings.TrimSpace(req.RemotePluginID)
	if remoteID != "" && !validPluginIdentifier(remoteID, 300) {
		writeErr(w, "remote_plugin_id 不合法", http.StatusBadRequest)
		return
	}
	var cwds []string
	if cwd := strings.TrimSpace(req.Cwd); cwd != "" {
		real, err := s.authorizedCwd(cwd)
		if err != nil {
			s.writeCwdError(w, err)
			return
		}
		cwds = []string{real}
	}
	discoverability := strings.ToUpper(strings.TrimSpace(req.Discoverability))
	if remoteID != "" {
		if discoverability != "" || len(req.ShareTargets) > 0 {
			writeErr(w, "更新已有分享只上传插件内容；可见范围请单独修改", http.StatusBadRequest)
			return
		}
	} else {
		if discoverability == "" {
			discoverability = "PRIVATE"
		}
		if discoverability != "PRIVATE" && discoverability != "UNLISTED" {
			writeErr(w, "创建分享的可见范围只支持 PRIVATE 或 UNLISTED", http.StatusBadRequest)
			return
		}
	}
	targets, ok := cleanPluginShareTargets(req.ShareTargets)
	if !ok {
		writeErr(w, "共享对象格式不合法（只支持 user/group、reader/editor）", http.StatusBadRequest)
		return
	}
	kind := "share-save"
	message := "插件已分享"
	if remoteID != "" {
		kind = "share-update"
		message = "分享已更新"
	}
	job, err := s.startPluginJob(kind, pluginID, func(ctx context.Context) (*pluginJobResult, error) {
		path, err := s.resolvePluginSharePath(ctx, cwds, pluginID, remoteID)
		if err != nil {
			return nil, err
		}
		raw, err := s.d.Codex.PluginShareSave(ctx, path, remoteID, discoverability, targets)
		if err != nil {
			return nil, err
		}
		res, err := parseCodexPluginShareSave(raw)
		if err != nil {
			return nil, err
		}
		return &pluginJobResult{
			Message:               message,
			ShareURL:              res.ShareURL,
			RemotePluginID:        res.RemotePluginID,
			CanPublishToWorkspace: res.CanPublishToWorkspace,
		}, nil
	})
	if err != nil {
		s.writePluginJobStartError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

func (s *Server) handleCodexPluginShareTargets(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	var req pluginShareTargetsRequest
	if !decodePluginBody(w, r, &req) {
		return
	}
	remoteID := strings.TrimSpace(req.RemotePluginID)
	if !validPluginIdentifier(remoteID, 300) {
		writeErr(w, "缺少合法的 remote_plugin_id", http.StatusBadRequest)
		return
	}
	discoverability := strings.ToUpper(strings.TrimSpace(req.Discoverability))
	switch discoverability {
	case "PRIVATE", "UNLISTED", "LISTED":
	default:
		writeErr(w, "discoverability 只支持 PRIVATE / UNLISTED / LISTED", http.StatusBadRequest)
		return
	}
	targets, ok := cleanPluginShareTargets(req.ShareTargets)
	if !ok {
		writeErr(w, "共享对象格式不合法（只支持 user/group、reader/editor）", http.StatusBadRequest)
		return
	}
	job, err := s.startPluginJob("share-targets", remoteID, func(ctx context.Context) (*pluginJobResult, error) {
		raw, err := s.d.Codex.PluginShareUpdateTargets(ctx, remoteID, discoverability, targets)
		if err != nil {
			return nil, err
		}
		if _, err := parseCodexPluginShareUpdateTargets(raw); err != nil {
			return nil, err
		}
		return &pluginJobResult{Message: "分享权限已更新"}, nil
	})
	if err != nil {
		s.writePluginJobStartError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

func (s *Server) handleCodexPluginShareCheckout(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	var req pluginShareRemoteRequest
	if !decodePluginBody(w, r, &req) {
		return
	}
	remoteID := strings.TrimSpace(req.RemotePluginID)
	if !validPluginIdentifier(remoteID, 300) {
		writeErr(w, "缺少合法的 remote_plugin_id", http.StatusBadRequest)
		return
	}
	job, err := s.startPluginJob("share-checkout", remoteID, func(ctx context.Context) (*pluginJobResult, error) {
		raw, err := s.d.Codex.PluginShareCheckout(ctx, remoteID)
		if err != nil {
			return nil, err
		}
		res, err := parseCodexPluginShareCheckout(raw)
		if err != nil {
			return nil, err
		}
		name := res.PluginName
		if name == "" {
			name = res.PluginID
		}
		return &pluginJobResult{
			Message:         fmt.Sprintf("已检出「%s」到本地个人市场", name),
			MarketplaceName: res.MarketplaceName,
		}, nil
	})
	if err != nil {
		s.writePluginJobStartError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

func (s *Server) handleCodexPluginShareDelete(w http.ResponseWriter, r *http.Request) {
	if s.pluginUnavailable(w) {
		return
	}
	var req pluginShareRemoteRequest
	if !decodePluginBody(w, r, &req) {
		return
	}
	remoteID := strings.TrimSpace(req.RemotePluginID)
	if !validPluginIdentifier(remoteID, 300) {
		writeErr(w, "缺少合法的 remote_plugin_id", http.StatusBadRequest)
		return
	}
	job, err := s.startPluginJob("share-delete", remoteID, func(ctx context.Context) (*pluginJobResult, error) {
		if _, err := s.d.Codex.PluginShareDelete(ctx, remoteID); err != nil {
			return nil, err
		}
		return &pluginJobResult{Message: "分享已删除"}, nil
	})
	if err != nil {
		s.writePluginJobStartError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

// resolvePluginSharePath 从 Codex 自己的插件列表/已安装结果解析本地路径。
//
// 优先级：installedPath（较新 Codex）→ 本地来源的 source.path → 已创建分享的
// localPluginPath。都不存在时返回明确错误，不扫描 CODEX_HOME/plugins/cache。
func (s *Server) resolvePluginSharePath(ctx context.Context, cwds []string, pluginID, remotePluginID string) (string, error) {
	var lookupErr error
	found := false
	var lists []codexPluginsPayload
	if raw, err := s.d.Codex.PluginListWithOptions(ctx, codex.PluginListOptions{Cwds: cwds}); err != nil {
		lookupErr = err
	} else if parsed, err := parseCodexPluginList(raw); err != nil {
		lookupErr = err
	} else {
		lists = append(lists, parsed)
	}
	if raw, err := s.d.Codex.PluginInstalledWithCwds(ctx, cwds); err != nil {
		if lookupErr == nil {
			lookupErr = err
		}
	} else if parsed, err := parseCodexPluginInstalled(raw); err != nil {
		if lookupErr == nil {
			lookupErr = err
		}
	} else {
		lists = append(lists, parsed)
	}
	for _, p := range lists {
		for _, m := range p.Marketplaces {
			for _, pl := range m.Plugins {
				if pl.ID != pluginID {
					continue
				}
				found = true
				if path := pluginShareLocalPath(pl); path != "" {
					return path, nil
				}
			}
		}
	}
	if remotePluginID != "" {
		raw, err := s.d.Codex.PluginShareList(ctx)
		if err != nil {
			if lookupErr == nil {
				lookupErr = err
			}
		} else if shares, err := parseCodexPluginShares(raw); err != nil {
			if lookupErr == nil {
				lookupErr = err
			}
		} else {
			for _, item := range shares.Items {
				if !shareRemoteIDMatches(item.Plugin, remotePluginID) {
					continue
				}
				found = true
				path := strings.TrimSpace(item.LocalPluginPath)
				if path != "" && filepath.IsAbs(path) {
					return filepath.Clean(path), nil
				}
			}
		}
	}
	if found {
		return "", &pluginUserError{msg: "该插件没有可分享的本地路径（需要 Codex 返回 installedPath 或本地来源路径）"}
	}
	if lookupErr != nil {
		return "", lookupErr
	}
	return "", &pluginUserError{msg: "未在 Codex 插件列表中找到该插件"}
}

func pluginShareLocalPath(p codexPluginView) string {
	if p.InstalledPath != "" && filepath.IsAbs(p.InstalledPath) {
		return filepath.Clean(p.InstalledPath)
	}
	if p.Source.Type == "local" && p.Source.Path != "" && filepath.IsAbs(p.Source.Path) {
		return filepath.Clean(p.Source.Path)
	}
	return ""
}

func shareRemoteIDMatches(p codexPluginView, remotePluginID string) bool {
	if remotePluginID == "" {
		return false
	}
	if p.ShareContext != nil && p.ShareContext.RemotePluginID == remotePluginID {
		return true
	}
	return p.RemotePluginID == remotePluginID
}
