package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func testPluginSummary(id, name string, source map[string]any, installed bool, extra map[string]any) map[string]any {
	m := map[string]any{
		"id":                               id,
		"name":                             name,
		"version":                          "1.2.0",
		"localVersion":                     nil,
		"source":                           source,
		"installed":                        installed,
		"installedAt":                      nil,
		"enabled":                          installed,
		"installPolicy":                    "AVAILABLE",
		"installPolicySource":              nil,
		"mustShowInstallationInterstitial": nil,
		"authPolicy":                       "ON_INSTALL",
		"availability":                     "AVAILABLE",
		"disabledReason":                   nil,
		"eligiblePlanTypes":                nil,
		"interface":                        nil,
		"keywords":                         []any{},
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func extensionFixture() fakeCodexFixture {
	plugins := []any{
		testPluginSummary("sample@probe-market", "sample", map[string]any{"type": "local", "path": "/tmp/probe-market/plugins/sample"}, true, nil),
		testPluginSummary("modern@probe-market", "modern", map[string]any{"type": "local", "path": "/tmp/probe-market/plugins/old"}, true, map[string]any{
			"installedPath": "/tmp/probe-market/installed/modern",
		}),
		testPluginSummary("remoteonly@probe-market", "remoteonly", map[string]any{"type": "git", "url": "https://example.com/plugins.git"}, true, nil),
	}
	market := map[string]any{
		"name":      "probe-market",
		"path":      "/tmp/probe-market/.agents/plugins/marketplace.json",
		"interface": map[string]any{"displayName": "Probe Market"},
		"plugins":   plugins,
	}
	shareContext := map[string]any{
		"remotePluginId":        "plugins_123",
		"remoteVersion":         "1.0.0",
		"shareUrl":              "https://chatgpt.example/plugins/share/123",
		"discoverability":       "UNLISTED",
		"creatorName":           "Alice",
		"canPublishToWorkspace": true,
		"sharePrincipals": []any{
			map[string]any{"principalType": "user", "principalId": "u1", "name": "Alice", "role": "editor"},
			map[string]any{"principalType": "workspace", "principalId": "acc-1", "name": "Workspace", "role": "reader"},
		},
	}
	sharedPlugin := testPluginSummary("sample@workspace-shared-with-me", "sample", map[string]any{"type": "remote"}, true, map[string]any{
		"remotePluginId": "plugins_123",
		"shareContext":   shareContext,
	})
	appList := map[string]any{
		"data": []any{
			map[string]any{
				"id":                 "app-1",
				"name":               "Calendar",
				"description":        "Calendar app",
				"installUrl":         "https://chatgpt.com/apps/calendar/calendar",
				"isAccessible":       false,
				"isEnabled":          true,
				"pluginDisplayNames": []string{"sample"},
				"branding":           map[string]any{"category": "productivity"},
			},
			map[string]any{
				"id":                 "app-2",
				"name":               "Mail",
				"installUrl":         "https://chatgpt.com/apps/mail/mail",
				"isAccessible":       true,
				"isEnabled":          false,
				"pluginDisplayNames": []string{},
			},
		},
		"nextCursor": nil,
	}
	return fakeCodexFixture{
		Plugins: map[string]json.RawMessage{
			"plugin/list": mustJSON(map[string]any{
				"marketplaces":          []any{market},
				"marketplaceLoadErrors": []any{},
				"featuredPluginIds":     []any{},
			}),
			"plugin/installed": mustJSON(map[string]any{
				"marketplaces":          []any{market},
				"marketplaceLoadErrors": []any{},
			}),
			"plugin/share/list": mustJSON(map[string]any{
				"data": []any{
					map[string]any{
						"plugin":          sharedPlugin,
						"localPluginPath": "/tmp/probe-market/plugins/sample",
					},
				},
			}),
			"plugin/share/save": mustJSON(map[string]any{
				"remotePluginId":        "plugins_456",
				"shareUrl":              "https://chatgpt.example/plugins/share/456",
				"canPublishToWorkspace": true,
			}),
			"plugin/share/updateTargets": mustJSON(map[string]any{
				"discoverability": "LISTED",
				"principals": []any{
					map[string]any{"principalType": "user", "principalId": "u2", "name": "Bob", "role": "reader"},
				},
			}),
			"plugin/share/checkout": mustJSON(map[string]any{
				"remotePluginId":  "plugins_123",
				"pluginId":        "sample@codex-curated",
				"pluginName":      "sample",
				"pluginPath":      "/home/user/.agents/plugins/sample",
				"marketplaceName": "Personal",
				"marketplacePath": "/home/user/.agents/plugins/marketplace.json",
				"remoteVersion":   "1.0.0",
			}),
			"plugin/share/delete": mustJSON(map[string]any{}),
			"plugin/search":       mustJSON(map[string]any{"data": []any{}}),
			"app/list":            mustJSON(appList),
		},
		Unsupported: map[string]bool{},
	}
}

func TestParsePluginExtensions(t *testing.T) {
	f := extensionFixture()
	payload, err := parseCodexPluginList(f.Plugins["plugin/list"])
	if err != nil {
		t.Fatalf("parse list: %v", err)
	}
	plugins := payload.Marketplaces[0].Plugins
	if len(plugins) != 3 || plugins[1].InstalledPath != "/tmp/probe-market/installed/modern" {
		t.Fatalf("installedPath 未解析: %+v", plugins)
	}

	shares, err := parseCodexPluginShares(f.Plugins["plugin/share/list"])
	if err != nil {
		t.Fatalf("parse shares: %v", err)
	}
	if len(shares.Items) != 1 {
		t.Fatalf("share items = %+v", shares.Items)
	}
	item := shares.Items[0]
	if item.Plugin.MarketplaceName != "workspace-shared-with-me" || item.LocalPluginPath != "/tmp/probe-market/plugins/sample" {
		t.Fatalf("share item = %+v", item)
	}
	sc := item.Plugin.ShareContext
	if sc == nil || sc.RemotePluginID != "plugins_123" || sc.Discoverability != "UNLISTED" ||
		sc.ShareURL != "https://chatgpt.example/plugins/share/123" || sc.CanPublishToWorkspace == nil || !*sc.CanPublishToWorkspace {
		t.Fatalf("share context = %+v", sc)
	}
	if len(sc.SharePrincipals) != 2 || sc.SharePrincipals[0].Name != "Alice" || sc.SharePrincipals[1].PrincipalType != "workspace" {
		t.Fatalf("share principals = %+v", sc.SharePrincipals)
	}

	saved, err := parseCodexPluginShareSave(f.Plugins["plugin/share/save"])
	if err != nil || saved.RemotePluginID != "plugins_456" || saved.ShareURL == "" || saved.CanPublishToWorkspace == nil || !*saved.CanPublishToWorkspace {
		t.Fatalf("share save = %+v err=%v", saved, err)
	}
	targets, err := parseCodexPluginShareUpdateTargets(f.Plugins["plugin/share/updateTargets"])
	if err != nil || targets.Discoverability != "LISTED" || len(targets.Principals) != 1 || targets.Principals[0].Name != "Bob" {
		t.Fatalf("share targets = %+v err=%v", targets, err)
	}
	co, err := parseCodexPluginShareCheckout(f.Plugins["plugin/share/checkout"])
	if err != nil || co.MarketplaceName != "Personal" || co.PluginName != "sample" {
		t.Fatalf("share checkout = %+v err=%v", co, err)
	}

	apps, next, err := parseCodexAppListPage(f.Plugins["app/list"])
	if err != nil || next != "" || len(apps) != 2 {
		t.Fatalf("app list = %+v next=%q err=%v", apps, next, err)
	}
	if apps[0].ID != "app-1" || apps[0].Accessible || apps[0].Category != "productivity" || apps[0].InstallURL == "" {
		t.Fatalf("app-1 = %+v", apps[0])
	}
	if apps[1].ID != "app-2" || !apps[1].Accessible {
		t.Fatalf("app-2 = %+v", apps[1])
	}
}

func workspaceListResponse(ws string) json.RawMessage {
	userMarket := map[string]any{
		"name":      "user-market",
		"path":      "/tmp/user-market/.agents/plugins/marketplace.json",
		"interface": map[string]any{"displayName": "User Market"},
		"plugins":   []any{},
	}
	wsMarket := map[string]any{
		"name":      "ws-market",
		"path":      filepath.Join(ws, ".agents", "plugins", "marketplace.json"),
		"interface": map[string]any{"displayName": "Workspace Market"},
		"plugins": []any{
			testPluginSummary("wsp@ws-market", "wsp", map[string]any{
				"type": "local",
				"path": filepath.Join(ws, "plugins", "wsp"),
			}, false, nil),
		},
	}
	return mustJSON(map[string]any{
		"marketplaces":          []any{userMarket, wsMarket},
		"marketplaceLoadErrors": []any{},
		"featuredPluginIds":     []any{},
	})
}

func TestCodexPluginListWorkspaceAndSharedOrigins(t *testing.T) {
	srv, _ := newTestServer(t, "")
	ws := t.TempDir()
	if _, err := srv.d.Workspaces.Add(ws); err != nil {
		t.Fatalf("add workspace: %v", err)
	}
	fixture := extensionFixture()
	fixture.Plugins["plugin/list#cwd"] = workspaceListResponse(ws)
	fixture.Plugins["plugin/list#shared"] = mustJSON(map[string]any{
		"marketplaces": []any{
			map[string]any{
				"name":    "workspace-shared-with-me",
				"path":    nil,
				"plugins": []any{},
			},
		},
		"marketplaceLoadErrors": []any{},
		"featuredPluginIds":     []any{},
	})
	attachFakeCodex(t, srv, fixture)

	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins?cwd="+url.QueryEscape(ws), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET plugins cwd = %d: %s", rec.Code, rec.Body.String())
	}
	var payload codexPluginsPayload
	decodeBody(t, rec.Body.Bytes(), &payload)
	origins := map[string]string{}
	for _, m := range payload.Marketplaces {
		origins[m.Name] = m.Origin
	}
	if origins["user-market"] != "user" || origins["ws-market"] != "workspace" || origins["workspace-shared-with-me"] != "shared" {
		t.Fatalf("marketplace origins = %+v", origins)
	}

	rec = authedRecord(srv, http.MethodGet, "/api/codex/plugins?cwd=relative/path", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("relative cwd = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	unauthorized := t.TempDir()
	rec = authedRecord(srv, http.MethodGet, "/api/codex/plugins?cwd="+url.QueryEscape(unauthorized), "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unauthorized absolute cwd = %d, want 403: %s", rec.Code, rec.Body.String())
	}
}

func TestCodexPluginListUserMarketInsideWorkspaceStaysUser(t *testing.T) {
	srv, _ := newTestServer(t, "")
	ws := t.TempDir()
	if _, err := srv.d.Workspaces.Add(ws); err != nil {
		t.Fatalf("add workspace: %v", err)
	}
	inside := map[string]any{
		"name":      "user-local-in-ws",
		"path":      filepath.Join(ws, ".agents", "plugins", "marketplace.json"),
		"interface": map[string]any{"displayName": "User Local Market"},
		"plugins":   []any{},
	}
	list := mustJSON(map[string]any{
		"marketplaces":          []any{inside},
		"marketplaceLoadErrors": []any{},
		"featuredPluginIds":     []any{},
	})
	fixture := extensionFixture()
	fixture.Plugins["plugin/list"] = list
	fixture.Plugins["plugin/list#cwd"] = list
	attachFakeCodex(t, srv, fixture)

	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins?cwd="+url.QueryEscape(ws), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET plugins cwd = %d: %s", rec.Code, rec.Body.String())
	}
	var payload codexPluginsPayload
	decodeBody(t, rec.Body.Bytes(), &payload)
	if len(payload.Marketplaces) != 1 || payload.Marketplaces[0].Origin != "user" {
		t.Fatalf("user-level marketplace inside cwd should stay user: %+v", payload.Marketplaces)
	}
}

