package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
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

// codexAccountPayload 是 GET /api/codex/account 的响应形状。
//
// account 原样透传 app-server 的对象（或 null）；rate_limits 是
// account/rateLimits/read 的原始响应，取不到时省略（不影响账号状态本身）。
type codexAccountPayload struct {
	Account            json.RawMessage `json:"account"`
	UserID             *string         `json:"user_id"`
	RequiresOpenAIAuth bool            `json:"requires_openai_auth"`
	RateLimits         json.RawMessage `json:"rate_limits,omitempty"`
}

// parseCodexAccountPayload 解析 account/read 的原始响应（wire 是 camelCase）。
// account 缺失或为 null 时归一化成 JSON null。
func parseCodexAccountPayload(raw json.RawMessage) (codexAccountPayload, error) {
	var wire struct {
		Account            json.RawMessage `json:"account"`
		UserID             *string         `json:"userId"`
		RequiresOpenAIAuth bool            `json:"requiresOpenaiAuth"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return codexAccountPayload{}, fmt.Errorf("gateway: 解析 codex account/read 响应: %w", err)
	}
	account := wire.Account
	if strings.TrimSpace(string(account)) == "" {
		account = json.RawMessage("null")
	}
	return codexAccountPayload{
		Account:            account,
		UserID:             wire.UserID,
		RequiresOpenAIAuth: wire.RequiresOpenAIAuth,
	}, nil
}

// handleCodexAccount 返回官方账号状态与（可选的）额度概要。
//
// 账号读取失败才整体失败；额度读取失败只丢弃 rate_limits 字段——第三方端点或
// 未登录状态下 account/rateLimits/read 可能直接报错。
func (s *Server) handleCodexAccount(w http.ResponseWriter, r *http.Request) {
	if s.d.Codex == nil {
		writeErr(w, "codex 服务未装配", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	raw, err := s.d.Codex.Account(ctx)
	if err != nil {
		writeErr(w, "读取 Codex 账号失败: "+err.Error(), http.StatusBadGateway)
		return
	}
	payload, err := parseCodexAccountPayload(raw)
	if err != nil {
		writeErr(w, "解析 Codex 账号响应失败: "+err.Error(), http.StatusBadGateway)
		return
	}
	rlCtx, rlCancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer rlCancel()
	if rl, rlerr := s.d.Codex.RateLimits(rlCtx); rlerr == nil && strings.TrimSpace(string(rl)) != "" {
		payload.RateLimits = rl
	}
	writeJSON(w, payload)
}

// handleCodexAccountLogin 启动 ChatGPT 设备码登录，返回一次性码与验证地址。
func (s *Server) handleCodexAccountLogin(w http.ResponseWriter, r *http.Request) {
	if s.d.Codex == nil {
		writeErr(w, "codex 服务未装配", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	loginID, verificationURL, userCode, err := s.d.Codex.StartDeviceLogin(ctx)
	if err != nil {
		writeErr(w, "启动 Codex 官方账号登录失败: "+err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, struct {
		LoginID         string `json:"login_id"`
		VerificationURL string `json:"verification_url"`
		UserCode        string `json:"user_code"`
	}{LoginID: loginID, VerificationURL: verificationURL, UserCode: userCode})
}

// handleCodexAccountCancel 取消进行中的设备码登录。
func (s *Server) handleCodexAccountCancel(w http.ResponseWriter, r *http.Request) {
	if s.d.Codex == nil {
		writeErr(w, "codex 服务未装配", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		LoginID string `json:"login_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
		writeErr(w, "请求格式错误", http.StatusBadRequest)
		return
	}
	loginID := strings.TrimSpace(req.LoginID)
	if loginID == "" {
		writeErr(w, "缺少 login_id", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.d.Codex.CancelLogin(ctx, loginID); err != nil {
		writeErr(w, "取消 Codex 官方账号登录失败: "+err.Error(), http.StatusBadGateway)
		return
	}
	writeJSONStatus(w, http.StatusAccepted, map[string]bool{"ok": true})
}

// handleCodexAccountLogout 退出当前 Codex 官方账号。
func (s *Server) handleCodexAccountLogout(w http.ResponseWriter, r *http.Request) {
	if s.d.Codex == nil {
		writeErr(w, "codex 服务未装配", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.d.Codex.Logout(ctx); err != nil {
		writeErr(w, "退出 Codex 官方账号失败: "+err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
