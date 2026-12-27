package gateway

import (
	"encoding/json"
	"fmt"
	"strings"
)

// 插件接口的展示形状（snake_case）与 Codex wire 的 camelCase 解析。
//
// 只透出界面需要的字段：插件图标/截图不转发（远程资源不外链），
// 账号标识与分享上下文也不带出去。

type codexPluginSourceView struct {
	Type     string `json:"type"`
	Path     string `json:"path,omitempty"`
	URL      string `json:"url,omitempty"`
	Ref      string `json:"ref,omitempty"`
	SHA      string `json:"sha,omitempty"`
	Package  string `json:"package,omitempty"`
	Version  string `json:"version,omitempty"`
	Registry string `json:"registry,omitempty"`
}

type codexPluginInterfaceView struct {
	DisplayName       string   `json:"display_name,omitempty"`
	ShortDescription  string   `json:"short_description,omitempty"`
	LongDescription   string   `json:"long_description,omitempty"`
	DeveloperName     string   `json:"developer_name,omitempty"`
	Category          string   `json:"category,omitempty"`
	Capabilities      []string `json:"capabilities"`
	WebsiteURL        string   `json:"website_url,omitempty"`
	PrivacyPolicyURL  string   `json:"privacy_policy_url,omitempty"`
	TermsOfServiceURL string   `json:"terms_of_service_url,omitempty"`
	DefaultPrompt     []string `json:"default_prompt,omitempty"`
	BrandColor        string   `json:"brand_color,omitempty"`
}

type codexPluginView struct {
	ID                               string                    `json:"id"`
	Name                             string                    `json:"name"`
	Version                          string                    `json:"version,omitempty"`
	LocalVersion                     string                    `json:"local_version,omitempty"`
	Installed                        bool                      `json:"installed"`
	Enabled                          bool                      `json:"enabled"`
	InstalledAt                      *int64                    `json:"installed_at,omitempty"`
	InstallPolicy                    string                    `json:"install_policy"`
	InstallPolicySource              string                    `json:"install_policy_source,omitempty"`
	MustShowInstallationInterstitial *bool                     `json:"must_show_installation_interstitial,omitempty"`
	AuthPolicy                       string                    `json:"auth_policy"`
	Availability                     string                    `json:"availability"`
	DisabledReason                   string                    `json:"disabled_reason,omitempty"`
	EligiblePlanTypes                []string                  `json:"eligible_plan_types,omitempty"`
	Source                           codexPluginSourceView     `json:"source"`
	Interface                        *codexPluginInterfaceView `json:"interface,omitempty"`
	Keywords                         []string                  `json:"keywords"`
	MarketplaceName                  string                    `json:"marketplace_name,omitempty"`
	MarketplacePath                  string                    `json:"marketplace_path,omitempty"`
}

type codexPluginMarketplaceView struct {
	Name        string            `json:"name"`
	Path        string            `json:"path,omitempty"`
	DisplayName string            `json:"display_name,omitempty"`
	Plugins     []codexPluginView `json:"plugins"`
}

type codexMarketplaceLoadError struct {
	MarketplacePath string `json:"marketplace_path"`
	Message         string `json:"message"`
}

type codexPluginsPayload struct {
	Marketplaces          []codexPluginMarketplaceView `json:"marketplaces"`
	Installed             []codexPluginView            `json:"installed"`
	MarketplaceLoadErrors []codexMarketplaceLoadError  `json:"marketplace_load_errors"`
	FeaturedPluginIDs     []string                     `json:"featured_plugin_ids"`
	Job                   *pluginJobView               `json:"job"`
}

type codexPluginSearchResultView struct {
	Plugin          codexPluginView `json:"plugin"`
	MarketplaceName string          `json:"marketplace_name"`
	MarketplacePath string          `json:"marketplace_path,omitempty"`
}

type codexPluginSearchPayload struct {
	Items      []codexPluginSearchResultView `json:"items"`
	NextCursor string                        `json:"next_cursor,omitempty"`
}

type codexPluginSkillView struct {
	Name             string `json:"name"`
	Description      string `json:"description"`
	ShortDescription string `json:"short_description,omitempty"`
	Enabled          bool   `json:"enabled"`
}