func TestCodexPluginListMainAuthPropagates(t *testing.T) {
	srv, _ := newTestServer(t, "")
	ws := t.TempDir()
	if _, err := srv.d.Workspaces.Add(ws); err != nil {
		t.Fatalf("add workspace: %v", err)
	}
	fixture := extensionFixture()
	fixture.Errors = map[string]string{
		"plugin/list#cwd": "chatgpt authentication required for plugin catalog",
	}
	attachFakeCodex(t, srv, fixture)
	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins?cwd="+url.QueryEscape(ws), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET plugins auth list = %d: %s", rec.Code, rec.Body.String())
	}
	var payload codexPluginsPayload
	decodeBody(t, rec.Body.Bytes(), &payload)
	if !payload.AuthRequired || len(payload.Marketplaces) != 1 {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestCodexPluginListBothAuthReturnsAuthRequired(t *testing.T) {
	srv, _ := newTestServer(t, "")
	ws := t.TempDir()
	if _, err := srv.d.Workspaces.Add(ws); err != nil {
		t.Fatalf("add workspace: %v", err)
	}
	fixture := extensionFixture()
	fixture.Errors = map[string]string{
		"plugin/list#cwd":  "chatgpt authentication required",
		"plugin/installed": "chatgpt authentication required",
	}
	attachFakeCodex(t, srv, fixture)
	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins?cwd="+url.QueryEscape(ws), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET plugins both auth = %d: %s", rec.Code, rec.Body.String())
	}
	var payload codexPluginsPayload
	decodeBody(t, rec.Body.Bytes(), &payload)
	if !payload.AuthRequired || len(payload.Marketplaces) != 0 || len(payload.Installed) != 0 {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestCodexPluginAuthFromStructuredErrorData(t *testing.T) {
	srv, _ := newTestServer(t, "")
	fixture := extensionFixture()
	fixture.Errors = map[string]string{"plugin/list#shared": "plugin catalog unavailable"}
	fixture.ErrorData = map[string]any{
		"plugin/list#shared": map[string]any{
			"codexErrorInfo": map[string]any{"type": "AuthRequired"},
		},
	}
	attachFakeCodex(t, srv, fixture)
	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET plugins structured auth = %d: %s", rec.Code, rec.Body.String())
	}
	var payload codexPluginsPayload
	decodeBody(t, rec.Body.Bytes(), &payload)
	if !payload.AuthRequired {
		t.Fatalf("structured auth data was not detected: %+v", payload)
	}
}

