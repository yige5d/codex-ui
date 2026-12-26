// Package codexpolicy 描述 Codex 的两根权限轴：Approval Policy 与 Sandbox Mode，
// 以及它们在两份表示之间的转换：
//   - 规范令牌：`codex:<approval>:<sandbox>`（新的持久化格式，逐对话存进
//     conversations.json / settings.json）；
//   - 旧的 Claude 档位名（default / acceptEdits / bypassPermissions / dontAsk /
//     workspaceEdit / readOnly / plan / auto）：只作为迁移时的输入，按固定映射折成两根轴。
package codexpolicy

import "strings"

// Prefix 是 Codex 原生权限令牌的前缀。
const Prefix = "codex:"

// Approval Policy 取值。
const (
	ApprovalUntrusted = "untrusted"
	ApprovalOnRequest = "on-request"
	ApprovalNever     = "never"
)

// Sandbox Mode 取值。
const (
	SandboxReadOnly   = "read-only"
	SandboxWorkspace  = "workspace-write"
	SandboxDangerFull = "danger-full-access"
)

// ValidApproval 报告审批策略取值是否合法。
func ValidApproval(v string) bool {
	switch v {
	case ApprovalUntrusted, ApprovalOnRequest, ApprovalNever:
		return true
	}
	return false
}

// ValidSandbox 报告沙箱模式取值是否合法。
func ValidSandbox(v string) bool {
	switch v {
	case SandboxReadOnly, SandboxWorkspace, SandboxDangerFull:
		return true
	}
	return false
}

// Encode 把两根轴拼成规范令牌。
func Encode(approval, sandbox string) string {
	return Prefix + approval + ":" + sandbox
}

// Parse 解析规范令牌；不是合法令牌时 ok=false。
func Parse(mode string) (approval, sandbox string, ok bool) {
	mode = strings.TrimSpace(mode)
	if !strings.HasPrefix(mode, Prefix) {
		return "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(mode, Prefix), ":")
	if len(parts) != 2 || !ValidApproval(parts[0]) || !ValidSandbox(parts[1]) {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// Valid 报告一个权限值是否是合法的 Codex 规范令牌。
func Valid(mode string) bool {
	_, _, ok := Parse(mode)
	return ok
}

// Decode 把任意历史权限值折成两根轴：规范令牌原样解析，旧的 Claude 档位名按映射表折算。
func Decode(mode string) (approval, sandbox string) {
	if a, s, ok := Parse(mode); ok {
		return a, s
	}
	switch strings.TrimSpace(mode) {
	case "bypassPermissions":
		return ApprovalNever, SandboxDangerFull
	case "dontAsk", "plan", "readOnly":
		return ApprovalNever, SandboxReadOnly
	case "acceptEdits", "auto", "workspaceEdit":
		return ApprovalOnRequest, SandboxWorkspace
	default: // default / 空 / 未知
		return ApprovalUntrusted, SandboxWorkspace
	}
}

// Normalize 返回任意历史权限值对应的规范令牌。
func Normalize(mode string) string {
	a, s := Decode(mode)
	return Encode(a, s)
}
