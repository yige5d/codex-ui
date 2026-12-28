package codex

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// 插件分享与应用列表的协议封装。写操作仍由 gateway 放进单槽后台任务串行化；
// 这里只把界面语义翻成 Codex 0.180 的 JSON-RPC，不解释展示形状。

// PluginShareTarget 是一次分享/权限更新里要授予的用户或组。
type PluginShareTarget struct {
	PrincipalType string `json:"principalType"`
	PrincipalID   string `json:"principalId"`
	Role          string `json:"role"`
}

// PluginShareSave 上传本地插件内容创建分享；remotePluginID 非空时更新已有分享。
func (s *Service) PluginShareSave(
	ctx context.Context,
	pluginPath, remotePluginID, discoverability string,
	targets []PluginShareTarget,
) (json.RawMessage, error) {
	path := strings.TrimSpace(pluginPath)
	if path == "" {
		return nil, errors.New("codex: 缺少 pluginPath")
	}
	params := map[string]any{"pluginPath": path}
	if id := strings.TrimSpace(remotePluginID); id != "" {
		params["remotePluginId"] = id
	}
	if d := strings.TrimSpace(discoverability); d != "" {
		params["discoverability"] = d
	}
	if len(targets) > 0 {
		params["shareTargets"] = append([]PluginShareTarget(nil), targets...)
	}
	return s.request(ctx, "plugin/share/save", params)
}

// PluginShareUpdateTargets 修改已有分享的可见范围与共享对象。
func (s *Service) PluginShareUpdateTargets(
	ctx context.Context,
	remotePluginID, discoverability string,
	targets []PluginShareTarget,
) (json.RawMessage, error) {
	id := strings.TrimSpace(remotePluginID)
	if id == "" {
		return nil, errors.New("codex: 缺少 remotePluginId")
	}
	d := strings.TrimSpace(discoverability)
	if d == "" {
		return nil, errors.New("codex: 缺少 discoverability")
	}
	// shareTargets 在协议里是必填数组；空列表也要发送 []，不能变成 null。
	list := make([]PluginShareTarget, 0, len(targets))
	list = append(list, targets...)
	return s.request(ctx, "plugin/share/updateTargets", map[string]any{
		"remotePluginId":  id,
		"discoverability": d,
		"shareTargets":    list,
	})
}

// PluginShareList 列出当前账号创建的分享。
func (s *Service) PluginShareList(ctx context.Context) (json.RawMessage, error) {
	return s.request(ctx, "plugin/share/list", map[string]any{})
}

// PluginShareCheckout 把共享给自己的插件检出到本地个人市场。
func (s *Service) PluginShareCheckout(ctx context.Context, remotePluginID string) (json.RawMessage, error) {
	id := strings.TrimSpace(remotePluginID)
	if id == "" {
		return nil, errors.New("codex: 缺少 remotePluginId")
	}
	return s.request(ctx, "plugin/share/checkout", map[string]any{"remotePluginId": id})
}

// PluginShareDelete 删除远端分享。
func (s *Service) PluginShareDelete(ctx context.Context, remotePluginID string) (json.RawMessage, error) {
	id := strings.TrimSpace(remotePluginID)
	if id == "" {
		return nil, errors.New("codex: 缺少 remotePluginId")
	}
	return s.request(ctx, "plugin/share/delete", map[string]any{"remotePluginId": id})
}

// AppList 读取 Codex 的可用应用/连接器目录；支持游标分页与强制刷新缓存。
func (s *Service) AppList(ctx context.Context, cursor string, limit int, forceRefetch bool) (json.RawMessage, error) {
	params := map[string]any{"forceRefetch": forceRefetch}
	if c := strings.TrimSpace(cursor); c != "" {
		params["cursor"] = c
	}
	if limit > 0 {
		params["limit"] = limit
	}
	return s.request(ctx, "app/list", params)
}
