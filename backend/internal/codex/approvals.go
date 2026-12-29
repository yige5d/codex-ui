package codex

import (
	"encoding/json"
	"fmt"
)

// 本文件是 Codex app-server 审批 / 提问 / MCP elicitation 的类型化模型。
// 与 protocol.go 一样只描述线协议；Phase 1 的 Thread Runtime 直接使用这些类型
// 收发服务端请求，不再经过 Claude `can_use_tool` 转换。

// 审批与用户交互类服务端请求方法名。
const (
	MethodCommandExecutionRequestApproval = "item/commandExecution/requestApproval"
	MethodFileChangeRequestApproval       = "item/fileChange/requestApproval"
	MethodToolRequestUserInput            = "item/tool/requestUserInput"
	MethodPermissionsRequestApproval      = "item/permissions/requestApproval"
	MethodMCPServerElicitationRequest     = "mcpServer/elicitation/request"
	MethodExecCommandApproval             = "execCommandApproval"
	MethodApplyPatchApproval              = "applyPatchApproval"
)

// CommandExecutionApprovalDecision 是命令审批的响应决策。协议里前四种基本决策
// 是字符串，两种带补充规则的决策是单键对象，所以需要自定义编解码。
type CommandExecutionApprovalDecision struct {
	Kind                   string                  `json:"-"`
	ExecpolicyAmendment    []string                `json:"-"`
	NetworkPolicyAmendment *NetworkPolicyAmendment `json:"-"`
	Raw                    json.RawMessage         `json:"-"`
}

// 命令审批决策类型常量。
const (
	CommandApprovalAccept                        = "accept"
	CommandApprovalAcceptForSession              = "acceptForSession"
	CommandApprovalAcceptWithExecpolicyAmendment = "acceptWithExecpolicyAmendment"
	CommandApprovalApplyNetworkPolicyAmendment   = "applyNetworkPolicyAmendment"
	CommandApprovalDecline                       = "decline"
	CommandApprovalCancel                        = "cancel"
)

// UnmarshalJSON 解码字符串或对象形态的命令审批决策；未知对象保留原始 JSON。
func (d *CommandExecutionApprovalDecision) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*d = CommandExecutionApprovalDecision{Kind: s}
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return fmt.Errorf("codex: 解析命令审批决策: %w", err)
	}
	switch {
	case obj["acceptWithExecpolicyAmendment"] != nil:
		var payload struct {
			ExecpolicyAmendment []string `json:"execpolicy_amendment"`
		}
		if err := json.Unmarshal(obj["acceptWithExecpolicyAmendment"], &payload); err != nil {
			return fmt.Errorf("codex: 解析 execpolicy 修订决策: %w", err)
		}
		*d = CommandExecutionApprovalDecision{
			Kind:                CommandApprovalAcceptWithExecpolicyAmendment,
			ExecpolicyAmendment: payload.ExecpolicyAmendment,
		}
	case obj["applyNetworkPolicyAmendment"] != nil:
		var payload struct {
			NetworkPolicyAmendment *NetworkPolicyAmendment `json:"network_policy_amendment"`
		}
		if err := json.Unmarshal(obj["applyNetworkPolicyAmendment"], &payload); err != nil {
			return fmt.Errorf("codex: 解析网络策略修订决策: %w", err)
		}
		*d = CommandExecutionApprovalDecision{
			Kind:                   CommandApprovalApplyNetworkPolicyAmendment,
			NetworkPolicyAmendment: payload.NetworkPolicyAmendment,
		}
	default:
		*d = CommandExecutionApprovalDecision{Raw: append(json.RawMessage(nil), data...)}
	}
	return nil
}

// MarshalJSON 按协议输出字符串或单键对象；未知对象原样输出。
func (d CommandExecutionApprovalDecision) MarshalJSON() ([]byte, error) {
	if len(d.Raw) > 0 {
		return d.Raw, nil
	}
	switch d.Kind {
	case CommandApprovalAccept, CommandApprovalAcceptForSession, CommandApprovalDecline, CommandApprovalCancel:
		return json.Marshal(d.Kind)
	case CommandApprovalAcceptWithExecpolicyAmendment:
		return json.Marshal(map[string]any{
			"acceptWithExecpolicyAmendment": map[string]any{
				"execpolicy_amendment": d.ExecpolicyAmendment,
			},
		})
	case CommandApprovalApplyNetworkPolicyAmendment:
		return json.Marshal(map[string]any{
			"applyNetworkPolicyAmendment": map[string]any{
				"network_policy_amendment": d.NetworkPolicyAmendment,
			},
		})
	default:
		return nil, fmt.Errorf("codex: 未知命令审批决策类型 %q", d.Kind)
	}
}