func TestPathWithinAnyCwdResolvesSymlinks(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	escape := filepath.Join(ws, "escape")
	if err := os.Symlink(outside, escape); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	aliasDir := t.TempDir()
	alias := filepath.Join(aliasDir, "ws-link")
	if err := os.Symlink(ws, alias); err != nil {
		t.Fatalf("symlink alias: %v", err)
	}

	if !pathWithinAnyCwd(filepath.Join(ws, ".agents", "plugins", "marketplace.json"), []string{ws}) {
		t.Fatal("工作区内不存在的市场路径应判为工作区")
	}
	if pathWithinAnyCwd(filepath.Join(escape, ".agents", "plugins", "marketplace.json"), []string{ws}) {
		t.Fatal("工作区内符号链接指向外部时不应判为工作区")
	}
	if !pathWithinAnyCwd(filepath.Join(alias, ".agents", "plugins", "marketplace.json"), []string{ws}) {
		t.Fatal("经别名符号链接访问工作区内的市场应判为工作区")
	}
}

func TestCodexPluginListSharedAuthDegrades(t *testing.T) {
	srv, _ := newTestServer(t, "")
	fixture := extensionFixture()
	fixture.Errors = map[string]string{"plugin/list#shared": "chatgpt authentication required for remote plugin catalog"}
	attachFakeCodex(t, srv, fixture)
	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET plugins = %d: %s", rec.Code, rec.Body.String())
	}
	var payload codexPluginsPayload
	decodeBody(t, rec.Body.Bytes(), &payload)
	if !payload.AuthRequired || len(payload.Marketplaces) != 1 {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestResolvePluginSharePath(t *testing.T) {
	srv, _ := newTestServer(t, "")
	attachFakeCodex(t, srv, extensionFixture())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cases := []struct {
		pluginID string
		remoteID string
		want     string
		wantErr  string
	}{
		{pluginID: "sample@probe-market", want: "/tmp/probe-market/plugins/sample"},
		{pluginID: "modern@probe-market", want: "/tmp/probe-market/installed/modern"},
		{pluginID: "remoteonly@probe-market", wantErr: "没有可分享的本地路径"},
		{pluginID: "unknown@probe-market", remoteID: "plugins_123", want: "/tmp/probe-market/plugins/sample"},
		{pluginID: "sample@workspace-shared-with-me", wantErr: "未在 Codex 插件列表中找到"},
		{pluginID: "unknown@probe-market", remoteID: "plugins_missing", wantErr: "未在 Codex 插件列表中找到"},
	}
	for _, c := range cases {
		got, err := srv.resolvePluginSharePath(ctx, nil, c.pluginID, c.remoteID)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("resolve(%s,%s) err=%v, want contains %q", c.pluginID, c.remoteID, err, c.wantErr)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("resolve(%s,%s) = %q err=%v, want %q", c.pluginID, c.remoteID, got, err, c.want)
		}
	}
}

