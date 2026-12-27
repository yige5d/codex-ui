package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"codexui/backend/internal/agent/manager"
	"codexui/backend/internal/codexbin"
	"codexui/backend/internal/settings"
)

// fakeDeploy 实现 CodexRuntimeDeployer：网关测试不碰网络、不碰真实版本目录。
type fakeDeploy struct {
	status     codexbin.Status
	check      codexbin.CheckResult
	checkErr   error
	installErr error
	activeErr  error
	installed  []string
	cancelled  int
	cleared    int
	clearErr   error
	deleted    []string
	deleteErr  error
	// onDelete 在真正删除前调用，用来断言「进程已经结束」这个顺序。
	onDelete  func()
	activated []string
	sources   []string
}

func (f *fakeDeploy) Status() codexbin.Status { return f.status }

func (f *fakeDeploy) Check(context.Context) (codexbin.CheckResult, error) {
	return f.check, f.checkErr
}

func (f *fakeDeploy) StartInstall(version, source string) error {
	if f.installErr != nil {
		return f.installErr
	}
	f.installed = append(f.installed, version+"@"+source)
	return nil
}

func (f *fakeDeploy) CancelInstall() error {
	f.cancelled++
	return nil
}

func (f *fakeDeploy) ClearJob() error {
	if f.clearErr != nil {
		return f.clearErr
	}
	f.cleared++
	// 真实现清完记录后 Status 里就没有 job 了；fake 跟着一起变，前端断言才对得上。
	f.status.Job = nil
	return nil
}

func (f *fakeDeploy) Delete(version string) error {
	if f.onDelete != nil {
		f.onDelete()
	}
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deleted = append(f.deleted, version)
	return nil
}

func (f *fakeDeploy) SetActive(version string) error {
	if f.activeErr != nil {
		return f.activeErr
	}
	f.activated = append(f.activated, version)
	f.status.Active = version
	return nil
}

func (f *fakeDeploy) SetSource(source string) error {
	f.sources = append(f.sources, source)
	f.status.Source = source
	return nil
}

func withDeploy(t *testing.T, f *fakeDeploy) *Server {
	t.Helper()
	srv, _ := newTestServer(t, "secret")
	srv.d.CodexRuntime = f
	return srv
}

func authedRequest(method, path, body string) *http.Request {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	req.Header.Set("Authorization", "Bearer secret")
	return req
}

func TestCodexRuntimeRoutesRequireToken(t *testing.T) {
	srv := withDeploy(t, &fakeDeploy{})
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/codex/runtime/status"},
		{http.MethodPost, "/api/codex/runtime/check"},
		{http.MethodPost, "/api/codex/runtime/install"},
		{http.MethodPost, "/api/codex/runtime/cancel"},
		{http.MethodPost, "/api/codex/runtime/job/clear"},
		{http.MethodDelete, "/api/codex/runtime/version"},
		{http.MethodPost, "/api/codex/runtime/active"},
		{http.MethodPost, "/api/codex/runtime/source"},
	} {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(route.method, route.path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s 无 token 应 401，实际 %d", route.method, route.path, rec.Code)
		}
	}
}

// Deprecated /api/claude/* 兼容别名仍指向同一组 handler（旧缓存前端/脚本）。
func TestCodexRuntimeRoutesAliasStillWorks(t *testing.T) {
	f := &fakeDeploy{status: codexbin.Status{Active: "2.1.325"}}
	srv := withDeploy(t, f)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodGet, "/api/claude/status", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("旧别名 GET /api/claude/status 应 200，实际 %d", rec.Code)
	}
	var got codexbin.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if got.Active != "2.1.325" {
		t.Fatalf("旧别名返回状态不符: %+v", got)
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/claude/active", `{"version":"2.1.311"}`))
	if rec.Code != http.StatusOK || len(f.activated) != 1 || f.activated[0] != "2.1.311" {
		t.Fatalf("旧别名 POST /api/claude/active 未生效: code=%d activated=%v", rec.Code, f.activated)
	}
}

