package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"codexui/backend/internal/codex"
)

// ---- 假 Codex app-server：给 gateway 的插件路由测试提供可编程 JSON-RPC ----

type fakeCodexFixture struct {
	Plugins      map[string]json.RawMessage `json:"plugins"`
	Unsupported  map[string]bool            `json:"unsupported"`
	Errors       map[string]string          `json:"errors,omitempty"`
	ErrorData    map[string]any             `json:"errorData,omitempty"`
	AppListPages []json.RawMessage          `json:"appListPages,omitempty"`
	RequestLog   string                     `json:"requestLog,omitempty"`
}

// TestFakeCodexAppServerHelper 仅在子进程里运行（GO_WANT_FAKE_CODEX_SERVER=1），
// 说 codex app-server 的 JSON-RPC，返回 fixture 里的结果。
func TestFakeCodexAppServerHelper(t *testing.T) {
	if os.Getenv("GO_WANT_FAKE_CODEX_SERVER") != "1" {
		return
	}
	raw, err := os.ReadFile(os.Getenv("FAKE_CODEX_FIXTURE"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "fixture:", err)
		os.Exit(1)
	}
	var fixture fakeCodexFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		fmt.Fprintln(os.Stderr, "fixture json:", err)
		os.Exit(1)
	}
	var listDoc map[string]any
	if rawList, ok := fixture.Plugins["plugin/list"]; ok {
		_ = json.Unmarshal(rawList, &listDoc)
	}
	appListPage := 0
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params map[string]any  `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || len(req.ID) == 0 {
			continue
		}
		if fixture.RequestLog != "" && req.Method != "initialize" {
			if line, err := json.Marshal(map[string]any{"method": req.Method, "params": req.Params}); err == nil {
				if f, err := os.OpenFile(fixture.RequestLog, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
					_, _ = f.Write(append(line, '\n'))
					_ = f.Close()
				}
			}
		}
		respond := func(v any) {
			b, _ := json.Marshal(map[string]any{"id": req.ID, "result": v})
			fmt.Fprintln(os.Stdout, string(b))
		}
		respondErrData := func(code int, msg string, data any) {
			payload := map[string]any{"code": code, "message": msg}
			if data != nil {
				payload["data"] = data
			}
			b, _ := json.Marshal(map[string]any{"id": req.ID, "error": payload})
			fmt.Fprintln(os.Stdout, string(b))
		}
		respondErr := func(code int, msg string) { respondErrData(code, msg, nil) }
		errorFor := func(key string) (string, any, bool) {
			if fixture.Errors == nil {
				return "", nil, false
			}
			msg, ok := fixture.Errors[key]
			if !ok || strings.TrimSpace(msg) == "" {
				return "", nil, false
			}
			var data any
			if fixture.ErrorData != nil {
				data = fixture.ErrorData[key]
			}
			return msg, data, true
		}
		if req.Method == "initialize" {
			respond(map[string]any{
				"userAgent":      "codex/0.180.0",
				"codexHome":      os.Getenv("CODEX_HOME"),
				"platformFamily": "unix",
				"platformOs":     "linux",
			})
			continue
		}
		if fixture.Unsupported[req.Method] {
			respondErr(-32601, "Method not found")
			continue
		}
		if req.Method == "config/value/write" {
			if keyPath, ok := req.Params["keyPath"].(string); ok {
				if enabled, ok := req.Params["value"].(bool); ok && listDoc != nil {
					if id, ok := pluginIDFromKeyPath(keyPath); ok {
						setEnabledInListDoc(listDoc, id, enabled)
					}
				}
			}
		}
		if req.Method == "plugin/list" {
			if kinds, ok := req.Params["marketplaceKinds"].([]any); ok {
				hasShared := false
				for _, k := range kinds {
					if s, _ := k.(string); s == "shared-with-me" {
						hasShared = true
					}
				}
				if hasShared {
					if msg, data, hasErr := errorFor("plugin/list#shared"); hasErr {
						respondErrData(-32600, msg, data)
						continue
					}
					if rawRes, ok := fixture.Plugins["plugin/list#shared"]; ok {
						respond(json.RawMessage(rawRes))
						continue
					}
					respond(map[string]any{
						"marketplaces":          []any{},
						"marketplaceLoadErrors": []any{},
						"featuredPluginIds":     []any{},
					})
					continue
				}
			}
			if cwds, ok := req.Params["cwds"].([]any); ok && len(cwds) > 0 {
				if msg, data, hasErr := errorFor("plugin/list#cwd"); hasErr {
					respondErrData(-32600, msg, data)
					continue
				}
				if rawRes, ok := fixture.Plugins["plugin/list#cwd"]; ok {
					respond(json.RawMessage(rawRes))
					continue
				}
			}
			if listDoc != nil {
				respond(listDoc)
				continue
			}
		}
		if msg, data, hasErr := errorFor(req.Method); hasErr {
			respondErrData(-32600, msg, data)
			continue
		}
		if req.Method == "app/list" && len(fixture.AppListPages) > 0 {
			idx := appListPage
			if idx >= len(fixture.AppListPages) {
				idx = len(fixture.AppListPages) - 1
			}
			appListPage++
			respond(json.RawMessage(fixture.AppListPages[idx]))
			continue
		}
		rawRes, ok := fixture.Plugins[req.Method]
		if !ok {
			respondErr(-32601, "Method not found")
			continue
		}
		respond(json.RawMessage(rawRes))
	}
	os.Exit(0)
}

func pluginIDFromKeyPath(keyPath string) (string, bool) {
	if !strings.HasPrefix(keyPath, "plugins.") || !strings.HasSuffix(keyPath, ".enabled") {
		return "", false
	}
	seg := strings.TrimSuffix(strings.TrimPrefix(keyPath, "plugins."), ".enabled")
	if strings.HasPrefix(seg, `"`) {
		unq, err := strconv.Unquote(seg)
		if err != nil {
			return "", false
		}
		seg = unq
	}
	return seg, seg != ""
}

