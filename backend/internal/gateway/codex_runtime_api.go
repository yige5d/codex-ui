package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"codexui/backend/internal/codexbin"
	"codexui/backend/internal/settings"
)

// CodexRuntimeDeployer 是网关对「Codex 二进制版本管理」子域的依赖。
//
// 抽成接口有两个原因：网关单测不该去连 npm registry；以及安装是后台任务，
// 网关只负责触发与查询，不持有任务状态。
type CodexRuntimeDeployer interface {
	Status() codexbin.Status
	Check(ctx context.Context) (codexbin.CheckResult, error)
	StartInstall(version, source string) error
	CancelInstall() error
	// ClearJob 清掉最近一次已完成/失败/取消的安装记录（前端「清除下载记录」）。
	ClearJob() error
	Delete(version string) error
	SetActive(version string) error
	SetSource(source string) error
}

// requireCodexRuntime 在未装配部署管理时直接 503，避免各 handler 重复判空。
func (s *Server) requireCodexRuntime(w http.ResponseWriter) bool {
	if s.d.CodexRuntime == nil {
		writeErr(w, "部署管理未启用", http.StatusServiceUnavailable)
		return false
	}
	return true
}

// codexRuntimeStatus 在部署状态上补一层「有几个运行中的会话在用这个版本」。
//
// codexbin 只管二进制与目录，不知道会话；「删这个版本会不会打断对话」只有 manager
// 答得出来。前端靠 in_use 在删除确认框里把影响说清楚。
func (s *Server) codexRuntimeStatus() codexbin.Status {
	st := s.d.CodexRuntime.Status()
	if s.d.Manager == nil {
		return st
	}
	for i := range st.Installed {
		st.Installed[i].InUse = len(s.d.Manager.SessionsUsing(st.Installed[i].Path))
	}
	return st
}

// handleCodexRuntimeStatus 返回本机平台、已安装版本、生效版本与安装进度。
func (s *Server) handleCodexRuntimeStatus(w http.ResponseWriter, r *http.Request) {
	if !s.requireCodexRuntime(w) {
		return
	}
	writeJSON(w, s.codexRuntimeStatus())
}

