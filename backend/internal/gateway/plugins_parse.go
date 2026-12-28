package gateway

import (
	"encoding/json"
	"fmt"
	"strings"
)

// 插件接口的展示形状（snake_case）与 Codex wire 的 camelCase 解析。
//
// 只透出界面需要的字段：插件图标/截图不转发（远程资源不外链），账号标识
// （creatorAccountUserId）也不带出去；分享上下文只保留展示、更新与删除所需的字段。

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

type codexPluginSharePrincipalView struct {
	PrincipalType string `json:"principal_type"`
	PrincipalID   string `json:"principal_id"`
	Name          string `json:"name,omitempty"`
	Role          string `json:"role"`
}

type codexPluginShareContextView struct {
	RemotePluginID        string                          `json:"remote_plugin_id"`
	RemoteVersion         string                          `json:"remote_version,omitempty"`
	ShareURL              string                          `json:"share_url,omitempty"`
	Discoverability       string                          `json:"discoverability,omitempty"`
	SharePrincipals       []codexPluginSharePrincipalView `json:"share_principals,omitempty"`
	CreatorName           string                          `json:"creator_name,omitempty"`
	CanPublishToWorkspace *bool                           `json:"can_publish_to_workspace,omitempty"`
}

type codexPluginView struct {
	ID                               string                       `json:"id"`
	Name                             string                       `json:"name"`
	Version                          string                       `json:"version,omitempty"`
	LocalVersion                     string                       `json:"local_version,omitempty"`
	Installed                        bool                         `json:"installed"`
	Enabled                          bool                         `json:"enabled"`
	InstalledAt                      *int64                       `json:"installed_at,omitempty"`
	InstallPolicy                    string                       `json:"install_policy"`
	InstallPolicySource              string                       `json:"install_policy_source,omitempty"`
	MustShowInstallationInterstitial *bool                        `json:"must_show_installation_interstitial,omitempty"`
	AuthPolicy                       string                       `json:"auth_policy"`
	Availability                     string                       `json:"availability"`
	DisabledReason                   string                       `json:"disabled_reason,omitempty"`
	EligiblePlanTypes                []string                     `json:"eligible_plan_types,omitempty"`
	Source                           codexPluginSourceView        `json:"source"`
	Interface                        *codexPluginInterfaceView    `json:"interface,omitempty"`
	Keywords                         []string                     `json:"keywords"`
	MarketplaceName                  string                       `json:"marketplace_name,omitempty"`
	MarketplacePath                  string                       `json:"marketplace_path,omitempty"`
	RemotePluginID                   string                       `json:"remote_plugin_id,omitempty"`
	InstalledPath                    string                       `json:"installed_path,omitempty"`
	ShareContext                     *codexPluginShareContextView `json:"share_context,omitempty"`
}

type codexPluginMarketplaceView struct {
	Name        string            `json:"name"`
	Path        string            `json:"path,omitempty"`
	DisplayName string            `json:"display_name,omitempty"`
	Origin      string            `json:"origin,omitempty"`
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
	AuthRequired          bool                         `json:"auth_required,omitempty"`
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

type codexPluginShareItemView struct {
	Plugin          codexPluginView `json:"plugin"`
	LocalPluginPath string          `json:"local_plugin_path,omitempty"`
}

type codexPluginSharesPayload struct {
	Items        []codexPluginShareItemView `json:"items"`
	AuthRequired bool                       `json:"auth_required,omitempty"`
}

type codexPluginShareSaveView struct {
	RemotePluginID        string `json:"remote_plugin_id"`
	ShareURL              string `json:"share_url,omitempty"`
	CanPublishToWorkspace *bool  `json:"can_publish_to_workspace,omitempty"`
}

type codexPluginShareTargetsView struct {
	Discoverability string                          `json:"discoverability"`
	Principals      []codexPluginSharePrincipalView `json:"principals"`
}

type codexPluginShareCheckoutView struct {
	RemotePluginID  string `json:"remote_plugin_id"`
	PluginID        string `json:"plugin_id"`
	PluginName      string `json:"plugin_name"`
	PluginPath      string `json:"plugin_path,omitempty"`
	MarketplaceName string `json:"marketplace_name"`
	MarketplacePath string `json:"marketplace_path,omitempty"`
	RemoteVersion   string `json:"remote_version,omitempty"`
}

type codexPluginAppStatusView struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Description        string   `json:"description,omitempty"`
	Category           string   `json:"category,omitempty"`
	InstallURL         string   `json:"install_url,omitempty"`
	Accessible         bool     `json:"accessible"`
	Enabled            bool     `json:"enabled"`
	PluginDisplayNames []string `json:"plugin_display_names,omitempty"`
}