func setEnabledInListDoc(doc map[string]any, pluginID string, enabled bool) {
	markets, _ := doc["marketplaces"].([]any)
	for _, m := range markets {
		mm, _ := m.(map[string]any)
		plugins, _ := mm["plugins"].([]any)
		for _, p := range plugins {
			pm, _ := p.(map[string]any)
			if pm["id"] == pluginID {
				pm["enabled"] = enabled
			}
		}
	}
}

func writeFakeCodexAppServer(t *testing.T, fixture fakeCodexFixture) (bin, fixtureFile string) {
	t.Helper()
	dir := t.TempDir()
	raw, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	fixtureFile = filepath.Join(dir, "fixture.json")
	if err := os.WriteFile(fixtureFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	bin = filepath.Join(dir, "fake-codex")
	script := "#!/bin/sh\nexec \"$FAKE_CODEX_TEST_BIN\" -test.run '^TestFakeCodexAppServerHelper$' -- \"$@\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GO_WANT_FAKE_CODEX_SERVER", "1")
	t.Setenv("FAKE_CODEX_TEST_BIN", os.Args[0])
	t.Setenv("FAKE_CODEX_FIXTURE", fixtureFile)
	return bin, fixtureFile
}

func attachFakeCodex(t *testing.T, srv *Server, fixture fakeCodexFixture) {
	t.Helper()
	bin, _ := writeFakeCodexAppServer(t, fixture)
	svc := codex.NewService(bin, t.TempDir())
	t.Cleanup(svc.Close)
	srv.d.Codex = svc
}