type codexPluginHookView struct {
	Key       string `json:"key"`
	EventName string `json:"event_name"`
}

type codexPluginAppView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category,omitempty"`
	InstallURL  string `json:"install_url,omitempty"`
}

type codexPluginScheduledTaskView struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type codexPluginDetailPayload struct {
	MarketplaceName string                         `json:"marketplace_name"`
	MarketplacePath string                         `json:"marketplace_path,omitempty"`
	Plugin          codexPluginView                `json:"plugin"`
	ShareURL        string                         `json:"share_url,omitempty"`
	Description     string                         `json:"description,omitempty"`
	Skills          []codexPluginSkillView         `json:"skills"`
	OnboardingSkill *codexPluginSkillView          `json:"onboarding_skill,omitempty"`
	Hooks           []codexPluginHookView          `json:"hooks"`
	Apps            []codexPluginAppView           `json:"apps"`
	MCPServers      []string                       `json:"mcp_servers"`
	ScheduledTasks  []codexPluginScheduledTaskView `json:"scheduled_tasks"`
}

type codexPluginInstallView struct {
	AuthPolicy      string               `json:"auth_policy"`
	AppsNeedingAuth []codexPluginAppView `json:"apps_needing_auth"`
}

type codexMarketplaceUpgradeErrorView struct {
	MarketplaceName string `json:"marketplace_name"`
	Message         string `json:"message"`
}

type codexMarketplaceUpgradeView struct {
	SelectedMarketplaces []string                           `json:"selected_marketplaces"`
	UpgradedRoots        []string                           `json:"upgraded_roots"`
	Errors               []codexMarketplaceUpgradeErrorView `json:"errors"`
}

// ---- wire shapes ----

type wirePluginSource struct {
	Type     string `json:"type"`
	Path     string `json:"path"`
	URL      string `json:"url"`
	RefName  string `json:"refName"`
	SHA      string `json:"sha"`
	Package  string `json:"package"`
	Version  string `json:"version"`
	Registry string `json:"registry"`
}

type wirePluginInterface struct {
	DisplayName       string   `json:"displayName"`
	ShortDescription  string   `json:"shortDescription"`
	LongDescription   string   `json:"longDescription"`
	DeveloperName     string   `json:"developerName"`
	Category          string   `json:"category"`
	Capabilities      []string `json:"capabilities"`
	WebsiteURL        string   `json:"websiteUrl"`
	PrivacyPolicyURL  string   `json:"privacyPolicyUrl"`
	TermsOfServiceURL string   `json:"termsOfServiceUrl"`
	DefaultPrompt     []string `json:"defaultPrompt"`
	BrandColor        string   `json:"brandColor"`
}

type wirePluginSummary struct {
	ID                               string               `json:"id"`
	Name                             string               `json:"name"`
	Version                          string               `json:"version"`
	LocalVersion                     string               `json:"localVersion"`
	Source                           wirePluginSource     `json:"source"`
	Installed                        bool                 `json:"installed"`
	InstalledAt                      *int64               `json:"installedAt"`
	Enabled                          bool                 `json:"enabled"`
	InstallPolicy                    string               `json:"installPolicy"`
	InstallPolicySource              *string              `json:"installPolicySource"`
	MustShowInstallationInterstitial *bool                `json:"mustShowInstallationInterstitial"`
	AuthPolicy                       string               `json:"authPolicy"`
	Availability                     string               `json:"availability"`
	DisabledReason                   *string              `json:"disabledReason"`
	EligiblePlanTypes                []string             `json:"eligiblePlanTypes"`
	Interface                        *wirePluginInterface `json:"interface"`
	Keywords                         []string             `json:"keywords"`
}

type wirePluginMarketplace struct {
	Name      string  `json:"name"`
	Path      *string `json:"path"`
	Interface *struct {
		DisplayName string `json:"displayName"`
	} `json:"interface"`
	Plugins []wirePluginSummary `json:"plugins"`
}

type wireMarketplaceLoadError struct {
	MarketplacePath string `json:"marketplacePath"`
	Message         string `json:"message"`
}

type wirePluginListResponse struct {
	Marketplaces          []wirePluginMarketplace    `json:"marketplaces"`
	MarketplaceLoadErrors []wireMarketplaceLoadError `json:"marketplaceLoadErrors"`
	FeaturedPluginIDs     []string                   `json:"featuredPluginIds"`
}