func TestCodexRuntimeStatusShape(t *testing.T) {
	srv := withDeploy(t, &fakeDeploy{status: codexbin.Status{
		Platform: "linux-x64",
		Dir:      "/data/claude/versions",
		Installed: []codexbin.Version{
			{Version: "2.1.325", Path: "/data/claude/versions/2.1.325/claude", Size: 365842960},
		},
		Active: "2.1.325",
		Source: codexbin.SourceNpmmirror,
		Latest: "2.1.325",
	}})
	srv.d.Manager.(*fakeMgr).using = map[string][]string{"/data/claude/versions/2.1.325/claude": {"sess-1"}}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodGet, "/api/codex/runtime/status", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body=%s", rec.Code, rec.Body.String())
	}
	var got codexbin.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if got.Platform != "linux-x64" || got.Active != "2.1.325" || len(got.Installed) != 1 {
		t.Fatalf("状态不符: %+v", got)
	}
	// in_use 由网关从 manager 现算：codexbin 不认识会话。
	if got.Installed[0].InUse != 1 {
		t.Fatalf("in_use 应为 1，实际 %d", got.Installed[0].InUse)
	}
}

func TestCodexRuntimeInstallPassesVersionAndSource(t *testing.T) {
	f := &fakeDeploy{}
	srv := withDeploy(t, f)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/install", `{"version":"2.1.325","source":"official"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body=%s", rec.Code, rec.Body.String())
	}
	if len(f.installed) != 1 || f.installed[0] != "2.1.325@official" {
		t.Fatalf("安装请求未透传: %v", f.installed)
	}
}

func TestCodexRuntimeInstallConflictAndBadRequest(t *testing.T) {
	f := &fakeDeploy{installErr: codexbin.ErrBusy}
	srv := withDeploy(t, f)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/install", `{"version":"2.1.325"}`))
	if rec.Code != http.StatusConflict {
		t.Fatalf("已有任务应 409，实际 %d", rec.Code)
	}

	f.installErr = nil
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/install", `{}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("空版本号应 400，实际 %d", rec.Code)
	}
}

func TestCodexRuntimeCancel(t *testing.T) {
	f := &fakeDeploy{}
	srv := withDeploy(t, f)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/cancel", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("取消失败: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if f.cancelled != 1 {
		t.Fatalf("取消未透传: %d", f.cancelled)
	}
}

func TestCodexRuntimeJobClear(t *testing.T) {
	f := &fakeDeploy{}
	srv := withDeploy(t, f)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/job/clear", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("清除失败: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if f.cleared != 1 {
		t.Fatalf("清除未透传: %d", f.cleared)
	}
}

// 任务还在跑时不放开：那条进度是「取消安装」的载体，抹掉它等于让一次仍在进行的
// 下载在界面上彻底消失。
func TestCodexRuntimeJobClearRejectsRunning(t *testing.T) {
	f := &fakeDeploy{clearErr: codexbin.ErrBusy}
	srv := withDeploy(t, f)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/job/clear", ""))
	if rec.Code != http.StatusConflict {
		t.Fatalf("进行中的任务应 409，实际 %d", rec.Code)
	}
}

func TestCodexRuntimeDeleteVersion(t *testing.T) {
	f := &fakeDeploy{status: codexbin.Status{Installed: []codexbin.Version{
		{Version: "2.1.325", Path: "/data/versions/2.1.325/claude"},
		{Version: "2.1.324", Path: "/data/versions/2.1.324/claude"},
	}}}
	srv := withDeploy(t, f)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/codex/runtime/version?version=2.1.324", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("删除失败: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(f.deleted) != 1 || f.deleted[0] != "2.1.324" {
		t.Fatalf("删除请求未透传: %v", f.deleted)
	}
}