// NetworkPolicyAmendment 是网络策略修订：放行或拒绝某主机。
type NetworkPolicyAmendment struct {
	Action string `json:"action"`
	Host   string `json:"host"`
}

// NetworkApprovalContext 描述触发网络审批的主机与协议。
type NetworkApprovalContext struct {
	Host     string `json:"host"`
	Protocol string `json:"protocol"`
}

// FileChangeApprovalDecision 是文件变更审批决策（协议里就是字符串枚举）。
type FileChangeApprovalDecision string

const (
	FileChangeApprovalAccept           FileChangeApprovalDecision = "accept"
	FileChangeApprovalAcceptForSession FileChangeApprovalDecision = "acceptForSession"
	FileChangeApprovalDecline          FileChangeApprovalDecision = "decline"
	FileChangeApprovalCancel           FileChangeApprovalDecision = "cancel"
)

// FileSystemPermissionProfile 是权限 profile 的文件系统部分。
// entries 目前保留原始 JSON：它的元素是不稳定的复合结构，运行时不解释、原样回传。
type FileSystemPermissionProfile struct {
	Entries          json.RawMessage `json:"entries,omitempty"`
	GlobScanMaxDepth *uint           `json:"globScanMaxDepth,omitempty"`
	Read             []string        `json:"read,omitempty"`
	Write            []string        `json:"write,omitempty"`
}

// NetworkPermissionProfile 是权限 profile 的网络部分。
type NetworkPermissionProfile struct {
	Enabled *bool `json:"enabled,omitempty"`
}

// PermissionProfile 是权限申请 / 授权响应的 profile。
type PermissionProfile struct {
	FileSystem *FileSystemPermissionProfile `json:"fileSystem,omitempty"`
	Network    *NetworkPermissionProfile    `json:"network,omitempty"`
}

// CommandExecutionRequestApprovalParams 是命令审批请求参数。
type CommandExecutionRequestApprovalParams struct {
	AdditionalPermissions           *PermissionProfile                 `json:"additionalPermissions,omitempty"`
	ApprovalID                      *string                            `json:"approvalId,omitempty"`
	AvailableDecisions              []CommandExecutionApprovalDecision `json:"availableDecisions,omitempty"`
	Command                         *string                            `json:"command,omitempty"`
	CommandActions                  json.RawMessage                    `json:"commandActions,omitempty"`
	Cwd                             *string                            `json:"cwd,omitempty"`
	EnvironmentID                   *string                            `json:"environmentId,omitempty"`
	ItemID                          string                             `json:"itemId"`
	Kind                            string                             `json:"kind,omitempty"`
	NetworkApprovalContext          *NetworkApprovalContext            `json:"networkApprovalContext,omitempty"`
	ProposedExecpolicyAmendment     []string                           `json:"proposedExecpolicyAmendment,omitempty"`
	ProposedNetworkPolicyAmendments []NetworkPolicyAmendment           `json:"proposedNetworkPolicyAmendments,omitempty"`
	Reason                          *string                            `json:"reason,omitempty"`
	StartedAtMs                     int64                              `json:"startedAtMs"`
	ThreadID                        string                             `json:"threadId"`
	TurnID                          string                             `json:"turnId"`
}

// CommandExecutionRequestApprovalResponse 是命令审批的响应。
type CommandExecutionRequestApprovalResponse struct {
	Decision CommandExecutionApprovalDecision `json:"decision"`
}

// FileChangeRequestApprovalParams 是文件变更审批请求参数。
type FileChangeRequestApprovalParams struct {
	GrantRoot   *string `json:"grantRoot,omitempty"`
	ItemID      string  `json:"itemId"`
	Reason      *string `json:"reason,omitempty"`
	StartedAtMs int64   `json:"startedAtMs"`
	ThreadID    string  `json:"threadId"`
	TurnID      string  `json:"turnId"`
}

// FileChangeRequestApprovalResponse 是文件变更审批的响应。
type FileChangeRequestApprovalResponse struct {
	Decision FileChangeApprovalDecision `json:"decision"`
}

// ToolRequestUserInputOption 是提问的一个可选项。
type ToolRequestUserInputOption struct {
	Description string `json:"description"`
	Label       string `json:"label"`
}

