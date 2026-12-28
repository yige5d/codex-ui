package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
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
	if err != nil || co.MarketplaceName != "Personal" || co.PluginName != "sample" || co.RemoteVersion != "1.0.0" {
		t.Fatalf("share checkout = %+v err=%v", co, err)
	}

	apps, next, err := parseCodexAppListPage(f.Plugins["app/list"])
	if err != nil || next != "" || len(apps) != 2 {
		t.Fatalf("app list = %+v next=%q err=%v", apps, next, err)
	}
	if apps[0].ID != "app-1" || apps[0].Accessible || !apps[0].Enabled || apps[0].Category != "productivity" || apps[0].InstallURL == "" {
		t.Fatalf("app-1 = %+v", apps[0])
	}
	if apps[1].ID != "app-2" || !apps[1].Accessible || apps[1].Enabled {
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