type codexPluginAppsPayload struct {
	Apps         []codexPluginAppStatusView `json:"apps"`
	AuthRequired bool                       `json:"auth_required,omitempty"`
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

type wirePluginSharePrincipal struct {
	PrincipalType string `json:"principalType"`
	PrincipalID   string `json:"principalId"`
	Name          string `json:"name"`
	Role          string `json:"role"`
}

type wirePluginShareContext struct {
	RemotePluginID        string                     `json:"remotePluginId"`
	RemoteVersion         *string                    `json:"remoteVersion"`
	ShareURL              *string                    `json:"shareUrl"`
	Discoverability       *string                    `json:"discoverability"`
	SharePrincipals       []wirePluginSharePrincipal `json:"sharePrincipals"`
	CreatorName           *string                    `json:"creatorName"`
	CanPublishToWorkspace *bool                      `json:"canPublishToWorkspace"`
}

type wirePluginSummary struct {
	ID                               string                  `json:"id"`
	Name                             string                  `json:"name"`
	Version                          string                  `json:"version"`
	LocalVersion                     string                  `json:"localVersion"`
	RemotePluginID                   *string                 `json:"remotePluginId"`
	InstalledPath                    *string                 `json:"installedPath"`
	ShareContext                     *wirePluginShareContext `json:"shareContext"`
	Source                           wirePluginSource        `json:"source"`
	Installed                        bool                    `json:"installed"`
	InstalledAt                      *int64                  `json:"installedAt"`
	Enabled                          bool                    `json:"enabled"`
	InstallPolicy                    string                  `json:"installPolicy"`
	InstallPolicySource              *string                 `json:"installPolicySource"`
	MustShowInstallationInterstitial *bool                   `json:"mustShowInstallationInterstitial"`
	AuthPolicy                       string                  `json:"authPolicy"`
	Availability                     string                  `json:"availability"`
	DisabledReason                   *string                 `json:"disabledReason"`
	EligiblePlanTypes                []string                `json:"eligiblePlanTypes"`
	Interface                        *wirePluginInterface    `json:"interface"`
	Keywords                         []string                `json:"keywords"`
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

type wirePluginShareListItem struct {
	Plugin          wirePluginSummary `json:"plugin"`
	LocalPluginPath *string           `json:"localPluginPath"`
}

type wirePluginShareListResponse struct {
	Data []wirePluginShareListItem `json:"data"`
}

type wirePluginShareSaveResponse struct {
	RemotePluginID        string  `json:"remotePluginId"`
	ShareURL              *string `json:"shareUrl"`
	CanPublishToWorkspace *bool   `json:"canPublishToWorkspace"`
}

type wirePluginShareUpdateTargetsResponse struct {
	Discoverability string                     `json:"discoverability"`
	Principals      []wirePluginSharePrincipal `json:"principals"`
}

type wirePluginShareCheckoutResponse struct {
	RemotePluginID  string  `json:"remotePluginId"`
	PluginID        string  `json:"pluginId"`
	PluginName      string  `json:"pluginName"`
	PluginPath      string  `json:"pluginPath"`
	MarketplaceName string  `json:"marketplaceName"`
	MarketplacePath string  `json:"marketplacePath"`
	RemoteVersion   *string `json:"remoteVersion"`
}

type wireAppBranding struct {
	Category *string `json:"category"`
}

type wireAppMetadata struct {
	Categories []string `json:"categories"`
}

type wireAppInfo struct {
	ID                 string           `json:"id"`
	Name               string           `json:"name"`
	Description        *string          `json:"description"`
	InstallURL         *string          `json:"installUrl"`
	IsAccessible       bool             `json:"isAccessible"`
	IsEnabled          *bool            `json:"isEnabled"`
	PluginDisplayNames []string         `json:"pluginDisplayNames"`
	Branding           *wireAppBranding `json:"branding"`
	AppMetadata        *wireAppMetadata `json:"appMetadata"`
}

type wireAppListResponse struct {
	Data       []wireAppInfo `json:"data"`
	NextCursor *string       `json:"nextCursor"`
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
		RemotePluginID:  ptrString(w.RemotePluginID),
		InstalledPath:   ptrString(w.InstalledPath),
		ShareContext:    convertShareContext(w.ShareContext),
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

func convertShareContext(w *wirePluginShareContext) *codexPluginShareContextView {
	if w == nil {
		return nil
	}
	out := &codexPluginShareContextView{
		RemotePluginID:        strings.TrimSpace(w.RemotePluginID),
		RemoteVersion:         ptrString(w.RemoteVersion),
		ShareURL:              ptrString(w.ShareURL),
		Discoverability:       ptrString(w.Discoverability),
		CreatorName:           ptrString(w.CreatorName),
		CanPublishToWorkspace: w.CanPublishToWorkspace,
	}
	for _, p := range w.SharePrincipals {
		out.SharePrincipals = append(out.SharePrincipals, codexPluginSharePrincipalView{
			PrincipalType: p.PrincipalType,
			PrincipalID:   p.PrincipalID,
			Name:          p.Name,
			Role:          p.Role,
		})
	}
	if len(out.SharePrincipals) == 0 {
		out.SharePrincipals = nil
	}
	return out
}

func marketplaceNameFromPluginID(id string) string {
	if at := strings.LastIndex(id, "@"); at > 0 && at < len(id)-1 {
		return id[at+1:]
	}
	return ""
}

func parseCodexPluginShares(raw json.RawMessage) (codexPluginSharesPayload, error) {
	var wire wirePluginShareListResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return codexPluginSharesPayload{}, fmt.Errorf("解析插件分享列表失败: %w", err)
	}
	out := codexPluginSharesPayload{Items: make([]codexPluginShareItemView, 0, len(wire.Data))}
	for _, item := range wire.Data {
		market := marketplaceNameFromPluginID(item.Plugin.ID)
		out.Items = append(out.Items, codexPluginShareItemView{
			Plugin:          convertPluginSummary(item.Plugin, market, ""),
			LocalPluginPath: ptrString(item.LocalPluginPath),
		})
	}
	return out, nil
}

func parseCodexPluginShareSave(raw json.RawMessage) (codexPluginShareSaveView, error) {
	var wire wirePluginShareSaveResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return codexPluginShareSaveView{}, fmt.Errorf("解析插件分享结果失败: %w", err)
	}
	return codexPluginShareSaveView{
		RemotePluginID:        strings.TrimSpace(wire.RemotePluginID),
		ShareURL:              ptrString(wire.ShareURL),
		CanPublishToWorkspace: wire.CanPublishToWorkspace,
	}, nil
}

func parseCodexPluginShareUpdateTargets(raw json.RawMessage) (codexPluginShareTargetsView, error) {
	var wire wirePluginShareUpdateTargetsResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return codexPluginShareTargetsView{}, fmt.Errorf("解析分享权限结果失败: %w", err)
	}
	out := codexPluginShareTargetsView{
		Discoverability: wire.Discoverability,
		Principals:      make([]codexPluginSharePrincipalView, 0, len(wire.Principals)),
	}
	for _, p := range wire.Principals {
		out.Principals = append(out.Principals, codexPluginSharePrincipalView{
			PrincipalType: p.PrincipalType,
			PrincipalID:   p.PrincipalID,
			Name:          p.Name,
			Role:          p.Role,
		})
	}
	return out, nil
}