func samplePluginFixture() fakeCodexFixture {
	list := `{
		"marketplaces":[
			{
				"name":"probe-market",
				"path":"/tmp/probe-market/.agents/plugins/marketplace.json",
				"interface":{"displayName":"Probe Market"},
				"plugins":[
					{
						"id":"sample@probe-market","name":"sample","version":"1.2.0","localVersion":null,
						"source":{"type":"local","path":"/tmp/probe-market/plugins/sample"},
						"installed":false,"installedAt":null,"enabled":false,
						"installPolicy":"AVAILABLE","installPolicySource":null,
						"mustShowInstallationInterstitial":null,"authPolicy":"ON_INSTALL",
						"availability":"AVAILABLE","disabledReason":null,"eligiblePlanTypes":null,
						"interface":{"displayName":"Sample Plugin","shortDescription":"A sample","longDescription":"Long description","developerName":"Dev","category":"tools","capabilities":["skills"],"websiteUrl":"https://example.com/plugin","privacyPolicyUrl":"https://example.com/privacy","termsOfServiceUrl":"","defaultPrompt":null,"brandColor":null},
						"keywords":["sample"]
					},
					{
						"id":"installed@probe-market","name":"installed","version":"0.9.0","localVersion":"0.9.0",
						"source":{"type":"git","url":"https://example.com/plugins.git","path":null,"refName":"main","sha":null},
						"installed":true,"installedAt":1700000000,"enabled":true,
						"installPolicy":"AVAILABLE","installPolicySource":null,
						"mustShowInstallationInterstitial":null,"authPolicy":"ON_USE",
						"availability":"AVAILABLE","disabledReason":null,"eligiblePlanTypes":["plus"],
						"interface":null,"keywords":[]
					}
				]
			}
		],
		"marketplaceLoadErrors":[{"marketplacePath":"/tmp/bad/marketplace.json","message":"bad json"}],
		"featuredPluginIds":["sample@probe-market"]
	}`
	installed := `{
		"marketplaces":[
			{"name":"probe-market","path":"/tmp/probe-market/.agents/plugins/marketplace.json","interface":null,"plugins":[
				{"id":"installed@probe-market","name":"installed","version":"0.9.0","localVersion":"0.9.0","source":{"type":"git","url":"https://example.com/plugins.git","path":null,"refName":"main","sha":null},"installed":true,"installedAt":1700000000,"enabled":true,"installPolicy":"AVAILABLE","installPolicySource":null,"mustShowInstallationInterstitial":null,"authPolicy":"ON_USE","availability":"AVAILABLE","disabledReason":null,"eligiblePlanTypes":["plus"],"interface":null,"keywords":[]}
			]}
		],
		"marketplaceLoadErrors":[]
	}`
	read := `{"plugin":{
		"marketplaceName":"probe-market",
		"marketplacePath":"/tmp/probe-market/.agents/plugins/marketplace.json",
		"summary":{"id":"sample@probe-market","name":"sample","version":"1.2.0","localVersion":null,"source":{"type":"local","path":"/tmp/probe-market/plugins/sample"},"installed":false,"installedAt":null,"enabled":false,"installPolicy":"AVAILABLE","installPolicySource":null,"mustShowInstallationInterstitial":null,"authPolicy":"ON_INSTALL","availability":"AVAILABLE","disabledReason":null,"eligiblePlanTypes":null,"interface":null,"keywords":[]},
		"shareUrl":null,
		"description":"Long description",
		"skills":[{"name":"sample:hello","description":"Say hello","shortDescription":null,"interface":null,"path":null,"enabled":true}],
		"onboardingSkill":null,
		"hooks":[{"key":"h1","eventName":"preToolUse"}],
		"apps":[{"id":"app-1","name":"Example App","description":"desc","installUrl":"https://example.com/install","category":"tools"}],
		"appTemplates":[],
		"mcpServers":["probe-mcp"],
		"scheduledTasks":[{"key":"task-1","name":"Daily probe","prompt":"probe","schedule":{"type":"interval","minutes":60}}]
	}}`
	search := `{"data":[{"plugin":{"id":"sample@probe-market","name":"sample","version":"1.2.0","localVersion":null,"source":{"type":"local","path":"/tmp/probe-market/plugins/sample"},"installed":false,"installedAt":null,"enabled":false,"installPolicy":"AVAILABLE","installPolicySource":null,"mustShowInstallationInterstitial":null,"authPolicy":"ON_INSTALL","availability":"AVAILABLE","disabledReason":null,"eligiblePlanTypes":null,"interface":null,"keywords":[]},"marketplaceName":"probe-market","marketplacePath":"/tmp/probe-market/.agents/plugins/marketplace.json"}],"nextCursor":"cursor-2"}`
	return fakeCodexFixture{
		Plugins: map[string]json.RawMessage{
			"plugin/list":         json.RawMessage(list),
			"plugin/installed":    json.RawMessage(installed),
			"plugin/read":         json.RawMessage(read),
			"plugin/search":       json.RawMessage(search),
			"plugin/install":      json.RawMessage(`{"authPolicy":"ON_INSTALL","appsNeedingAuth":[{"id":"app-1","name":"Example App","description":"desc","installUrl":"https://example.com/install","category":"tools"}]}`),
			"plugin/uninstall":    json.RawMessage(`{}`),
			"plugin/reconcile":    json.RawMessage(`{"changedPlugins":[],"failedRemotePluginIds":[],"failedMaterializationRemotePluginIds":[]}`),
			"config/value/write":  json.RawMessage(`{"status":"ok","version":"v1","filePath":"/tmp/config.toml","overriddenMetadata":null}`),
			"marketplace/add":     json.RawMessage(`{"marketplaceName":"probe-market","installedRoot":"/tmp/probe-market","alreadyAdded":false}`),
			"marketplace/remove":  json.RawMessage(`{"marketplaceName":"probe-market","installedRoot":null}`),
			"marketplace/upgrade": json.RawMessage(`{"selectedMarketplaces":["probe-market"],"upgradedRoots":["/tmp/probe-market"],"errors":[]}`),
		},
		Unsupported: map[string]bool{},
	}
}