// 旧版本还有会话在跑时，删除要先把这些进程结束掉，再删二进制：
// 只删目录会让进程继续跑一份已经不存在的文件。
func TestCodexRuntimeDeleteVersionStopsSessionsFirst(t *testing.T) {
	f := &fakeDeploy{status: codexbin.Status{Installed: []codexbin.Version{
		{Version: "2.1.324", Path: "/data/versions/2.1.324/claude"},
	}}}
	srv := withDeploy(t, f)
	mgr := srv.d.Manager.(*fakeMgr)
	mgr.using = map[string][]string{"/data/versions/2.1.324/claude": {"sess-a", "sess-b"}}
	f.onDelete = func() {
		if len(mgr.closed) != 2 {
			t.Fatalf("删二进制时还有 %d 个会话没结束: %v", 2-len(mgr.closed), mgr.closed)
		}
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/codex/runtime/version?version=2.1.324", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("删除失败: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(f.deleted) != 1 || f.deleted[0] != "2.1.324" {
		t.Fatalf("删除请求未透传: %v", f.deleted)
	}
	if len(mgr.closed) != 2 || mgr.closed[0] != "sess-a" || mgr.closed[1] != "sess-b" {
		t.Fatalf("应结束使用该版本的两个会话: %v", mgr.closed)
	}
}

// 生效版本不能删。这一步要挡在结束进程之前：注定失败的删除不该打断对话。
func TestCodexRuntimeDeleteActiveDoesNotStopSessions(t *testing.T) {
	f := &fakeDeploy{status: codexbin.Status{
		Installed: []codexbin.Version{{Version: "2.1.324", Path: "/data/versions/2.1.324/claude"}},
		Active:    "2.1.324",
	}}
	srv := withDeploy(t, f)
	mgr := srv.d.Manager.(*fakeMgr)
	mgr.using = map[string][]string{"/data/versions/2.1.324/claude": {"sess-a"}}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/codex/runtime/version?version=2.1.324", ""))
	if rec.Code != http.StatusConflict {
		t.Fatalf("生效版本应 409，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if len(f.deleted) != 0 || len(mgr.closed) != 0 {
		t.Fatalf("不应删除、也不应结束会话: deleted=%v closed=%v", f.deleted, mgr.closed)
	}
}

func TestCodexRuntimeDeleteVersionActiveOrMissing(t *testing.T) {
	f := &fakeDeploy{
		status: codexbin.Status{
			Installed: []codexbin.Version{{Version: "2.1.325", Path: "/data/versions/2.1.325/claude"}},
			Active:    "2.1.325",
		},
	}
	srv := withDeploy(t, f)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/codex/runtime/version?version=2.1.325", ""))
	if rec.Code != http.StatusConflict {
		t.Fatalf("生效版本应 409，实际 %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/codex/runtime/version?version=9.9.9", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未安装版本应 404，实际 %d", rec.Code)
	}
}

func TestCodexRuntimeActivateAndSource(t *testing.T) {
	f := &fakeDeploy{}
	srv := withDeploy(t, f)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/active", `{"version":"2.1.311"}`))
	if rec.Code != http.StatusOK || len(f.activated) != 1 || f.activated[0] != "2.1.311" {
		t.Fatalf("切换版本未生效: code=%d activated=%v", rec.Code, f.activated)
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/source", `{"source":"official"}`))
	if rec.Code != http.StatusOK || len(f.sources) != 1 || f.sources[0] != "official" {
		t.Fatalf("切换源未生效: code=%d sources=%v", rec.Code, f.sources)
	}
}

func TestCodexRuntimeDeployDisabledReturns503(t *testing.T) {
	srv, _ := newTestServer(t, "secret")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodGet, "/api/codex/runtime/status", ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("未装配部署管理应 503，实际 %d", rec.Code)
	}
}

func TestInfoOmitsCodexRuntimeFieldsWhenDeployDisabled(t *testing.T) {
	srv, _ := newTestServer(t, "secret")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodGet, "/api/info", ""))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析: %v", err)
	}
	// 没有托管安装能力时不能给 false：前端会据此弹一个装不了东西的安装提示。
	for _, key := range []string{"codex_installed", "claude_installed", "codex_active", "claude_active"} {
		if _, ok := body[key]; ok {
			t.Fatalf("未装配部署管理时不应带 %s: %v", key, body[key])
		}
	}
}

func TestInfoReportsInstalledCodexRuntime(t *testing.T) {
	srv := withDeploy(t, &fakeDeploy{status: codexbin.Status{
		Installed: []codexbin.Version{{Version: "2.1.325"}},
		Active:    "2.1.325",
	}})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodGet, "/api/info", ""))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析: %v", err)
	}
	for _, key := range []string{"codex_installed", "claude_installed"} {
		if body[key] != true {
			t.Fatalf("%s = %v, want true", key, body[key])
		}
	}
	for _, key := range []string{"codex_active", "claude_active"} {
		if body[key] != "2.1.325" {
			t.Fatalf("%s = %v, want 2.1.325", key, body[key])
		}
	}
}

