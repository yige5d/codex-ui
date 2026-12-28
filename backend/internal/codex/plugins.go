package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// 插件管理的一组薄封装：只负责把前端语义转成 Codex app-server 的 JSON-RPC，
// 不在这里解析展示形状（解析与安全边界在 gateway 的 plugins 适配层）。
//
// 所有调用都复用共享 app-server：插件目录、安装状态与 config.toml 的真源都在
// Codex 自己手里，不另起 `codex plugin` 子进程。

// PluginListOptions 是 plugin/list 的可选参数：工作区 cwd 用于发现仓库市场，
// marketplaceKinds 用于扩展共享/远程目录范围。
type PluginListOptions struct {
	ForceRefetch     bool
	Cwds             []string
	MarketplaceKinds []string
}

// PluginList 读取平台与市场插件列表；forceRefetch 为 true 时让 Codex 重新拉取远程目录。
func (s *Service) PluginList(ctx context.Context, forceRefetch bool) (json.RawMessage, error) {
	return s.PluginListWithOptions(ctx, PluginListOptions{ForceRefetch: forceRefetch})
}

// PluginListWithOptions 读取插件列表，支持传入工作区 cwd 与 marketplaceKinds。
func (s *Service) PluginListWithOptions(ctx context.Context, opts PluginListOptions) (json.RawMessage, error) {
	params := map[string]any{"forceRefetch": opts.ForceRefetch}
	if len(opts.Cwds) > 0 {
		params["cwds"] = append([]string(nil), opts.Cwds...)
	}
	if len(opts.MarketplaceKinds) > 0 {
		params["marketplaceKinds"] = append([]string(nil), opts.MarketplaceKinds...)
	}
	return s.request(ctx, "plugin/list", params)
}

// PluginInstalled 读取已安装插件（含 marketplaces 视图）。
func (s *Service) PluginInstalled(ctx context.Context) (json.RawMessage, error) {
	return s.PluginInstalledWithCwds(ctx, nil)
}

// PluginInstalledWithCwds 读取已安装插件，并让 Codex 同时发现给定工作区的仓库市场。
func (s *Service) PluginInstalledWithCwds(ctx context.Context, cwds []string) (json.RawMessage, error) {
	params := map[string]any{}
	if len(cwds) > 0 {
		params["cwds"] = append([]string(nil), cwds...)
	}
	return s.request(ctx, "plugin/installed", params)
}

// PluginRead 读取单个插件详情。marketplacePath 与 remoteMarketplaceName 必须二选一。
func (s *Service) PluginRead(ctx context.Context, marketplacePath, remoteMarketplaceName, pluginName string) (json.RawMessage, error) {
	params, err := pluginSourceParams(marketplacePath, remoteMarketplaceName)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(pluginName)
	if name == "" {
		return nil, errors.New("codex: 缺少插件名")
	}
	params["pluginName"] = name
	return s.request(ctx, "plugin/read", params)
}

// PluginSearch 搜索市场插件，支持游标分页。
func (s *Service) PluginSearch(ctx context.Context, term, cursor string, limit int) (json.RawMessage, error) {
	return s.PluginSearchWithCwds(ctx, term, cursor, limit, nil)
}

// PluginSearchWithCwds 搜索市场插件，并把给定工作区作为仓库市场来源。
func (s *Service) PluginSearchWithCwds(ctx context.Context, term, cursor string, limit int, cwds []string) (json.RawMessage, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil, errors.New("codex: 搜索词不能为空")
	}
	params := map[string]any{"searchTerm": term}
	if c := strings.TrimSpace(cursor); c != "" {
		params["cursor"] = c
	}
	if limit > 0 {
		params["limit"] = limit
	}
	if len(cwds) > 0 {
		params["cwds"] = append([]string(nil), cwds...)
	}
	return s.request(ctx, "plugin/search", params)
}