// ToolRequestUserInputQuestion 是提问卡片里的一个问题。
type ToolRequestUserInputQuestion struct {
	Header   string                       `json:"header"`
	ID       string                       `json:"id"`
	IsOther  bool                         `json:"isOther,omitempty"`
	IsSecret bool                         `json:"isSecret,omitempty"`
	Options  []ToolRequestUserInputOption `json:"options,omitempty"`
	Question string                       `json:"question"`
}

// ToolRequestUserInputParams 是 item/tool/requestUserInput 的参数。
type ToolRequestUserInputParams struct {
	AutoResolutionMs *uint64                        `json:"autoResolutionMs,omitempty"`
	IsBlocking       bool                           `json:"isBlocking"`
	ItemID           string                         `json:"itemId"`
	Questions        []ToolRequestUserInputQuestion `json:"questions"`
	ThreadID         string                         `json:"threadId"`
	TurnID           string                         `json:"turnId"`
}

// ToolRequestUserInputAnswer 是单个问题的答案集合（多选时多个字符串）。
type ToolRequestUserInputAnswer struct {
	Answers []string `json:"answers"`
}

// ToolRequestUserInputResponse 是提问的响应，键为 question id。
type ToolRequestUserInputResponse struct {
	Answers map[string]ToolRequestUserInputAnswer `json:"answers"`
}

// PermissionsRequestApprovalParams 是权限申请请求参数。
type PermissionsRequestApprovalParams struct {
	Cwd           string            `json:"cwd"`
	EnvironmentID *string           `json:"environmentId,omitempty"`
	ItemID        string            `json:"itemId"`
	Permissions   PermissionProfile `json:"permissions"`
	Reason        *string           `json:"reason,omitempty"`
	StartedAtMs   int64             `json:"startedAtMs"`
	ThreadID      string            `json:"threadId"`
	TurnID        string            `json:"turnId"`
}

// PermissionGrantScope 是权限授权的生效范围。
type PermissionGrantScope string

const (
	PermissionGrantTurn    PermissionGrantScope = "turn"
	PermissionGrantSession PermissionGrantScope = "session"
)

// PermissionsRequestApprovalResponse 是权限申请的响应。
type PermissionsRequestApprovalResponse struct {
	Permissions      PermissionProfile    `json:"permissions"`
	Scope            PermissionGrantScope `json:"scope,omitempty"`
	StrictAutoReview *bool                `json:"strictAutoReview,omitempty"`
}

// MCPServerElicitationRequestParams 是 mcpServer/elicitation/request 的参数。
// 协议按 mode 分成多个分支，这里用扁平结构承接全部字段。
type MCPServerElicitationRequestParams struct {
	Meta            json.RawMessage `json:"_meta,omitempty"`
	Challenge       string          `json:"challenge,omitempty"`
	Description     string          `json:"description,omitempty"`
	ElicitationID   string          `json:"elicitationId,omitempty"`
	EnvironmentID   *string         `json:"environmentId,omitempty"`
	Message         string          `json:"message,omitempty"`
	Mode            string          `json:"mode,omitempty"`
	RequestedSchema json.RawMessage `json:"requestedSchema,omitempty"`
	ServerName      string          `json:"serverName"`
	ThreadID        string          `json:"threadId"`
	Title           string          `json:"title,omitempty"`
	TurnID          *string         `json:"turnId,omitempty"`
	URL             string          `json:"url,omitempty"`
}

// MCPElicitationMeta 是 MCP elicitation `_meta` 里 Codex 使用的审批字段。
type MCPElicitationMeta struct {
	CodexApprovalKind string          `json:"codex_approval_kind,omitempty"`
	ToolName          string          `json:"tool_name,omitempty"`
	ToolDescription   string          `json:"tool_description,omitempty"`
	ToolParams        json.RawMessage `json:"tool_params,omitempty"`
}

// ParseMeta 解析 `_meta`；空值或非对象返回空结构而不是报错，界面可按普通表单处理。
func (p MCPServerElicitationRequestParams) ParseMeta() MCPElicitationMeta {
	var m MCPElicitationMeta
	if len(p.Meta) > 0 {
		_ = json.Unmarshal(p.Meta, &m)
	}
	return m
}

// IsToolApproval 判断这条 elicitation 是否是 Codex 的 MCP 工具审批。
func (p MCPServerElicitationRequestParams) IsToolApproval() bool {
	return p.ParseMeta().CodexApprovalKind == "mcp_tool_call"
}

// MCPServerElicitationRequestResponse 是 MCP elicitation 的响应。
// Content 不带 omitempty：拒绝/取消时协议要求显式回 null。
type MCPServerElicitationRequestResponse struct {
	Action  string          `json:"action"`
	Content json.RawMessage `json:"content"`
	Meta    json.RawMessage `json:"_meta,omitempty"`
}