func decodeBody(t *testing.T, raw []byte, dst any) {
	t.Helper()
	if err := json.Unmarshal(raw, dst); err != nil {
		t.Fatalf("解析响应失败: %v\n%s", err, raw)
	}
}

func authedRecord(srv *Server, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func waitPluginJob(t *testing.T, srv *Server) pluginJobView {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var job *pluginJobView
	for time.Now().Before(deadline) {
		job = srv.pluginJobSnapshot()
		if job != nil && job.Phase != pluginJobRunning {
			return *job
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待插件任务结束超时: %+v", job)
	return pluginJobView{}
}

// ---- 解析单测 ----

func TestParseCodexPluginListAndInstalled(t *testing.T) {
	f := samplePluginFixture()
	payload, err := parseCodexPluginList(f.Plugins["plugin/list"])
	if err != nil {
		t.Fatalf("parse list: %v", err)
	}
	if len(payload.Marketplaces) != 1 || payload.Marketplaces[0].Name != "probe-market" || payload.Marketplaces[0].DisplayName != "Probe Market" {
		t.Fatalf("marketplaces = %+v", payload.Marketplaces)
	}
	if len(payload.MarketplaceLoadErrors) != 1 || payload.MarketplaceLoadErrors[0].Message != "bad json" {
		t.Fatalf("load errors = %+v", payload.MarketplaceLoadErrors)
	}
	if got := payload.Marketplaces[0].Plugins[0]; got.Interface == nil || got.Interface.DisplayName != "Sample Plugin" || got.Interface.Capabilities[0] != "skills" {
		t.Fatalf("plugin interface = %+v", got.Interface)
	} else if got.Source.Type != "local" || got.Source.Path == "" {
		t.Fatalf("plugin source = %+v", got.Source)
	} else if got.MarketplaceName != "probe-market" || got.MarketplacePath == "" {
		t.Fatalf("marketplace fields = %+v", got)
	}
	if got := payload.Marketplaces[0].Plugins[1]; got.Source.Ref != "main" || !got.Installed || !got.Enabled {
		t.Fatalf("git plugin = %+v", got)
	}
	installed, err := parseCodexPluginInstalled(f.Plugins["plugin/installed"])
	if err != nil {
		t.Fatalf("parse installed: %v", err)
	}
	if len(installed.Installed) != 1 || installed.Installed[0].ID != "installed@probe-market" {
		t.Fatalf("installed = %+v", installed.Installed)
	}
}

func TestParseCodexPluginDetailSearchAndMutations(t *testing.T) {
	f := samplePluginFixture()
	detail, err := parseCodexPluginDetail(f.Plugins["plugin/read"])
	if err != nil {
		t.Fatalf("parse detail: %v", err)
	}
	if detail.Plugin.ID != "sample@probe-market" || detail.Description != "Long description" {
		t.Fatalf("detail = %+v", detail)
	}
	if len(detail.Skills) != 1 || detail.Skills[0].Name != "sample:hello" ||
		len(detail.Hooks) != 1 || detail.Hooks[0].EventName != "preToolUse" ||
		len(detail.Apps) != 1 || detail.Apps[0].Name != "Example App" ||
		len(detail.MCPServers) != 1 || detail.MCPServers[0] != "probe-mcp" ||
		len(detail.ScheduledTasks) != 1 || detail.ScheduledTasks[0].Name != "Daily probe" {
		t.Fatalf("detail components = %+v", detail)
	}
	search, err := parseCodexPluginSearch(f.Plugins["plugin/search"])
	if err != nil {
		t.Fatalf("parse search: %v", err)
	}
	if len(search.Items) != 1 || search.Items[0].MarketplaceName != "probe-market" || search.NextCursor != "cursor-2" {
		t.Fatalf("search = %+v", search)
	}
	inst, err := parseCodexPluginInstall(f.Plugins["plugin/install"])
	if err != nil || len(inst.AppsNeedingAuth) != 1 || inst.AuthPolicy != "ON_INSTALL" {
		t.Fatalf("install = %+v err=%v", inst, err)
	}
	up, err := parseCodexMarketplaceUpgrade(f.Plugins["marketplace/upgrade"])
	if err != nil || len(up.SelectedMarketplaces) != 1 || len(up.UpgradedRoots) != 1 {
		t.Fatalf("upgrade = %+v err=%v", up, err)
	}
}

// ---- 路由鉴权 / 依赖 ----

func TestCodexPluginRoutesRequireAuth(t *testing.T) {
	srv, _ := newTestServer(t, "secret")
	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/codex/plugins"},
		{http.MethodGet, "/api/codex/plugins/detail?plugin=sample"},
		{http.MethodGet, "/api/codex/plugins/search?q=sample"},
		{http.MethodGet, "/api/codex/plugins/job"},
		{http.MethodPost, "/api/codex/plugins/install"},
		{http.MethodPost, "/api/codex/plugins/uninstall"},
		{http.MethodPost, "/api/codex/plugins/enabled"},
		{http.MethodPost, "/api/codex/plugins/marketplace"},
		{http.MethodGet, "/api/codex/plugins/shares"},
		{http.MethodGet, "/api/codex/plugins/apps"},
		{http.MethodPost, "/api/codex/plugins/share/save"},
		{http.MethodPost, "/api/codex/plugins/share/targets"},
		{http.MethodPost, "/api/codex/plugins/share/checkout"},
		{http.MethodPost, "/api/codex/plugins/share/delete"},
	}
	for _, rt := range routes {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(rt.method, rt.path, strings.NewReader(`{}`)))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s 无 token 应 401，实际 %d", rt.method, rt.path, rec.Code)
		}
	}
}

