package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// handleCodexStatus 返回 codex app-server 的握手与账户状态。
//
// 首次调用会拉起进程并握手（懒启动）；之后复用同一连接。查询失败如实返回
// state=error / not_installed，不把「没装上」说成「连不上」。
func (s *Server) handleCodexStatus(w http.ResponseWriter, r *http.Request) {
	if s.d.Codex == nil {
		writeErr(w, "codex 服务未装配", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	st := s.d.Codex.Snapshot(ctx)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(st)
}