type wirePluginInstalledResponse struct {
	Marketplaces          []wirePluginMarketplace    `json:"marketplaces"`
	MarketplaceLoadErrors []wireMarketplaceLoadError `json:"marketplaceLoadErrors"`
}

type wirePluginSkill struct {
	Name             string  `json:"name"`
	Description      string  `json:"description"`
	ShortDescription *string `json:"shortDescription"`
	Enabled          bool    `json:"enabled"`
}

type wirePluginHook struct {
	Key       string `json:"key"`
	EventName string `json:"eventName"`
}

type wirePluginApp struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Category    *string `json:"category"`
	InstallURL  *string `json:"installUrl"`
}

type wirePluginScheduledTask struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type wirePluginDetail struct {
	MarketplaceName string                    `json:"marketplaceName"`
	MarketplacePath *string                   `json:"marketplacePath"`
	Summary         wirePluginSummary         `json:"summary"`
	ShareURL        *string                   `json:"shareUrl"`
	Description     *string                   `json:"description"`
	Skills          []wirePluginSkill         `json:"skills"`
	OnboardingSkill *wirePluginSkill          `json:"onboardingSkill"`
	Hooks           []wirePluginHook          `json:"hooks"`
	Apps            []wirePluginApp           `json:"apps"`
	MCPServers      []string                  `json:"mcpServers"`
	ScheduledTasks  []wirePluginScheduledTask `json:"scheduledTasks"`
}

type wirePluginReadResponse struct {
	Plugin wirePluginDetail `json:"plugin"`
}

type wirePluginSearchItem struct {
	Plugin          wirePluginSummary `json:"plugin"`
	MarketplaceName string            `json:"marketplaceName"`
	MarketplacePath *string           `json:"marketplacePath"`
}

type wirePluginSearchResponse struct {
	Data       []wirePluginSearchItem `json:"data"`
	NextCursor *string                `json:"nextCursor"`
}

type wirePluginInstallResponse struct {
	AuthPolicy      string          `json:"authPolicy"`
	AppsNeedingAuth []wirePluginApp `json:"appsNeedingAuth"`
}

type wireMarketplaceAddResponse struct {
	MarketplaceName string `json:"marketplaceName"`
	AlreadyAdded    bool   `json:"alreadyAdded"`
}

type wireMarketplaceUpgradeResponse struct {
	SelectedMarketplaces []string `json:"selectedMarketplaces"`
	UpgradedRoots        []string `json:"upgradedRoots"`
	Errors               []struct {
		MarketplaceName string `json:"marketplaceName"`
		Message         string `json:"message"`
	} `json:"errors"`
}

// ---- parsing ----

func parseCodexPluginList(raw json.RawMessage) (codexPluginsPayload, error) {
	var wire wirePluginListResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return codexPluginsPayload{}, fmt.Errorf("解析插件列表失败: %w", err)
	}
	out := codexPluginsPayload{
		Marketplaces:          make([]codexPluginMarketplaceView, 0, len(wire.Marketplaces)),
		Installed:             []codexPluginView{},
		MarketplaceLoadErrors: convertLoadErrors(wire.MarketplaceLoadErrors),
		FeaturedPluginIDs:     nonNilStrings(wire.FeaturedPluginIDs),
	}
	for _, m := range wire.Marketplaces {
		out.Marketplaces = append(out.Marketplaces, convertMarketplace(m))
	}
	return out, nil
}

func parseCodexPluginInstalled(raw json.RawMessage) (codexPluginsPayload, error) {
	var wire wirePluginInstalledResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return codexPluginsPayload{}, fmt.Errorf("解析已安装插件失败: %w", err)
	}
	out := codexPluginsPayload{
		Marketplaces:          make([]codexPluginMarketplaceView, 0, len(wire.Marketplaces)),
		Installed:             []codexPluginView{},
		MarketplaceLoadErrors: convertLoadErrors(wire.MarketplaceLoadErrors),
		FeaturedPluginIDs:     []string{},
	}
	seen := map[string]bool{}
	for _, m := range wire.Marketplaces {
		market := convertMarketplace(m)
		out.Marketplaces = append(out.Marketplaces, market)
		for _, p := range market.Plugins {
			if !p.Installed || seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			out.Installed = append(out.Installed, p)
		}
	}
	return out, nil
}