func TestCodexPluginSharePathErrorSurvivesJob(t *testing.T) {
	srv, _ := newTestServer(t, "")
	attachFakeCodex(t, srv, extensionFixture())
	rec := authedRecord(srv, http.MethodPost, "/api/codex/plugins/share/save", `{"plugin_id":"remoteonly@probe-market"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share save start = %d: %s", rec.Code, rec.Body.String())
	}
	job := waitPluginJob(t, srv)
	if job.Phase != pluginJobError || !strings.Contains(job.Error, "没有可分享的本地路径") {
		t.Fatalf("share path job error = %+v", job)
	}
}

func TestCodexPluginShareHandlers(t *testing.T) {
	srv, _ := newTestServer(t, "")
	fixture := extensionFixture()
	attachFakeCodex(t, srv, fixture)

	// 分享列表
	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins/shares", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET shares = %d: %s", rec.Code, rec.Body.String())
	}
	var shares codexPluginSharesPayload
	decodeBody(t, rec.Body.Bytes(), &shares)
	if len(shares.Items) != 1 || shares.AuthRequired || shares.Items[0].Plugin.ShareContext == nil {
		t.Fatalf("shares payload = %+v", shares)
	}

	// 创建分享
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/share/save",
		`{"plugin_id":"sample@probe-market","discoverability":"UNLISTED","share_targets":[{"principal_type":"user","principal_id":"u1","role":"editor"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share save = %d: %s", rec.Code, rec.Body.String())
	}
	job := waitPluginJob(t, srv)
	if job.Phase != pluginJobDone || job.Message != "插件已分享" || job.RemotePluginID != "plugins_456" ||
		job.ShareURL != "https://chatgpt.example/plugins/share/456" || job.CanPublishToWorkspace == nil || !*job.CanPublishToWorkspace {
		t.Fatalf("share save job = %+v", job)
	}

	// 更新已有分享内容
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/share/save",
		`{"plugin_id":"sample@probe-market","remote_plugin_id":"plugins_123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share update = %d: %s", rec.Code, rec.Body.String())
	}
	if job = waitPluginJob(t, srv); job.Phase != pluginJobDone || job.Message != "分享已更新" {
		t.Fatalf("share update job = %+v", job)
	}

	// 修改可见范围与共享对象
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/share/targets",
		`{"remote_plugin_id":"plugins_123","discoverability":"LISTED","share_targets":[{"principal_type":"group","principal_id":"g1","role":"reader"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share targets = %d: %s", rec.Code, rec.Body.String())
	}
	if job = waitPluginJob(t, srv); job.Phase != pluginJobDone || job.Message != "分享权限已更新" {
		t.Fatalf("share targets job = %+v", job)
	}

	// 检出共享插件
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/share/checkout", `{"remote_plugin_id":"plugins_123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share checkout = %d: %s", rec.Code, rec.Body.String())
	}
	if job = waitPluginJob(t, srv); job.Phase != pluginJobDone || !strings.Contains(job.Message, "已检出「sample」") || job.MarketplaceName != "Personal" {
		t.Fatalf("share checkout job = %+v", job)
	}

	// 删除分享
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/share/delete", `{"remote_plugin_id":"plugins_123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share delete = %d: %s", rec.Code, rec.Body.String())
	}
	if job = waitPluginJob(t, srv); job.Phase != pluginJobDone || job.Message != "分享已删除" {
		t.Fatalf("share delete job = %+v", job)
	}

	// 参数校验
	cases := []struct{ path, body string }{
		{"/api/codex/plugins/share/save", `{"plugin_id":"bad"}`},
		{"/api/codex/plugins/share/save", `{"plugin_id":"sample@probe-market","discoverability":"LISTED"}`},
		{"/api/codex/plugins/share/save", `{"plugin_id":"sample@probe-market","remote_plugin_id":"plugins_123","discoverability":"PRIVATE"}`},
		{"/api/codex/plugins/share/save", `{"plugin_id":"sample@probe-market","share_targets":[{"principal_type":"workspace","principal_id":"w1","role":"reader"}]}`},
		{"/api/codex/plugins/share/save", `{"plugin_id":"sample@probe-market","share_targets":[{"principal_type":"user","principal_id":"u1","role":"owner"}]}`},
		{"/api/codex/plugins/share/targets", `{"remote_plugin_id":"plugins_123","discoverability":"BOGUS","share_targets":[]}`},
		{"/api/codex/plugins/share/targets", `{"remote_plugin_id":"plugins_123","discoverability":"UNLISTED","share_targets":[{"principal_type":"user","principal_id":"u 1","role":"reader"}]}`},
		{"/api/codex/plugins/share/checkout", `{}`},
		{"/api/codex/plugins/share/delete", `{"remote_plugin_id":"bad id"}`},
	}
	for _, c := range cases {
		rec := authedRecord(srv, http.MethodPost, c.path, c.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("POST %s %s = %d, want 400: %s", c.path, c.body, rec.Code, rec.Body.String())
		}
	}
}

func TestCodexPluginShareAuthError(t *testing.T) {
	srv, _ := newTestServer(t, "")
	fixture := extensionFixture()
	fixture.Errors = map[string]string{
		"plugin/share/list": "chatgpt authentication required for remote plugin catalog",
	}
	attachFakeCodex(t, srv, fixture)
	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins/shares", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET shares auth error = %d: %s", rec.Code, rec.Body.String())
	}
	var payload codexPluginSharesPayload
	decodeBody(t, rec.Body.Bytes(), &payload)
	if !payload.AuthRequired || len(payload.Items) != 0 {
		t.Fatalf("auth payload = %+v", payload)
	}

	fixture2 := extensionFixture()
	fixture2.Errors = map[string]string{"plugin/share/save": "chatgpt authentication required for remote plugin catalog"}
	srv2, _ := newTestServer(t, "")
	attachFakeCodex(t, srv2, fixture2)
	rec = authedRecord(srv2, http.MethodPost, "/api/codex/plugins/share/save", `{"plugin_id":"sample@probe-market"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share save auth error start = %d: %s", rec.Code, rec.Body.String())
	}
	job := waitPluginJob(t, srv2)
	if job.Phase != pluginJobError || !strings.Contains(job.Error, "需要先登录 ChatGPT 官方账号") {
		t.Fatalf("share save auth job = %+v", job)
	}
}

func TestCodexPluginRPCParamsAndCwds(t *testing.T) {
	srv, _ := newTestServer(t, "")
	ws := t.TempDir()
	realWS, err := filepath.EvalSymlinks(ws)
	if err != nil {
		t.Fatalf("eval workspace: %v", err)
	}
	if _, err := srv.d.Workspaces.Add(ws); err != nil {
		t.Fatalf("add workspace: %v", err)
	}
	logPath := filepath.Join(t.TempDir(), "rpc.jsonl")
	fixture := extensionFixture()
	fixture.RequestLog = logPath
	fixture.Plugins["plugin/list#cwd"] = workspaceListResponse(ws)
	attachFakeCodex(t, srv, fixture)

	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins?cwd="+url.QueryEscape(ws), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET plugins cwd = %d: %s", rec.Code, rec.Body.String())
	}
	rec = authedRecord(srv, http.MethodGet, "/api/codex/plugins/search?q=sam&cwd="+url.QueryEscape(ws), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET search cwd = %d: %s", rec.Code, rec.Body.String())
	}

	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/share/save",
		`{"plugin_id":"sample@probe-market","cwd":"`+ws+`","discoverability":"UNLISTED","share_targets":[{"principal_type":"user","principal_id":"u1","role":"editor"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share save create = %d: %s", rec.Code, rec.Body.String())
	}
	if job := waitPluginJob(t, srv); job.Phase != pluginJobDone {
		t.Fatalf("share save create job = %+v", job)
	}
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/share/save",
		`{"plugin_id":"sample@probe-market","remote_plugin_id":"plugins_123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share save update = %d: %s", rec.Code, rec.Body.String())
	}
	if job := waitPluginJob(t, srv); job.Phase != pluginJobDone {
		t.Fatalf("share save update job = %+v", job)
	}
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/share/targets",
		`{"remote_plugin_id":"plugins_123","discoverability":"LISTED","share_targets":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share targets = %d: %s", rec.Code, rec.Body.String())
	}
	if job := waitPluginJob(t, srv); job.Phase != pluginJobDone {
		t.Fatalf("share targets job = %+v", job)
	}
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/share/checkout", `{"remote_plugin_id":"plugins_123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share checkout = %d: %s", rec.Code, rec.Body.String())
	}
	if job := waitPluginJob(t, srv); job.Phase != pluginJobDone {
		t.Fatalf("share checkout job = %+v", job)
	}
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/share/delete", `{"remote_plugin_id":"plugins_123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("share delete = %d: %s", rec.Code, rec.Body.String())
	}
	if job := waitPluginJob(t, srv); job.Phase != pluginJobDone {
		t.Fatalf("share delete job = %+v", job)
	}

	logs := readRPCRequestLog(t, logPath)
	assertRPCHasStringListParam(t, logs, "plugin/list", "cwds", realWS)
	assertRPCHasStringListParam(t, logs, "plugin/installed", "cwds", realWS)
	assertRPCHasStringListParam(t, logs, "plugin/list", "marketplaceKinds", "shared-with-me")
	assertRPCHasStringListParam(t, logs, "plugin/search", "cwds", realWS)
	search := rpcByMethod(logs, "plugin/search")
	if len(search) != 1 || search[0]["searchTerm"] != "sam" {
		t.Fatalf("plugin/search params = %+v", search)
	}

	saves := rpcByMethod(logs, "plugin/share/save")
	if len(saves) != 2 {
		t.Fatalf("plugin/share/save calls = %+v", saves)
	}
	var create, update map[string]any
	for _, p := range saves {
		if _, ok := p["remotePluginId"]; ok {
			update = p
		} else {
			create = p
		}
	}
	if create == nil || update == nil {
		t.Fatalf("share save create/update = %+v / %+v", create, update)
	}
	if create["pluginPath"] != "/tmp/probe-market/plugins/sample" || create["discoverability"] != "UNLISTED" {
		t.Fatalf("share save create params = %+v", create)
	}
	targets, _ := create["shareTargets"].([]any)
	if len(targets) != 1 {
		t.Fatalf("share save create targets = %+v", create["shareTargets"])
	}
	target, _ := targets[0].(map[string]any)
	if target["principalType"] != "user" || target["principalId"] != "u1" || target["role"] != "editor" {
		t.Fatalf("share save target = %+v", target)
	}
	if update["remotePluginId"] != "plugins_123" || update["pluginPath"] != "/tmp/probe-market/plugins/sample" {
		t.Fatalf("share save update params = %+v", update)
	}
	if _, has := update["discoverability"]; has {
		t.Fatalf("更新已有分享不应发送 discoverability: %+v", update)
	}

	updateTargets := rpcByMethod(logs, "plugin/share/updateTargets")
	if len(updateTargets) != 1 || updateTargets[0]["remotePluginId"] != "plugins_123" || updateTargets[0]["discoverability"] != "LISTED" {
		t.Fatalf("updateTargets params = %+v", updateTargets)
	}
	if list, ok := updateTargets[0]["shareTargets"].([]any); !ok || len(list) != 0 {
		t.Fatalf("updateTargets 空 shareTargets 应发送 []: %+v", updateTargets[0])
	}
	checkout := rpcByMethod(logs, "plugin/share/checkout")
	if len(checkout) != 1 || checkout[0]["remotePluginId"] != "plugins_123" {
		t.Fatalf("checkout params = %+v", checkout)
	}
	del := rpcByMethod(logs, "plugin/share/delete")
	if len(del) != 1 || del[0]["remotePluginId"] != "plugins_123" {
		t.Fatalf("delete params = %+v", del)
	}
}

func TestCodexPluginAppsPagination(t *testing.T) {
	srv, _ := newTestServer(t, "")
	logPath := filepath.Join(t.TempDir(), "rpc.jsonl")
	fixture := extensionFixture()
	fixture.RequestLog = logPath
	fixture.AppListPages = []json.RawMessage{
		mustJSON(map[string]any{
			"data": []any{
				map[string]any{
					"id":         "app-1",
					"name":       "Calendar",
					"installUrl": "https://chatgpt.com/apps/calendar",
				},
			},
			"nextCursor": "next-1",
		}),
		mustJSON(map[string]any{
			"data": []any{
				map[string]any{
					"id":         "app-2",
					"name":       "Mail",
					"installUrl": "https://chatgpt.com/apps/mail",
				},
			},
			"nextCursor": nil,
		}),
	}
	attachFakeCodex(t, srv, fixture)

	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins/apps?ids=app-1,app-2", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET apps = %d: %s", rec.Code, rec.Body.String())
	}
	var payload codexPluginAppsPayload
	decodeBody(t, rec.Body.Bytes(), &payload)
	if len(payload.Apps) != 2 || payload.Apps[0].ID != "app-1" || payload.Apps[1].ID != "app-2" {
		t.Fatalf("apps payload = %+v", payload)
	}
	appCalls := rpcByMethod(readRPCRequestLog(t, logPath), "app/list")
	if len(appCalls) != 2 {
		t.Fatalf("app/list calls = %+v", appCalls)
	}
	if _, has := appCalls[0]["cursor"]; has {
		t.Fatalf("第一页不应带 cursor: %+v", appCalls[0])
	}
	if appCalls[1]["cursor"] != "next-1" {
		t.Fatalf("第二页 cursor = %+v", appCalls[1])
	}
}