// 以下为 MCP elicitation 的 action 常量。
const (
	MCPElicitationAccept  = "accept"
	MCPElicitationDecline = "decline"
	MCPElicitationCancel  = "cancel"
)

// 以下为旧的 execCommandApproval / applyPatchApproval 请求参数。
// 新运行时仍要兼容它们，以便连接旧版本 Codex。

// ExecCommandApprovalParams 是旧版命令审批请求参数。
type ExecCommandApprovalParams struct {
	ApprovalID     *string         `json:"approvalId,omitempty"`
	CallID         string          `json:"callId"`
	Command        []string        `json:"command"`
	ConversationID string          `json:"conversationId"`
	Cwd            string          `json:"cwd"`
	ParsedCmd      json.RawMessage `json:"parsedCmd"`
	Reason         *string         `json:"reason,omitempty"`
}

// ApplyPatchApprovalParams 是旧版文件补丁审批请求参数。
// fileChanges 的 value 是补丁变更详情，只做原样保留，避免追赶不稳定的内部结构。
type ApplyPatchApprovalParams struct {
	CallID         string                     `json:"callId"`
	ConversationID string                     `json:"conversationId"`
	FileChanges    map[string]json.RawMessage `json:"fileChanges"`
	GrantRoot      *string                    `json:"grantRoot,omitempty"`
	Reason         *string                    `json:"reason,omitempty"`
}

// ReviewDecision 是旧版审批接口的决策。字符串枚举与对象形态混合，需要自定义编解码。
type ReviewDecision struct {
	Kind                   string                  `json:"-"`
	ExecpolicyAmendment    []string                `json:"-"`
	NetworkPolicyAmendment *NetworkPolicyAmendment `json:"-"`
	Rejection              string                  `json:"-"`
	Raw                    json.RawMessage         `json:"-"`
}

// 旧版 ReviewDecision 类型常量。
const (
	ReviewDecisionApproved               = "approved"
	ReviewDecisionApprovedForSession     = "approved_for_session"
	ReviewDecisionApprovedMCPPolicy      = "approved_mcp_policy_amendment"
	ReviewDecisionApprovedExecpolicy     = "approved_execpolicy_amendment"
	ReviewDecisionNetworkPolicyAmendment = "network_policy_amendment"
	ReviewDecisionDenied                 = "denied"
	ReviewDecisionTimedOut               = "timed_out"
	ReviewDecisionAbort                  = "abort"
)

// UnmarshalJSON 解码字符串或对象形态的旧版 ReviewDecision。
func (d *ReviewDecision) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*d = ReviewDecision{Kind: s}
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return fmt.Errorf("codex: 解析 ReviewDecision: %w", err)
	}
	switch {
	case obj["approved_execpolicy_amendment"] != nil:
		var payload struct {
			ProposedExecpolicyAmendment []string `json:"proposed_execpolicy_amendment"`
		}
		if err := json.Unmarshal(obj["approved_execpolicy_amendment"], &payload); err != nil {
			return fmt.Errorf("codex: 解析 execpolicy 修订决策: %w", err)
		}
		*d = ReviewDecision{
			Kind:                ReviewDecisionApprovedExecpolicy,
			ExecpolicyAmendment: payload.ProposedExecpolicyAmendment,
		}
	case obj["network_policy_amendment"] != nil:
		var payload struct {
			NetworkPolicyAmendment *NetworkPolicyAmendment `json:"network_policy_amendment"`
		}
		if err := json.Unmarshal(obj["network_policy_amendment"], &payload); err != nil {
			return fmt.Errorf("codex: 解析网络策略修订决策: %w", err)
		}
		*d = ReviewDecision{
			Kind:                   ReviewDecisionNetworkPolicyAmendment,
			NetworkPolicyAmendment: payload.NetworkPolicyAmendment,
		}
	case obj["denied"] != nil:
		var payload struct {
			Rejection string `json:"rejection"`
		}
		if err := json.Unmarshal(obj["denied"], &payload); err != nil {
			return fmt.Errorf("codex: 解析拒绝决策: %w", err)
		}
		*d = ReviewDecision{Kind: ReviewDecisionDenied, Rejection: payload.Rejection}
	default:
		*d = ReviewDecision{Raw: append(json.RawMessage(nil), data...)}
	}
	return nil
}