func parseCodexPluginSearch(raw json.RawMessage) (codexPluginSearchPayload, error) {
	var wire wirePluginSearchResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return codexPluginSearchPayload{}, fmt.Errorf("解析插件搜索结果失败: %w", err)
	}
	out := codexPluginSearchPayload{Items: make([]codexPluginSearchResultView, 0, len(wire.Data))}
	for _, item := range wire.Data {
		path := ptrString(item.MarketplacePath)
		out.Items = append(out.Items, codexPluginSearchResultView{
			Plugin:          convertPluginSummary(item.Plugin, item.MarketplaceName, path),
			MarketplaceName: item.MarketplaceName,
			MarketplacePath: path,
		})
	}
	if wire.NextCursor != nil {
		out.NextCursor = strings.TrimSpace(*wire.NextCursor)
	}
	return out, nil
}

func parseCodexPluginDetail(raw json.RawMessage) (codexPluginDetailPayload, error) {
	var wire wirePluginReadResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return codexPluginDetailPayload{}, fmt.Errorf("解析插件详情失败: %w", err)
	}
	d := wire.Plugin
	path := ptrString(d.MarketplacePath)
	plugin := convertPluginSummary(d.Summary, d.MarketplaceName, path)
	out := codexPluginDetailPayload{
		MarketplaceName: d.MarketplaceName,
		MarketplacePath: path,
		Plugin:          plugin,
		ShareURL:        ptrString(d.ShareURL),
		Description:     ptrString(d.Description),
		Skills:          make([]codexPluginSkillView, 0, len(d.Skills)),
		Hooks:           make([]codexPluginHookView, 0, len(d.Hooks)),
		Apps:            make([]codexPluginAppView, 0, len(d.Apps)),
		MCPServers:      nonNilStrings(d.MCPServers),
		ScheduledTasks:  make([]codexPluginScheduledTaskView, 0, len(d.ScheduledTasks)),
	}
	for _, sk := range d.Skills {
		out.Skills = append(out.Skills, convertSkill(sk))
	}
	if d.OnboardingSkill != nil {
		sk := convertSkill(*d.OnboardingSkill)
		out.OnboardingSkill = &sk
	}
	for _, h := range d.Hooks {
		out.Hooks = append(out.Hooks, codexPluginHookView{Key: h.Key, EventName: h.EventName})
	}
	for _, a := range d.Apps {
		out.Apps = append(out.Apps, convertApp(a))
	}
	for _, t := range d.ScheduledTasks {
		out.ScheduledTasks = append(out.ScheduledTasks, codexPluginScheduledTaskView{Key: t.Key, Name: t.Name})
	}
	return out, nil
}

func parseCodexPluginInstall(raw json.RawMessage) (codexPluginInstallView, error) {
	var wire wirePluginInstallResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return codexPluginInstallView{}, fmt.Errorf("解析插件安装结果失败: %w", err)
	}
	out := codexPluginInstallView{
		AuthPolicy:      wire.AuthPolicy,
		AppsNeedingAuth: make([]codexPluginAppView, 0, len(wire.AppsNeedingAuth)),
	}
	for _, a := range wire.AppsNeedingAuth {
		out.AppsNeedingAuth = append(out.AppsNeedingAuth, convertApp(a))
	}
	return out, nil
}

func parseCodexMarketplaceAdd(raw json.RawMessage) (wireMarketplaceAddResponse, error) {
	var wire wireMarketplaceAddResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return wireMarketplaceAddResponse{}, fmt.Errorf("解析市场添加结果失败: %w", err)
	}
	return wire, nil
}

func parseCodexMarketplaceUpgrade(raw json.RawMessage) (codexMarketplaceUpgradeView, error) {
	var wire wireMarketplaceUpgradeResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return codexMarketplaceUpgradeView{}, fmt.Errorf("解析市场升级结果失败: %w", err)
	}
	out := codexMarketplaceUpgradeView{
		SelectedMarketplaces: nonNilStrings(wire.SelectedMarketplaces),
		UpgradedRoots:        nonNilStrings(wire.UpgradedRoots),
		Errors:               make([]codexMarketplaceUpgradeErrorView, 0, len(wire.Errors)),
	}
	for _, e := range wire.Errors {
		out.Errors = append(out.Errors, codexMarketplaceUpgradeErrorView{
			MarketplaceName: e.MarketplaceName,
			Message:         e.Message,
		})
	}
	return out, nil
}