// handleCodexRuntimeCheck 查询 registry 最新版本与近期版本列表。
//
// 走 registry 可能几十 KB 到 600KB，给 20 秒上限；失败是常态（内网/离线），
// 前端只把错误显示在部署页，不影响其它功能。
func (s *Server) handleCodexRuntimeCheck(w http.ResponseWriter, r *http.Request) {
	if !s.requireCodexRuntime(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	res, err := s.d.CodexRuntime.Check(ctx)
	if err != nil {
		writeErr(w, "检查更新失败: "+err.Error(), http.StatusBadGateway)
		return
	}
	// 手动检查的结果也广播一次：开着面板的其它标签页不用自己再点。
	s.BroadcastCodexRuntimeUpdate()
	writeJSON(w, res)
}

type installCodexRuntimeReq struct {
	Version string `json:"version"`
	Source  string `json:"source"`
}

// handleCodexRuntimeInstall 触发后台安装，立即返回；进度靠 /api/codex/runtime/status 轮询。
func (s *Server) handleCodexRuntimeInstall(w http.ResponseWriter, r *http.Request) {
	if !s.requireCodexRuntime(w) {
		return
	}
	var req installCodexRuntimeReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
		writeErr(w, "请求体解析失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Version) == "" {
		writeErr(w, "缺少要安装的版本号", http.StatusBadRequest)
		return
	}
	err := s.d.CodexRuntime.StartInstall(req.Version, req.Source)
	switch {
	case err == nil:
		writeJSON(w, s.codexRuntimeStatus())
	case errors.Is(err, codexbin.ErrBusy):
		writeErr(w, err.Error(), http.StatusConflict)
	case errors.Is(err, codexbin.ErrInstalled):
		writeErr(w, err.Error(), http.StatusConflict)
	default:
		writeErr(w, err.Error(), http.StatusBadRequest)
	}
}

// handleCodexRuntimeCancel 取消正在进行的安装；没有任务时也返回当前状态（幂等）。
func (s *Server) handleCodexRuntimeCancel(w http.ResponseWriter, r *http.Request) {
	if !s.requireCodexRuntime(w) {
		return
	}
	if err := s.d.CodexRuntime.CancelInstall(); err != nil {
		writeErr(w, "取消安装失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, s.codexRuntimeStatus())
}

// handleCodexRuntimeJobClear 清掉最近一次安装任务的记录；没有任务时也返回当前状态（幂等）。
//
// 只清终态。任务还在跑时不放开：那条进度是「能不能取消安装」的载体，抹掉它等于
// 让一次仍在进行的下载在界面上彻底消失。
func (s *Server) handleCodexRuntimeJobClear(w http.ResponseWriter, r *http.Request) {
	if !s.requireCodexRuntime(w) {
		return
	}
	if err := s.d.CodexRuntime.ClearJob(); err != nil {
		if errors.Is(err, codexbin.ErrBusy) {
			writeErr(w, "安装任务还在进行，不能清除记录", http.StatusConflict)
			return
		}
		writeErr(w, "清除下载记录失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, s.codexRuntimeStatus())
}

// handleCodexRuntimeDelete 删除一个已安装且未生效的版本。
//
// 有会话还从这个版本的二进制跑着时，先结束它们再删目录：切换版本只影响新会话，
// 旧进程会把一份已经被删掉的二进制继续跑在内存里，事后既说不清它在跑哪个版本，
// 「这个版本已经卸掉了」也变成一句假话。CloseSessionsUsing 会等进程退出，
// 回到这里时不会再有进程引用该二进制。
func (s *Server) handleCodexRuntimeDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireCodexRuntime(w) {
		return
	}
	version := strings.TrimSpace(r.URL.Query().Get("version"))
	if version == "" {
		writeErr(w, "缺少要删除的版本号", http.StatusBadRequest)
		return
	}
	st := s.d.CodexRuntime.Status()
	var bin string
	for _, v := range st.Installed {
		if v.Version == version {
			bin = v.Path
			break
		}
	}
	if bin == "" {
		writeErr(w, "该版本未安装", http.StatusNotFound)
		return
	}
	// 生效版本先挡：它可能是下一次新建会话要用的二进制。这一步必须在结束会话
	// 之前做，否则一次注定失败的删除会白白打断用户正在跑的对话。
	if st.Active == version {
		writeErr(w, "该版本是当前生效版本，请先切换到其它版本再删除", http.StatusConflict)
		return
	}
	if s.d.Manager != nil {
		s.d.Manager.CloseSessionsUsing(bin)
	}
	if err := s.d.CodexRuntime.Delete(version); err != nil {
		if errors.Is(err, codexbin.ErrActive) {
			writeErr(w, err.Error(), http.StatusConflict)
		} else {
			writeErr(w, err.Error(), http.StatusBadRequest)
		}
		return
	}
	writeJSON(w, s.codexRuntimeStatus())
}

type activateCodexRuntimeReq struct {
	Version string `json:"version"`
}

// handleCodexRuntimeActive 切换生效版本：重启共享 app-server；每会话模式只影响之后新建的
// 会话，共享模式会先重启 daemon、再把活跃会话按原 id 恢复。
func (s *Server) handleCodexRuntimeActive(w http.ResponseWriter, r *http.Request) {
	if !s.requireCodexRuntime(w) {
		return
	}
	var req activateCodexRuntimeReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeErr(w, "请求体解析失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.d.CodexRuntime.SetActive(req.Version); err != nil {
		writeErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	if s.d.RestartCodexAppServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := s.d.RestartCodexAppServer(ctx)
		cancel()
		if err != nil {
			writeErr(w, "切换版本后重启共享 app-server 失败: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if s.d.Settings != nil && s.d.Settings.CodexAppServerModeValue() == settings.CodexAppServerShared {
		if warnings := s.restartAllSessions(); len(warnings) > 0 && s.log != nil {
			s.log.Printf("切换 Codex 版本后恢复共享会话失败: %s", strings.Join(warnings, "; "))
		}
	}
	writeJSON(w, s.codexRuntimeStatus())
}

type codexRuntimeSourceReq struct {
	Source string `json:"source"`
}

// handleCodexRuntimeSource 记住下载源偏好（只影响后续安装）。
func (s *Server) handleCodexRuntimeSource(w http.ResponseWriter, r *http.Request) {
	if !s.requireCodexRuntime(w) {
		return
	}
	var req codexRuntimeSourceReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeErr(w, "请求体解析失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.d.CodexRuntime.SetSource(req.Source); err != nil {
		writeErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, s.codexRuntimeStatus())
}