// MarshalJSON 按旧版协议输出字符串或对象形态；未知对象原样输出。
func (d ReviewDecision) MarshalJSON() ([]byte, error) {
	if len(d.Raw) > 0 {
		return d.Raw, nil
	}
	switch d.Kind {
	case ReviewDecisionApproved, ReviewDecisionApprovedForSession, ReviewDecisionApprovedMCPPolicy, ReviewDecisionTimedOut, ReviewDecisionAbort:
		return json.Marshal(d.Kind)
	case ReviewDecisionApprovedExecpolicy:
		return json.Marshal(map[string]any{
			"approved_execpolicy_amendment": map[string]any{
				"proposed_execpolicy_amendment": d.ExecpolicyAmendment,
			},
		})
	case ReviewDecisionNetworkPolicyAmendment:
		return json.Marshal(map[string]any{
			"network_policy_amendment": map[string]any{
				"network_policy_amendment": d.NetworkPolicyAmendment,
			},
		})
	case ReviewDecisionDenied:
		return json.Marshal(map[string]any{
			"denied": map[string]any{"rejection": d.Rejection},
		})
	default:
		return nil, fmt.Errorf("codex: 未知 ReviewDecision 类型 %q", d.Kind)
	}
}

// ExecCommandApprovalResponse 是旧版命令审批的响应。
type ExecCommandApprovalResponse struct {
	Decision ReviewDecision `json:"decision"`
}

// ApplyPatchApprovalResponse 是旧版补丁审批的响应。
type ApplyPatchApprovalResponse struct {
	Decision ReviewDecision `json:"decision"`
}

// ApprovalRequest 是按方法解码后的服务端交互请求。每次只有一个对应字段非空。
type ApprovalRequest struct {
	Method           string
	CommandExecution *CommandExecutionRequestApprovalParams
	FileChange       *FileChangeRequestApprovalParams
	UserInput        *ToolRequestUserInputParams
	Permissions      *PermissionsRequestApprovalParams
	MCPElicitation   *MCPServerElicitationRequestParams
	LegacyExec       *ExecCommandApprovalParams
	LegacyPatch      *ApplyPatchApprovalParams
}

// IsApprovalMethod 判断一个服务端请求方法是否属于用户交互类（含旧版兼容方法）。
func IsApprovalMethod(method string) bool {
	switch method {
	case MethodCommandExecutionRequestApproval,
		MethodFileChangeRequestApproval,
		MethodToolRequestUserInput,
		MethodPermissionsRequestApproval,
		MethodMCPServerElicitationRequest,
		MethodExecCommandApproval,
		MethodApplyPatchApproval:
		return true
	default:
		return false
	}
}

// ParseApprovalRequest 按方法把 params 解码成对应的强类型参数。
func ParseApprovalRequest(method string, params json.RawMessage) (ApprovalRequest, error) {
	out := ApprovalRequest{Method: method}
	decode := func(dst any) error {
		if err := json.Unmarshal(params, dst); err != nil {
			return fmt.Errorf("codex: 解析审批请求 %s: %w", method, err)
		}
		return nil
	}
	switch method {
	case MethodCommandExecutionRequestApproval:
		out.CommandExecution = &CommandExecutionRequestApprovalParams{}
		if err := decode(out.CommandExecution); err != nil {
			return ApprovalRequest{}, err
		}
	case MethodFileChangeRequestApproval:
		out.FileChange = &FileChangeRequestApprovalParams{}
		if err := decode(out.FileChange); err != nil {
			return ApprovalRequest{}, err
		}
	case MethodToolRequestUserInput:
		out.UserInput = &ToolRequestUserInputParams{}
		if err := decode(out.UserInput); err != nil {
			return ApprovalRequest{}, err
		}
	case MethodPermissionsRequestApproval:
		out.Permissions = &PermissionsRequestApprovalParams{}
		if err := decode(out.Permissions); err != nil {
			return ApprovalRequest{}, err
		}
	case MethodMCPServerElicitationRequest:
		out.MCPElicitation = &MCPServerElicitationRequestParams{}
		if err := decode(out.MCPElicitation); err != nil {
			return ApprovalRequest{}, err
		}
	case MethodExecCommandApproval:
		out.LegacyExec = &ExecCommandApprovalParams{}
		if err := decode(out.LegacyExec); err != nil {
			return ApprovalRequest{}, err
		}
	case MethodApplyPatchApproval:
		out.LegacyPatch = &ApplyPatchApprovalParams{}
		if err := decode(out.LegacyPatch); err != nil {
			return ApprovalRequest{}, err
		}
	default:
		return ApprovalRequest{}, fmt.Errorf("codex: 不是审批类请求方法 %q", method)
	}
	return out, nil
}