func convertMarketplace(w wirePluginMarketplace) codexPluginMarketplaceView {
	path := ptrString(w.Path)
	out := codexPluginMarketplaceView{
		Name:    w.Name,
		Path:    path,
		Plugins: make([]codexPluginView, 0, len(w.Plugins)),
	}
	if w.Interface != nil {
		out.DisplayName = strings.TrimSpace(w.Interface.DisplayName)
	}
	for _, p := range w.Plugins {
		out.Plugins = append(out.Plugins, convertPluginSummary(p, w.Name, path))
	}
	return out
}

func convertPluginSummary(w wirePluginSummary, marketplaceName, marketplacePath string) codexPluginView {
	out := codexPluginView{
		ID:                               w.ID,
		Name:                             w.Name,
		Version:                          w.Version,
		LocalVersion:                     w.LocalVersion,
		Installed:                        w.Installed,
		Enabled:                          w.Enabled,
		InstalledAt:                      w.InstalledAt,
		InstallPolicy:                    w.InstallPolicy,
		InstallPolicySource:              ptrString(w.InstallPolicySource),
		MustShowInstallationInterstitial: w.MustShowInstallationInterstitial,
		AuthPolicy:                       w.AuthPolicy,
		Availability:                     w.Availability,
		DisabledReason:                   ptrString(w.DisabledReason),
		EligiblePlanTypes:                optionalNonNilStrings(w.EligiblePlanTypes),
		Source: codexPluginSourceView{
			Type:     w.Source.Type,
			Path:     w.Source.Path,
			URL:      w.Source.URL,
			Ref:      w.Source.RefName,
			SHA:      w.Source.SHA,
			Package:  w.Source.Package,
			Version:  w.Source.Version,
			Registry: w.Source.Registry,
		},
		Keywords:        nonNilStrings(w.Keywords),
		MarketplaceName: marketplaceName,
		MarketplacePath: marketplacePath,
	}
	if w.Interface != nil {
		iv := &codexPluginInterfaceView{
			DisplayName:       w.Interface.DisplayName,
			ShortDescription:  w.Interface.ShortDescription,
			LongDescription:   w.Interface.LongDescription,
			DeveloperName:     w.Interface.DeveloperName,
			Category:          w.Interface.Category,
			Capabilities:      nonNilStrings(w.Interface.Capabilities),
			WebsiteURL:        w.Interface.WebsiteURL,
			PrivacyPolicyURL:  w.Interface.PrivacyPolicyURL,
			TermsOfServiceURL: w.Interface.TermsOfServiceURL,
			DefaultPrompt:     w.Interface.DefaultPrompt,
			BrandColor:        w.Interface.BrandColor,
		}
		if len(iv.DefaultPrompt) == 0 {
			iv.DefaultPrompt = nil
		}
		out.Interface = iv
	}
	return out
}

func convertSkill(w wirePluginSkill) codexPluginSkillView {
	return codexPluginSkillView{
		Name:             w.Name,
		Description:      w.Description,
		ShortDescription: ptrString(w.ShortDescription),
		Enabled:          w.Enabled,
	}
}

func convertApp(w wirePluginApp) codexPluginAppView {
	return codexPluginAppView{
		ID:          w.ID,
		Name:        w.Name,
		Description: ptrString(w.Description),
		Category:    ptrString(w.Category),
		InstallURL:  ptrString(w.InstallURL),
	}
}

func convertLoadErrors(in []wireMarketplaceLoadError) []codexMarketplaceLoadError {
	out := make([]codexMarketplaceLoadError, 0, len(in))
	for _, e := range in {
		out = append(out, codexMarketplaceLoadError{MarketplacePath: e.MarketplacePath, Message: e.Message})
	}
	return out
}

func ptrString(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func nonNilStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return append([]string(nil), in...)
}

func optionalNonNilStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	return append([]string(nil), in...)
}