// 切换 Codex 版本时主进程托管的共享 app-server 必须跟着重启：否则版本面板显示
// 新版本，共享通道上跑的还是旧版本进程。
func TestCodexRuntimeActivateRestartsCodexAppServer(t *testing.T) {
	f := &fakeDeploy{status: codexbin.Status{Active: "2.1.325"}}
	srv := withDeploy(t, f)
	var calls int
	var gotCtx context.Context
	srv.d.RestartCodexAppServer = func(ctx context.Context) error {
		calls++
		gotCtx = ctx
		return nil
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/active", `{"version":"2.1.311"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body=%s", rec.Code, rec.Body.String())
	}
	if len(f.activated) != 1 || f.activated[0] != "2.1.311" {
		t.Fatalf("切换版本未生效: %v", f.activated)
	}
	if calls != 1 {
		t.Fatalf("共享 app-server 应重启一次，实际 %d", calls)
	}
	if gotCtx == nil {
		t.Fatal("重启应带 context")
	}
	if _, ok := gotCtx.Deadline(); !ok {
		t.Fatal("重启 context 应带超时")
	}
}

func TestCodexRuntimeActivateRestartCodexAppServerErrorIs500(t *testing.T) {
	f := &fakeDeploy{}
	srv := withDeploy(t, f)
	mgr := srv.d.Manager.(*fakeMgr)
	mgr.listed = []manager.Info{{ID: "sess-1", Cwd: srv.d.ProjectsRoot, State: "ready"}}
	srv.d.Settings.Apply(settings.Patch{CodexAppServerMode: stringPtr(settings.CodexAppServerShared)})
	srv.d.RestartCodexAppServer = func(context.Context) error {
		return errors.New("restart boom")
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/active", `{"version":"2.1.311"}`))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("重启失败应 500，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "restart boom") {
		t.Fatalf("响应应带上失败原因: %s", rec.Body.String())
	}
	if len(mgr.closed) != 0 {
		t.Fatalf("重启失败后不应继续重开会话: %v", mgr.closed)
	}
}

func TestCodexRuntimeActivateSharedModeRestartsSessions(t *testing.T) {
	f := &fakeDeploy{}
	srv := withDeploy(t, f)
	mgr := srv.d.Manager.(*fakeMgr)
	if _, err := srv.d.Settings.Apply(settings.Patch{CodexAppServerMode: stringPtr(settings.CodexAppServerShared)}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	id := "88888888-9999-4aaa-8bbb-cccccccccccc"
	freshID := "99999999-aaaa-4bbb-8ccc-dddddddddddd"
	writeTranscript(t, srv.d.HistoryDir, id, srv.d.ProjectsRoot)
	mgr.listed = []manager.Info{
		{ID: id, Cwd: srv.d.ProjectsRoot, State: "ready"},
		{ID: freshID, Cwd: srv.d.ProjectsRoot, State: "ready"},
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/active", `{"version":"2.1.311"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body=%s", rec.Code, rec.Body.String())
	}
	if len(mgr.closed) != 2 {
		t.Fatalf("共享模式下应关闭并重开所有会话: closed=%v", mgr.closed)
	}
	if len(mgr.resumed) != 1 || mgr.resumed[0] != id {
		t.Fatalf("有转录的会话应按原 id 恢复: resumed=%v", mgr.resumed)
	}
	if len(mgr.fresh) != 1 || mgr.fresh[0] != freshID {
		t.Fatalf("无转录的空会话应按原 id 重新开始: fresh=%v", mgr.fresh)
	}
}

func TestCodexRuntimeActivatePerSessionModeKeepsSessions(t *testing.T) {
	f := &fakeDeploy{}
	srv := withDeploy(t, f)
	mgr := srv.d.Manager.(*fakeMgr)
	if _, err := srv.d.Settings.Apply(settings.Patch{CodexAppServerMode: stringPtr(settings.CodexAppServerPerSession)}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	mgr.listed = []manager.Info{{ID: "sess-1", Cwd: srv.d.ProjectsRoot, State: "ready"}}
	restarted := 0
	srv.d.RestartCodexAppServer = func(context.Context) error {
		restarted++
		return nil
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedRequest(http.MethodPost, "/api/codex/runtime/active", `{"version":"2.1.311"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body=%s", rec.Code, rec.Body.String())
	}
	if restarted != 1 {
		t.Fatalf("共享服务重启回调应被调用一次，实际 %d", restarted)
	}
	if len(mgr.closed) != 0 || len(mgr.resumed) != 0 || len(mgr.fresh) != 0 {
		t.Fatalf("每会话模式下不应重开会话: closed=%v resumed=%v fresh=%v", mgr.closed, mgr.resumed, mgr.fresh)
	}
}

func stringPtr(s string) *string { return &s }