type loggedRPCRequest struct {
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

func readRPCRequestLog(t *testing.T, path string) []loggedRPCRequest {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read request log: %v", err)
	}
	out := make([]loggedRPCRequest, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var req loggedRPCRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatalf("decode request log line %q: %v", line, err)
		}
		out = append(out, req)
	}
	return out
}

func rpcByMethod(logs []loggedRPCRequest, method string) []map[string]any {
	out := make([]map[string]any, 0)
	for _, req := range logs {
		if req.Method == method {
			out = append(out, req.Params)
		}
	}
	return out
}

func assertRPCHasStringListParam(t *testing.T, logs []loggedRPCRequest, method, key, want string) {
	t.Helper()
	for _, params := range rpcByMethod(logs, method) {
		list, _ := params[key].([]any)
		for _, item := range list {
			if s, _ := item.(string); s == want {
				return
			}
		}
	}
	t.Fatalf("%s 未发送 %s=%q: %+v", method, key, want, rpcByMethod(logs, method))
}

func TestCodexPluginAppsHandlers(t *testing.T) {
	srv, _ := newTestServer(t, "")
	attachFakeCodex(t, srv, extensionFixture())
	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins/apps?ids=app-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET apps = %d: %s", rec.Code, rec.Body.String())
	}
	var payload codexPluginAppsPayload
	decodeBody(t, rec.Body.Bytes(), &payload)
	if payload.AuthRequired || len(payload.Apps) != 1 || payload.Apps[0].ID != "app-1" || payload.Apps[0].Accessible {
		t.Fatalf("apps payload = %+v", payload)
	}

	// 未登录降级
	fixture := extensionFixture()
	fixture.Errors = map[string]string{"app/list": "chatgpt authentication required"}
	srv2, _ := newTestServer(t, "")
	attachFakeCodex(t, srv2, fixture)
	rec = authedRecord(srv2, http.MethodGet, "/api/codex/plugins/apps?ids=app-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET apps auth = %d: %s", rec.Code, rec.Body.String())
	}
	payload = codexPluginAppsPayload{}
	decodeBody(t, rec.Body.Bytes(), &payload)
	if !payload.AuthRequired || len(payload.Apps) != 0 {
		t.Fatalf("apps auth payload = %+v", payload)
	}

	// 旧版 Codex 不支持 app/list
	fixture = extensionFixture()
	fixture.Unsupported = map[string]bool{"app/list": true}
	srv3, _ := newTestServer(t, "")
	attachFakeCodex(t, srv3, fixture)
	rec = authedRecord(srv3, http.MethodGet, "/api/codex/plugins/apps", "")
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "不支持应用列表") {
		t.Fatalf("GET apps unsupported = %d: %s", rec.Code, rec.Body.String())
	}

	rec = authedRecord(srv, http.MethodGet, "/api/codex/plugins/apps?ids=bad%20id", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET apps bad id = %d", rec.Code)
	}
}