// PluginInstall 从指定市场安装插件。marketplacePath 与 remoteMarketplaceName 必须二选一。
func (s *Service) PluginInstall(ctx context.Context, marketplacePath, remoteMarketplaceName, pluginName string) (json.RawMessage, error) {
	params, err := pluginSourceParams(marketplacePath, remoteMarketplaceName)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(pluginName)
	if name == "" {
		return nil, errors.New("codex: 缺少插件名")
	}
	params["pluginName"] = name
	return s.request(ctx, "plugin/install", params)
}

// PluginUninstall 卸载插件；pluginID 为 `<plugin>@<marketplace>`。
func (s *Service) PluginUninstall(ctx context.Context, pluginID string) (json.RawMessage, error) {
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return nil, errors.New("codex: 缺少 pluginId")
	}
	return s.request(ctx, "plugin/uninstall", map[string]any{"pluginId": id})
}

// PluginReconcile 触发插件状态核对（远程包/缓存变化由 Codex 自己处理）。
func (s *Service) PluginReconcile(ctx context.Context) (json.RawMessage, error) {
	return s.request(ctx, "plugin/reconcile", map[string]any{})
}

// PluginSetEnabled 通过 config/value/write 写 plugins."<id>".enabled。
// Codex 没有单独的 enable RPC，官方配置写入是唯一不改文件格式的路径；
// 写完后由调用方重新读 plugin/list 校验（这里不假设立即生效）。
func (s *Service) PluginSetEnabled(ctx context.Context, pluginID string, enabled bool) error {
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return errors.New("codex: 缺少 pluginId")
	}
	keyPath := "plugins." + strconv.Quote(id) + ".enabled"
	raw, err := s.request(ctx, "config/value/write", map[string]any{
		"keyPath":       keyPath,
		"value":         enabled,
		"mergeStrategy": "upsert",
	})
	if err != nil {
		return err
	}
	var res struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &res) != nil || strings.TrimSpace(res.Status) == "" {
		return errors.New("codex: config/value/write 返回异常")
	}
	if res.Status != "ok" && res.Status != "okOverridden" {
		return fmt.Errorf("codex: config/value/write status=%q", res.Status)
	}
	return nil
}

// MarketplaceAdd 添加本地路径或 Git marketplace 来源。
func (s *Service) MarketplaceAdd(ctx context.Context, source, refName string, sparsePaths []string) (json.RawMessage, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return nil, errors.New("codex: 缺少 marketplace 来源")
	}
	params := map[string]any{"source": source}
	if ref := strings.TrimSpace(refName); ref != "" {
		params["refName"] = ref
	}
	if len(sparsePaths) > 0 {
		params["sparsePaths"] = append([]string(nil), sparsePaths...)
	}
	return s.request(ctx, "marketplace/add", params)
}

// MarketplaceRemove 移除 marketplace 配置；插件缓存不由这里删除。
func (s *Service) MarketplaceRemove(ctx context.Context, name string) (json.RawMessage, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("codex: 缺少 marketplace 名称")
	}
	return s.request(ctx, "marketplace/remove", map[string]any{"marketplaceName": name})
}

// MarketplaceUpgrade 刷新 marketplace；name 为空表示升级全部配置的市场。
func (s *Service) MarketplaceUpgrade(ctx context.Context, name string) (json.RawMessage, error) {
	var params any
	if n := strings.TrimSpace(name); n != "" {
		params = map[string]any{"marketplaceName": n}
	}
	return s.request(ctx, "marketplace/upgrade", params)
}

func pluginSourceParams(marketplacePath, remoteMarketplaceName string) (map[string]any, error) {
	path := strings.TrimSpace(marketplacePath)
	remote := strings.TrimSpace(remoteMarketplaceName)
	if (path == "") == (remote == "") {
		return nil, errors.New("codex: marketplacePath 与 remoteMarketplaceName 必须二选一")
	}
	params := map[string]any{}
	if path != "" {
		params["marketplacePath"] = path
	} else {
		params["remoteMarketplaceName"] = remote
	}
	return params, nil
}