func TestCodexPluginRoutesNeedService(t *testing.T) {
	srv, _ := newTestServer(t, "")
	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/codex/plugins", ""},
		{http.MethodGet, "/api/codex/plugins/detail?plugin=sample", ""},
		{http.MethodGet, "/api/codex/plugins/search?q=x", ""},
		{http.MethodPost, "/api/codex/plugins/install", `{}`},
		{http.MethodPost, "/api/codex/plugins/uninstall", `{}`},
		{http.MethodPost, "/api/codex/plugins/enabled", `{}`},
		{http.MethodPost, "/api/codex/plugins/marketplace", `{}`},
		{http.MethodGet, "/api/codex/plugins/shares", ""},
		{http.MethodGet, "/api/codex/plugins/apps", ""},
		{http.MethodPost, "/api/codex/plugins/share/save", `{}`},
		{http.MethodPost, "/api/codex/plugins/share/targets", `{}`},
		{http.MethodPost, "/api/codex/plugins/share/checkout", `{}`},
		{http.MethodPost, "/api/codex/plugins/share/delete", `{}`},
	}
	for _, c := range cases {
		rec := authedRecord(srv, c.method, c.path, c.body)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s 未装配 Codex 应 503，实际 %d", c.method, c.path, rec.Code)
		}
	}
}

// ---- 端到端 handler + fake app-server ----