func parseCodexPluginShareCheckout(raw json.RawMessage) (codexPluginShareCheckoutView, error) {
	var wire wirePluginShareCheckoutResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return codexPluginShareCheckoutView{}, fmt.Errorf("解析分享检出结果失败: %w", err)
	}
	return codexPluginShareCheckoutView{
		RemotePluginID:  strings.TrimSpace(wire.RemotePluginID),
		PluginID:        strings.TrimSpace(wire.PluginID),
		PluginName:      strings.TrimSpace(wire.PluginName),
		PluginPath:      strings.TrimSpace(wire.PluginPath),
		MarketplaceName: strings.TrimSpace(wire.MarketplaceName),
		MarketplacePath: strings.TrimSpace(wire.MarketplacePath),
		RemoteVersion:   ptrString(wire.RemoteVersion),
	}, nil
}

func parseCodexAppListPage(raw json.RawMessage) ([]codexPluginAppStatusView, string, error) {
	var wire wireAppListResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, "", fmt.Errorf("解析应用列表失败: %w", err)
	}
	apps := make([]codexPluginAppStatusView, 0, len(wire.Data))
	for _, a := range wire.Data {
		apps = append(apps, convertAppStatus(a))
	}
	return apps, ptrString(wire.NextCursor), nil
}

func convertAppStatus(w wireAppInfo) codexPluginAppStatusView {
	category := ""
	if w.Branding != nil {
		category = ptrString(w.Branding.Category)
	}
	if category == "" && w.AppMetadata != nil && len(w.AppMetadata.Categories) > 0 {
		category = strings.TrimSpace(w.AppMetadata.Categories[0])
	}
	enabled := true
	if w.IsEnabled != nil {
		enabled = *w.IsEnabled
	}
	return codexPluginAppStatusView{
		ID:                 strings.TrimSpace(w.ID),
		Name:               strings.TrimSpace(w.Name),
		Description:        ptrString(w.Description),
		Category:           category,
		InstallURL:         ptrString(w.InstallURL),
		Accessible:         w.IsAccessible,
		Enabled:            enabled,
		PluginDisplayNames: nonNilStrings(w.PluginDisplayNames),
	}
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