func TestCodexPluginHandlersWithFakeAppServer(t *testing.T) {
	srv, _ := newTestServer(t, "")
	attachFakeCodex(t, srv, samplePluginFixture())

	// 列表：市场 + 已安装 + 加载错误 + 任务空
	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET plugins = %d: %s", rec.Code, rec.Body.String())
	}
	var list codexPluginsPayload
	decodeBody(t, rec.Body.Bytes(), &list)
	if len(list.Marketplaces) != 1 || len(list.Installed) != 1 || list.Installed[0].ID != "installed@probe-market" {
		t.Fatalf("plugins payload = %+v", list)
	}
	if len(list.MarketplaceLoadErrors) != 1 || len(list.FeaturedPluginIDs) != 1 || list.Job != nil {
		t.Fatalf("plugins extras = %+v", list)
	}

	// 详情
	rec = authedRecord(srv, http.MethodGet, "/api/codex/plugins/detail?plugin=sample&marketplace_path=%2Ftmp%2Fprobe-market%2F.agents%2Fplugins%2Fmarketplace.json", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("detail = %d: %s", rec.Code, rec.Body.String())
	}
	var detail codexPluginDetailPayload
	decodeBody(t, rec.Body.Bytes(), &detail)
	if len(detail.Skills) != 1 || len(detail.Hooks) != 1 || len(detail.MCPServers) != 1 {
		t.Fatalf("detail payload = %+v", detail)
	}

	// 搜索
	rec = authedRecord(srv, http.MethodGet, "/api/codex/plugins/search?q=sample&limit=5", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("search = %d: %s", rec.Code, rec.Body.String())
	}
	var search codexPluginSearchPayload
	decodeBody(t, rec.Body.Bytes(), &search)
	if len(search.Items) != 1 || search.NextCursor != "cursor-2" {
		t.Fatalf("search payload = %+v", search)
	}

	// 安装 → 后台任务完成，带 apps_needing_auth
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/install",
		`{"plugin_name":"sample","marketplace_path":"/tmp/probe-market/.agents/plugins/marketplace.json"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("install = %d: %s", rec.Code, rec.Body.String())
	}
	var start struct {
		Job pluginJobView `json:"job"`
	}
	decodeBody(t, rec.Body.Bytes(), &start)
	if start.Job.Phase != pluginJobRunning {
		t.Fatalf("install start job = %+v", start.Job)
	}
	job := waitPluginJob(t, srv)
	if job.Phase != pluginJobDone || len(job.AppsNeedingAuth) != 1 || job.Warning == "" {
		t.Fatalf("install job = %+v", job)
	}

	// 启停：config/value/write 后 plugin/list 必须确认新状态；先停用 installed 插件
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/enabled", `{"plugin_id":"installed@probe-market","enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable = %d: %s", rec.Code, rec.Body.String())
	}
	job = waitPluginJob(t, srv)
	if job.Phase != pluginJobDone || job.Message != "插件已停用" {
		t.Fatalf("disable job = %+v", job)
	}
	rec = authedRecord(srv, http.MethodGet, "/api/codex/plugins", "")
	var afterDisable codexPluginsPayload
	decodeBody(t, rec.Body.Bytes(), &afterDisable)
	if len(afterDisable.Marketplaces[0].Plugins) != 2 || afterDisable.Marketplaces[0].Plugins[1].Enabled {
		t.Fatalf("disable 未写入/反映到列表: %+v", afterDisable.Marketplaces[0].Plugins)
	}

	// 卸载
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/uninstall", `{"plugin_id":"sample@probe-market"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("uninstall = %d: %s", rec.Code, rec.Body.String())
	}
	if job = waitPluginJob(t, srv); job.Phase != pluginJobDone || job.Message != "插件已卸载" {
		t.Fatalf("uninstall job = %+v", job)
	}

	// 市场添加 / 刷新 / 移除
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/marketplace", `{"action":"add","source":"/tmp/probe-market"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("market add = %d: %s", rec.Code, rec.Body.String())
	}
	if job = waitPluginJob(t, srv); job.Phase != pluginJobDone || job.MarketplaceName != "probe-market" {
		t.Fatalf("market add job = %+v", job)
	}
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/marketplace", `{"action":"upgrade","name":"probe-market"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("market upgrade = %d: %s", rec.Code, rec.Body.String())
	}
	if job = waitPluginJob(t, srv); job.Phase != pluginJobDone || !strings.Contains(job.Message, "市场刷新完成") {
		t.Fatalf("market upgrade job = %+v", job)
	}
	rec = authedRecord(srv, http.MethodPost, "/api/codex/plugins/marketplace", `{"action":"remove","name":"probe-market"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("market remove = %d: %s", rec.Code, rec.Body.String())
	}
	if job = waitPluginJob(t, srv); job.Phase != pluginJobDone || job.Message != "市场已移除" {
		t.Fatalf("market remove job = %+v", job)
	}

	// job 状态端点
	rec = authedRecord(srv, http.MethodGet, "/api/codex/plugins/job", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("job endpoint = %d", rec.Code)
	}
	var jobView struct {
		Job *pluginJobView `json:"job"`
	}
	decodeBody(t, rec.Body.Bytes(), &jobView)
	if jobView.Job == nil || jobView.Job.Phase != pluginJobDone {
		t.Fatalf("job endpoint payload = %+v", jobView)
	}
}

func TestCodexPluginValidationErrors(t *testing.T) {
	srv, _ := newTestServer(t, "")
	attachFakeCodex(t, srv, samplePluginFixture())
	cases := []struct{ path, body string }{
		{"/api/codex/plugins/install", `{"plugin_name":"sample"}`},
		{"/api/codex/plugins/install", `{"plugin_name":"sample","marketplace_path":"relative/path"}`},
		{"/api/codex/plugins/install", `{"plugin_name":"sample","marketplace_path":"/abs","remote_marketplace_name":"m"}`},
		{"/api/codex/plugins/uninstall", `{"plugin_id":"bad"}`},
		{"/api/codex/plugins/enabled", `{"plugin_id":"sample@probe-market"}`},
		{"/api/codex/plugins/marketplace", `{"action":"add","source":"./relative"}`},
		{"/api/codex/plugins/marketplace", `{"action":"remove","name":""}`},
		{"/api/codex/plugins/marketplace", `{"action":"unknown"}`},
		{"/api/codex/plugins/install", `{`},
	}
	for _, c := range cases {
		rec := authedRecord(srv, http.MethodPost, c.path, c.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("POST %s %s = %d, want 400 (body=%s)", c.path, c.body, rec.Code, rec.Body.String())
		}
	}
	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins/detail?plugin=sample", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("detail missing source = %d", rec.Code)
	}
	rec = authedRecord(srv, http.MethodGet, "/api/codex/plugins/search?q=x&limit=0", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("search bad limit = %d", rec.Code)
	}
}

func TestCodexPluginUnsupportedVersionMessage(t *testing.T) {
	srv, _ := newTestServer(t, "")
	fixture := samplePluginFixture()
	fixture.Unsupported = map[string]bool{"plugin/list": true, "plugin/installed": true}
	attachFakeCodex(t, srv, fixture)
	rec := authedRecord(srv, http.MethodGet, "/api/codex/plugins", "")
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("code = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "当前 Codex 版本不支持插件管理，请在部署页升级 Codex") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestRedactPluginDiagnostics(t *testing.T) {
	got := redactPluginDiagnostics("clone https://credential@example.com/repo.git failed")
	if strings.Contains(got, "credential@") {
		t.Fatalf("URL 凭据未脱敏: %q", got)
	}
	if !strings.Contains(got, "https://***@example.com/repo.git") {
		t.Fatalf("脱敏后格式不对: %q", got)
	}
	if plain := "plain /tmp/path error"; redactPluginDiagnostics(plain) != plain {
		t.Fatalf("普通文本不应被改: %q", redactPluginDiagnostics(plain))
	}
}

func TestPluginJobSingleSlotAndError(t *testing.T) {
	srv, _ := newTestServer(t, "")
	started := make(chan struct{})
	release := make(chan struct{})
	job, err := srv.startPluginJob("install", "sample", func(ctx context.Context) (*pluginJobResult, error) {
		close(started)
		<-release
		return &pluginJobResult{Message: "插件已安装"}, nil
	})
	if err != nil || job.Phase != pluginJobRunning {
		t.Fatalf("start job = %+v err=%v", job, err)
	}
	<-started
	if _, err := srv.startPluginJob("uninstall", "sample", func(context.Context) (*pluginJobResult, error) {
		return &pluginJobResult{}, nil
	}); !errors.Is(err, errPluginBusy) {
		t.Fatalf("并发任务应返回 errPluginBusy，实际 %v", err)
	}
	close(release)
	if done := waitPluginJob(t, srv); done.Phase != pluginJobDone || done.Message != "插件已安装" {
		t.Fatalf("completed job = %+v", done)
	}
	// 失败任务：错误映射为可读文案
	job, err = srv.startPluginJob("install", "bad", func(context.Context) (*pluginJobResult, error) {
		return nil, errors.New("rpc failed")
	})
	if err != nil || job.Phase != pluginJobRunning {
		t.Fatalf("start failing job = %+v err=%v", job, err)
	}
	if failed := waitPluginJob(t, srv); failed.Phase != pluginJobError || !strings.Contains(failed.Error, "插件操作失败") {
		t.Fatalf("failed job = %+v", failed)
	}
}
