package codex

import (
	"encoding/json"
	"fmt"
	"reflect"
)

// 本文件是 Codex app-server 原生 Thread / Turn / Item 协议的类型化模型，
// 字段与枚举以托管的 Codex 0.180.0 `generate-json-schema --experimental` 输出为准。
// 它只描述线协议，不连接 app-server、不读写磁盘，也不参与 0.1.x 的 shim 运行路径。

// ThreadItemType 是 ThreadItem 多态载荷的类型名。
type ThreadItemType string

const (
	ThreadItemUserMessage         ThreadItemType = "userMessage"
	ThreadItemHookPrompt          ThreadItemType = "hookPrompt"
	ThreadItemAgentMessage        ThreadItemType = "agentMessage"
	ThreadItemFunctionCallOutput  ThreadItemType = "functionCallOutput"
	ThreadItemPlan                ThreadItemType = "plan"
	ThreadItemReasoning           ThreadItemType = "reasoning"
	ThreadItemCommandExecution    ThreadItemType = "commandExecution"
	ThreadItemFileChange          ThreadItemType = "fileChange"
	ThreadItemMCPToolCall         ThreadItemType = "mcpToolCall"
	ThreadItemDynamicToolCall     ThreadItemType = "dynamicToolCall"
	ThreadItemCollabAgentToolCall ThreadItemType = "collabAgentToolCall"
	ThreadItemSubAgentActivity    ThreadItemType = "subAgentActivity"
	ThreadItemWebSearch           ThreadItemType = "webSearch"
	ThreadItemImageView           ThreadItemType = "imageView"
	ThreadItemSleep               ThreadItemType = "sleep"
	ThreadItemImageGeneration     ThreadItemType = "imageGeneration"
	ThreadItemEnteredReviewMode   ThreadItemType = "enteredReviewMode"
	ThreadItemExitedReviewMode    ThreadItemType = "exitedReviewMode"
	ThreadItemContextCompaction   ThreadItemType = "contextCompaction"
)

// UserInputType 是 UserInput 多态条目的类型名。
type UserInputType string

const (
	UserInputText       UserInputType = "text"
	UserInputImage      UserInputType = "image"
	UserInputLocalImage UserInputType = "localImage"
	UserInputAudio      UserInputType = "audio"
	UserInputLocalAudio UserInputType = "localAudio"
	UserInputSkill      UserInputType = "skill"
	UserInputMention    UserInputType = "mention"
)

// TurnStatus 是一个回合在 Codex 里的状态。
type TurnStatus string

const (
	TurnStatusCompleted   TurnStatus = "completed"
	TurnStatusInterrupted TurnStatus = "interrupted"
	TurnStatusFailed      TurnStatus = "failed"
	TurnStatusInProgress  TurnStatus = "inProgress"
)

// TurnItemsView 表示 Turn.items 的加载完整度。
type TurnItemsView string

const (
	TurnItemsViewNotLoaded TurnItemsView = "notLoaded"
	TurnItemsViewSummary   TurnItemsView = "summary"
	TurnItemsViewFull      TurnItemsView = "full"
)

// ThreadStatusType 是 Thread.status 的类型名。
type ThreadStatusType string

const (
	ThreadStatusNotLoaded   ThreadStatusType = "notLoaded"
	ThreadStatusIdle        ThreadStatusType = "idle"
	ThreadStatusSystemError ThreadStatusType = "systemError"
	ThreadStatusActive      ThreadStatusType = "active"
)

// ThreadActiveFlag 是 Thread.status 处于 active 时的附加标志。
type ThreadActiveFlag string

const (
	ThreadActiveFlagWaitingOnApproval  ThreadActiveFlag = "waitingOnApproval"
	ThreadActiveFlagWaitingOnUserInput ThreadActiveFlag = "waitingOnUserInput"
)

// MessagePhase 区分回合中的过程性文本与最终答复。
type MessagePhase string

const (
	MessagePhaseCommentary    MessagePhase = "commentary"
	MessagePhasePartialAnswer MessagePhase = "partial_answer"
	MessagePhaseFinalAnswer   MessagePhase = "final_answer"
)

// CommandExecutionStatus 是命令执行条目的状态。
type CommandExecutionStatus string

const (
	CommandExecutionInProgress CommandExecutionStatus = "inProgress"
	CommandExecutionCompleted  CommandExecutionStatus = "completed"
	CommandExecutionFailed     CommandExecutionStatus = "failed"
	CommandExecutionDeclined   CommandExecutionStatus = "declined"
)

// PatchApplyStatus 是文件变更条目的应用状态。
type PatchApplyStatus string

const (
	PatchApplyInProgress PatchApplyStatus = "inProgress"
	PatchApplyCompleted  PatchApplyStatus = "completed"
	PatchApplyFailed     PatchApplyStatus = "failed"
	PatchApplyDeclined   PatchApplyStatus = "declined"
)

// MCPToolCallStatus 是 MCP 工具调用条目的状态。
type MCPToolCallStatus string

const (
	MCPToolCallInProgress MCPToolCallStatus = "inProgress"
	MCPToolCallCompleted  MCPToolCallStatus = "completed"
	MCPToolCallFailed     MCPToolCallStatus = "failed"
)

// DynamicToolCallStatus 是动态工具调用条目的状态。
type DynamicToolCallStatus string

const (
	DynamicToolCallInProgress DynamicToolCallStatus = "inProgress"
	DynamicToolCallCompleted  DynamicToolCallStatus = "completed"
	DynamicToolCallFailed     DynamicToolCallStatus = "failed"
)

// CollabAgentToolCallStatus 是子代理协作调用的状态。
type CollabAgentToolCallStatus string

const (
	CollabAgentToolCallInProgress  CollabAgentToolCallStatus = "inProgress"
	CollabAgentToolCallCompleted   CollabAgentToolCallStatus = "completed"
	CollabAgentToolCallFailed      CollabAgentToolCallStatus = "failed"
	CollabAgentToolCallInterrupted CollabAgentToolCallStatus = "interrupted"
)

// CollabAgentTool 是子代理协作工具名。
type CollabAgentTool string

const (
	CollabAgentSpawn        CollabAgentTool = "spawnAgent"
	CollabAgentSendInput    CollabAgentTool = "sendInput"
	CollabAgentResume       CollabAgentTool = "resumeAgent"
	CollabAgentWait         CollabAgentTool = "wait"
	CollabAgentClose        CollabAgentTool = "closeAgent"
	CollabAgentSendMessage  CollabAgentTool = "sendMessage"
	CollabAgentFollowupTask CollabAgentTool = "followupTask"
	CollabAgentInterrupt    CollabAgentTool = "interruptAgent"
	CollabAgentList         CollabAgentTool = "listAgents"
)

// CollabAgentStatus 是子代理线程的已知状态。
type CollabAgentStatus string

const (
	CollabAgentPendingInit CollabAgentStatus = "pendingInit"
	CollabAgentRunning     CollabAgentStatus = "running"
	CollabAgentInterrupted CollabAgentStatus = "interrupted"
	CollabAgentCompleted   CollabAgentStatus = "completed"
	CollabAgentErrored     CollabAgentStatus = "errored"
	CollabAgentShutdown    CollabAgentStatus = "shutdown"
	CollabAgentNotFound    CollabAgentStatus = "notFound"
)

// SubAgentActivityKind 是子代理活动条目的种类。
type SubAgentActivityKind string

const (
	SubAgentActivityStarted     SubAgentActivityKind = "started"
	SubAgentActivityInteracted  SubAgentActivityKind = "interacted"
	SubAgentActivityInterrupted SubAgentActivityKind = "interrupted"
	SubAgentActivityCompleted   SubAgentActivityKind = "completed"
)

// ThreadGoalStatus 是 Thread 目标的状态。
type ThreadGoalStatus string

const (
	ThreadGoalActive        ThreadGoalStatus = "active"
	ThreadGoalPaused        ThreadGoalStatus = "paused"
	ThreadGoalBlocked       ThreadGoalStatus = "blocked"
	ThreadGoalUsageLimited  ThreadGoalStatus = "usageLimited"
	ThreadGoalBudgetLimited ThreadGoalStatus = "budgetLimited"
	ThreadGoalComplete      ThreadGoalStatus = "complete"
)

// UserInput 是一个扁平的多态输入块。Raw 只在类型未知时保存原始 JSON，
// 新 Codex 版本新增输入类型时不至于整条丢掉。
type UserInput struct {
	Type         UserInputType     `json:"type"`
	Text         string            `json:"text,omitempty"`
	TextElements []json.RawMessage `json:"text_elements,omitempty"`
	URL          string            `json:"url,omitempty"`
	FileID       string            `json:"fileId,omitempty"`
	ImageRef     json.RawMessage   `json:"imageRef,omitempty"`
	Path         string            `json:"path,omitempty"`
	Name         string            `json:"name,omitempty"`
	Detail       string            `json:"detail,omitempty"`
	Raw          json.RawMessage   `json:"-"`
}

// UnmarshalJSON 按 type 解码已知输入变体；未知类型保留原始字节。
func (u *UserInput) UnmarshalJSON(data []byte) error {
	var wire struct {
		Type         string            `json:"type"`
		Text         string            `json:"text"`
		TextElements []json.RawMessage `json:"text_elements"`
		URL          string            `json:"url"`
		FileID       string            `json:"fileId"`
		ImageRef     json.RawMessage   `json:"imageRef"`
		Path         string            `json:"path"`
		Name         string            `json:"name"`
		Detail       string            `json:"detail"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return fmt.Errorf("codex: 解析 UserInput: %w", err)
	}
	u.Type = UserInputType(wire.Type)
	switch u.Type {
	case UserInputText, UserInputImage, UserInputLocalImage, UserInputAudio, UserInputLocalAudio, UserInputSkill, UserInputMention:
		u.Text = wire.Text
		u.TextElements = wire.TextElements
		u.URL = wire.URL
		u.FileID = wire.FileID
		u.ImageRef = wire.ImageRef
		u.Path = wire.Path
		u.Name = wire.Name
		u.Detail = wire.Detail
		u.Raw = nil
	default:
		u.Raw = append(json.RawMessage(nil), data...)
	}
	return nil
}

// MarshalJSON 已知变体按协议重建对象，未知变体原样输出。
func (u UserInput) MarshalJSON() ([]byte, error) {
	if len(u.Raw) > 0 {
		return u.Raw, nil
	}
	m := map[string]any{"type": u.Type}
	switch u.Type {
	case UserInputText:
		m["text"] = u.Text
		if u.TextElements != nil {
			m["text_elements"] = u.TextElements
		}
	case UserInputImage, UserInputAudio:
		if u.URL != "" {
			m["url"] = u.URL
		}
		if u.FileID != "" {
			m["fileId"] = u.FileID
		}
		if len(u.ImageRef) > 0 {
			m["imageRef"] = u.ImageRef
		}
		if u.Detail != "" {
			m["detail"] = u.Detail
		}
	case UserInputLocalImage:
		m["path"] = u.Path
		if u.Detail != "" {
			m["detail"] = u.Detail
		}
	case UserInputLocalAudio:
		m["path"] = u.Path
	case UserInputSkill, UserInputMention:
		m["name"] = u.Name
		m["path"] = u.Path
	}
	return json.Marshal(m)
}

// UserMessageItem 是用户消息条目（载荷部分）。
type UserMessageItem struct {
	ClientID *string     `json:"clientId,omitempty"`
	Content  []UserInput `json:"content"`
}

// HookPromptFragment 是 hook 注入的提示片段。
type HookPromptFragment struct {
	HookRunID string `json:"hookRunId"`
	Text      string `json:"text"`
}

// HookPromptItem 是 hook 注入的提示条目。
type HookPromptItem struct {
	Fragments []HookPromptFragment `json:"fragments"`
}

// AgentMessageItem 是助手正文条目。
type AgentMessageItem struct {
	Text            string          `json:"text"`
	Phase           MessagePhase    `json:"phase,omitempty"`
	Delivery        json.RawMessage `json:"delivery,omitempty"`
	FileEnvironment json.RawMessage `json:"fileEnvironment,omitempty"`
	MemoryCitation  json.RawMessage `json:"memoryCitation,omitempty"`
	Moderation      json.RawMessage `json:"moderation,omitempty"`
	Questions       json.RawMessage `json:"questions,omitempty"`
}

// FunctionCallOutputItem 是通用函数输出条目。
type FunctionCallOutputItem struct {
	IsSteer   bool            `json:"isSteer,omitempty"`
	Kind      string          `json:"kind,omitempty"`
	Name      string          `json:"name"`
	Namespace *string         `json:"namespace,omitempty"`
	Output    json.RawMessage `json:"output"`
}

// PlanItem 是计划条目；completed 的 text 为权威值。
type PlanItem struct {
	Text string `json:"text"`
}

// ReasoningItem 是思考条目，摘要与正文分开保存。
type ReasoningItem struct {
	Content []string `json:"content,omitempty"`
	Summary []string `json:"summary,omitempty"`
}

// CommandExecutionItem 是命令执行条目。
type CommandExecutionItem struct {
	AggregatedOutput *string                `json:"aggregatedOutput,omitempty"`
	Command          string                 `json:"command"`
	CommandActions   json.RawMessage        `json:"commandActions"`
	Cwd              string                 `json:"cwd"`
	DurationMs       *int64                 `json:"durationMs,omitempty"`
	ExitCode         *int                   `json:"exitCode,omitempty"`
	PluginID         *string                `json:"pluginId,omitempty"`
	ProcessID        *string                `json:"processId,omitempty"`
	ScriptPath       *string                `json:"scriptPath,omitempty"`
	Source           string                 `json:"source,omitempty"`
	Status           CommandExecutionStatus `json:"status"`
}

// PatchChangeKind 描述文件变更是新增、删除还是更新。
type PatchChangeKind struct {
	Type     string  `json:"type"`
	MovePath *string `json:"move_path,omitempty"`
}

// FileUpdateChange 是一条文件变更及其 unified diff。
type FileUpdateChange struct {
	Path string          `json:"path"`
	Kind PatchChangeKind `json:"kind"`
	Diff string          `json:"diff"`
}

// FileChangeItem 是文件变更条目。
type FileChangeItem struct {
	Changes []FileUpdateChange `json:"changes"`
	Status  PatchApplyStatus   `json:"status"`
}

// MCPToolCallResult 是 MCP 工具成功结果。
type MCPToolCallResult struct {
	Meta              json.RawMessage   `json:"_meta,omitempty"`
	Content           []json.RawMessage `json:"content"`
	StructuredContent json.RawMessage   `json:"structuredContent,omitempty"`
}

// MCPToolCallError 是 MCP 工具失败信息。
type MCPToolCallError struct {
	Message string `json:"message"`
}

// MCPToolCallItem 是 MCP 工具调用条目。
type MCPToolCallItem struct {
	AppContext        json.RawMessage    `json:"appContext,omitempty"`
	Arguments         json.RawMessage    `json:"arguments"`
	DurationMs        *int64             `json:"durationMs,omitempty"`
	EnvironmentID     *string            `json:"environmentId,omitempty"`
	Error             *MCPToolCallError  `json:"error,omitempty"`
	MCPAppResourceURI *string            `json:"mcpAppResourceUri,omitempty"`
	MCPAppUI          json.RawMessage    `json:"mcpAppUi,omitempty"`
	PluginID          *string            `json:"pluginId,omitempty"`
	ReadOnlyHint      *bool              `json:"readOnlyHint,omitempty"`
	Result            *MCPToolCallResult `json:"result,omitempty"`
	Server            string             `json:"server"`
	Tool              string             `json:"tool"`
	Status            MCPToolCallStatus  `json:"status"`
}

// DynamicToolCallOutputContentItem 是动态工具输出的内容块。
type DynamicToolCallOutputContentItem struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"imageUrl,omitempty"`
	AudioURL string `json:"audioUrl,omitempty"`
}

// DynamicToolCallItem 是动态工具调用条目。
type DynamicToolCallItem struct {
	Arguments    json.RawMessage                    `json:"arguments"`
	ContentItems []DynamicToolCallOutputContentItem `json:"contentItems,omitempty"`
	DurationMs   *int64                             `json:"durationMs,omitempty"`
	Namespace    *string                            `json:"namespace,omitempty"`
	Status       DynamicToolCallStatus              `json:"status"`
	Success      *bool                              `json:"success,omitempty"`
	Tool         string                             `json:"tool"`
}

// CollabAgentState 是单个子代理的最近状态。
type CollabAgentState struct {
	Message *string           `json:"message,omitempty"`
	Status  CollabAgentStatus `json:"status"`
}

// CollabAgentToolCallItem 是子代理协作工具调用条目。
type CollabAgentToolCallItem struct {
	AgentsStates      map[string]CollabAgentState `json:"agentsStates"`
	Model             *string                     `json:"model,omitempty"`
	Prompt            *string                     `json:"prompt,omitempty"`
	ReasoningEffort   string                      `json:"reasoningEffort,omitempty"`
	ReceiverThreadIDs []string                    `json:"receiverThreadIds"`
	SenderThreadID    string                      `json:"senderThreadId"`
	Status            CollabAgentToolCallStatus   `json:"status"`
	Tool              CollabAgentTool             `json:"tool"`
}

// SubAgentActivityItem 是子代理活动条目。
type SubAgentActivityItem struct {
	AgentPath       string               `json:"agentPath"`
	AgentThreadID   string               `json:"agentThreadId"`
	Kind            SubAgentActivityKind `json:"kind"`
	Model           *string              `json:"model,omitempty"`
	ReasoningEffort string               `json:"reasoningEffort,omitempty"`
}

// WebSearchItem 是网页搜索条目；results 保持 opaque JSON。
type WebSearchItem struct {
	Action  json.RawMessage   `json:"action,omitempty"`
	Query   string            `json:"query"`
	Results []json.RawMessage `json:"results,omitempty"`
}

// ImageViewItem 是查看图片条目。
type ImageViewItem struct {
	Path string `json:"path"`
}

// SleepItem 是 clock.sleep 工具产生的显示条目。
type SleepItem struct {
	DurationMs uint64 `json:"durationMs"`
}

// ImageGenerationItem 是图片生成条目。FileID 与 Result 二选一（协议约定）。
type ImageGenerationItem struct {
	Failure               json.RawMessage            `json:"failure,omitempty"`
	FileID                string                     `json:"fileId,omitempty"`
	GenerationID          *string                    `json:"generationId,omitempty"`
	ImageMetadata         map[string]json.RawMessage `json:"imageMetadata,omitempty"`
	ImageRef              json.RawMessage            `json:"imageRef,omitempty"`
	InputImages           json.RawMessage            `json:"inputImages,omitempty"`
	Result                string                     `json:"result,omitempty"`
	RevisedPrompt         *string                    `json:"revisedPrompt,omitempty"`
	SavedPath             *string                    `json:"savedPath,omitempty"`
	Status                string                     `json:"status"`
	TransparentBackground *bool                      `json:"transparentBackground,omitempty"`
}

// ReviewModeItem 是进入/离开评审模式的边界条目。
type ReviewModeItem struct {
	Review string `json:"review"`
}

// ContextCompactionItem 是上下文压缩边界条目。
type ContextCompactionItem struct{}

// ThreadItem 是 Codex 线程条目的多态包装。Type/ID/时间戳在协议里和载荷平铺，
// 这里拆成公共字段 + 按 Type 唯一非空的载荷指针。Raw 始终保存原始 JSON，
// 供投影缓存保留未来版本新增的未知字段。
type ThreadItem struct {
	Type          ThreadItemType
	ID            string
	StartedAtMs   *int64
	CompletedAtMs *int64
	Raw           json.RawMessage

	UserMessage         *UserMessageItem
	HookPrompt          *HookPromptItem
	AgentMessage        *AgentMessageItem
	FunctionCallOutput  *FunctionCallOutputItem
	Plan                *PlanItem
	Reasoning           *ReasoningItem
	CommandExecution    *CommandExecutionItem
	FileChange          *FileChangeItem
	MCPToolCall         *MCPToolCallItem
	DynamicToolCall     *DynamicToolCallItem
	CollabAgentToolCall *CollabAgentToolCallItem
	SubAgentActivity    *SubAgentActivityItem
	WebSearch           *WebSearchItem
	ImageView           *ImageViewItem
	Sleep               *SleepItem
	ImageGeneration     *ImageGenerationItem
	EnteredReviewMode   *ReviewModeItem
	ExitedReviewMode    *ReviewModeItem
	ContextCompaction   *ContextCompactionItem

	// Unknown 保存未识别类型的完整原始 JSON；类型已知时为 nil。
	Unknown json.RawMessage
}

type threadItemEnvelope struct {
	Type          ThreadItemType `json:"type"`
	ID            string         `json:"id"`
	StartedAtMs   *int64         `json:"startedAtMs"`
	CompletedAtMs *int64         `json:"completedAtMs"`
}

// UnmarshalJSON 先读公共信封，再按 type 解码载荷；未知类型保留原始字节而不报错。
func (i *ThreadItem) UnmarshalJSON(data []byte) error {
	var env threadItemEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("codex: 解析 ThreadItem 信封: %w", err)
	}
	i.Type = env.Type
	i.ID = env.ID
	i.StartedAtMs = env.StartedAtMs
	i.CompletedAtMs = env.CompletedAtMs
	i.Raw = append(json.RawMessage(nil), data...)
	*i = ThreadItem{
		Type:          i.Type,
		ID:            i.ID,
		StartedAtMs:   i.StartedAtMs,
		CompletedAtMs: i.CompletedAtMs,
		Raw:           i.Raw,
	}

	decode := func(dst any) error {
		if err := json.Unmarshal(data, dst); err != nil {
			return fmt.Errorf("codex: 解析 %s 条目: %w", env.Type, err)
		}
		return nil
	}
	switch env.Type {
	case ThreadItemUserMessage:
		i.UserMessage = &UserMessageItem{}
		return decode(i.UserMessage)
	case ThreadItemHookPrompt:
		i.HookPrompt = &HookPromptItem{}
		return decode(i.HookPrompt)
	case ThreadItemAgentMessage:
		i.AgentMessage = &AgentMessageItem{}
		return decode(i.AgentMessage)
	case ThreadItemFunctionCallOutput:
		i.FunctionCallOutput = &FunctionCallOutputItem{}
		return decode(i.FunctionCallOutput)
	case ThreadItemPlan:
		i.Plan = &PlanItem{}
		return decode(i.Plan)
	case ThreadItemReasoning:
		i.Reasoning = &ReasoningItem{}
		return decode(i.Reasoning)
	case ThreadItemCommandExecution:
		i.CommandExecution = &CommandExecutionItem{}
		return decode(i.CommandExecution)
	case ThreadItemFileChange:
		i.FileChange = &FileChangeItem{}
		return decode(i.FileChange)
	case ThreadItemMCPToolCall:
		i.MCPToolCall = &MCPToolCallItem{}
		return decode(i.MCPToolCall)
	case ThreadItemDynamicToolCall:
		i.DynamicToolCall = &DynamicToolCallItem{}
		return decode(i.DynamicToolCall)
	case ThreadItemCollabAgentToolCall:
		i.CollabAgentToolCall = &CollabAgentToolCallItem{}
		return decode(i.CollabAgentToolCall)
	case ThreadItemSubAgentActivity:
		i.SubAgentActivity = &SubAgentActivityItem{}
		return decode(i.SubAgentActivity)
	case ThreadItemWebSearch:
		i.WebSearch = &WebSearchItem{}
		return decode(i.WebSearch)
	case ThreadItemImageView:
		i.ImageView = &ImageViewItem{}
		return decode(i.ImageView)
	case ThreadItemSleep:
		i.Sleep = &SleepItem{}
		return decode(i.Sleep)
	case ThreadItemImageGeneration:
		i.ImageGeneration = &ImageGenerationItem{}
		return decode(i.ImageGeneration)
	case ThreadItemEnteredReviewMode:
		i.EnteredReviewMode = &ReviewModeItem{}
		return decode(i.EnteredReviewMode)
	case ThreadItemExitedReviewMode:
		i.ExitedReviewMode = &ReviewModeItem{}
		return decode(i.ExitedReviewMode)
	case ThreadItemContextCompaction:
		i.ContextCompaction = &ContextCompactionItem{}
		return decode(i.ContextCompaction)
	default:
		i.Unknown = append(json.RawMessage(nil), data...)
		return nil
	}
}

// payload 返回当前类型对应的载荷指针，供 MarshalJSON 合并原始 JSON 时使用。
func (i *ThreadItem) payload() any {
	switch i.Type {
	case ThreadItemUserMessage:
		return i.UserMessage
	case ThreadItemHookPrompt:
		return i.HookPrompt
	case ThreadItemAgentMessage:
		return i.AgentMessage
	case ThreadItemFunctionCallOutput:
		return i.FunctionCallOutput
	case ThreadItemPlan:
		return i.Plan
	case ThreadItemReasoning:
		return i.Reasoning
	case ThreadItemCommandExecution:
		return i.CommandExecution
	case ThreadItemFileChange:
		return i.FileChange
	case ThreadItemMCPToolCall:
		return i.MCPToolCall
	case ThreadItemDynamicToolCall:
		return i.DynamicToolCall
	case ThreadItemCollabAgentToolCall:
		return i.CollabAgentToolCall
	case ThreadItemSubAgentActivity:
		return i.SubAgentActivity
	case ThreadItemWebSearch:
		return i.WebSearch
	case ThreadItemImageView:
		return i.ImageView
	case ThreadItemSleep:
		return i.Sleep
	case ThreadItemImageGeneration:
		return i.ImageGeneration
	case ThreadItemEnteredReviewMode:
		return i.EnteredReviewMode
	case ThreadItemExitedReviewMode:
		return i.ExitedReviewMode
	case ThreadItemContextCompaction:
		return i.ContextCompaction
	default:
		return nil
	}
}

// MarshalJSON 优先原样输出解码时保存的 Raw，保证未来 Codex 新增的字段
// 在回写投影或导出时不丢；手工构造（Raw 为空）时再按类型拼装协议对象。
// 如果调用方修改了解码后的载荷，必须清空 Raw 才会重新编码。
func (i ThreadItem) MarshalJSON() ([]byte, error) {
	if len(i.Unknown) > 0 {
		return i.Unknown, nil
	}
	if len(i.Raw) > 0 {
		return i.Raw, nil
	}
	p := i.payload()
	if p == nil || (reflect.ValueOf(p).Kind() == reflect.Pointer && reflect.ValueOf(p).IsNil()) {
		return nil, fmt.Errorf("codex: ThreadItem %q 缺少载荷", i.Type)
	}
	body, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("codex: 编码 %s 条目载荷: %w", i.Type, err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("codex: 展开 %s 条目载荷: %w", i.Type, err)
	}
	if raw == nil {
		raw = map[string]json.RawMessage{}
	}
	setRaw := func(key string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		raw[key] = b
		return nil
	}
	if err := setRaw("type", i.Type); err != nil {
		return nil, err
	}
	if err := setRaw("id", i.ID); err != nil {
		return nil, err
	}
	if i.StartedAtMs != nil {
		if err := setRaw("startedAtMs", i.StartedAtMs); err != nil {
			return nil, err
		}
	}
	if i.CompletedAtMs != nil {
		if err := setRaw("completedAtMs", i.CompletedAtMs); err != nil {
			return nil, err
		}
	}
	return json.Marshal(raw)
}

// SourceKind 把 Thread.source 折成来源种类名。source 可能是字符串，
// 也可能是 {custom: ...} 或 {subAgent: ...} 对象。
func (t Thread) SourceKind() string {
	return sessionSourceKind(t.Source)
}

func sessionSourceKind(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		for _, key := range []string{"subAgent", "custom"} {
			if _, ok := obj[key]; ok {
				return key
			}
		}
	}
	return ""
}

// Thread 是 Codex 原生 Thread 元数据。Turns 只在 thread/read（includeTurns）、
// thread/resume、thread/fork 响应里可能非空。
type Thread struct {
	ID              string          `json:"id"`
	SessionID       string          `json:"sessionId"`
	CLIVersion      string          `json:"cliVersion"`
	Cwd             string          `json:"cwd"`
	Name            string          `json:"name"`
	Preview         string          `json:"preview"`
	CreatedAt       int64           `json:"createdAt"`
	UpdatedAt       int64           `json:"updatedAt"`
	RecencyAt       *int64          `json:"recencyAt,omitempty"`
	Source          json.RawMessage `json:"source"`
	ModelProvider   string          `json:"modelProvider"`
	Model           string          `json:"model"`
	ReasoningEffort string          `json:"reasoningEffort"`
	ParentThreadID  string          `json:"parentThreadId"`
	Ephemeral       bool            `json:"ephemeral"`
	ForkedFromID    string          `json:"forkedFromId"`
	Path            string          `json:"path"`
	Originator      string          `json:"originator"`
	ProjectID       string          `json:"projectId"`
	ThreadSource    *string         `json:"threadSource,omitempty"`
	Status          ThreadStatus    `json:"status"`
	Turns           []Turn          `json:"turns"`
	GitInfo         json.RawMessage `json:"gitInfo,omitempty"`
	Extra           json.RawMessage `json:"extra,omitempty"`
}

// ThreadStatus 是 Thread.status 对象。
type ThreadStatus struct {
	Type        ThreadStatusType   `json:"type"`
	ActiveFlags []ThreadActiveFlag `json:"activeFlags,omitempty"`
}

// Turn 是 Thread 里的一轮工作。
type Turn struct {
	ID           string        `json:"id"`
	Items        []ThreadItem  `json:"items"`
	ItemsView    TurnItemsView `json:"itemsView,omitempty"`
	Status       TurnStatus    `json:"status"`
	Error        *TurnError    `json:"error,omitempty"`
	StartedAt    *int64        `json:"startedAt,omitempty"`
	CompletedAt  *int64        `json:"completedAt,omitempty"`
	DurationMs   *int64        `json:"durationMs,omitempty"`
	ClientTurnID *string       `json:"clientTurnId,omitempty"`
	RootTurnID   *string       `json:"rootTurnId,omitempty"`
}

// TurnError 是失败回合或 error 通知里的错误信息。
type TurnError struct {
	Message           string          `json:"message"`
	AdditionalDetails *string         `json:"additionalDetails,omitempty"`
	CodexErrorInfo    json.RawMessage `json:"codexErrorInfo,omitempty"`
	Misalignment      json.RawMessage `json:"misalignment,omitempty"`
}

// TokenUsageBreakdown 是一组 token 计量；cacheWriteInputTokens 在旧数据里可能缺失。
type TokenUsageBreakdown struct {
	CacheWriteInputTokens int64 `json:"cacheWriteInputTokens,omitempty"`
	CachedInputTokens     int64 `json:"cachedInputTokens"`
	InputTokens           int64 `json:"inputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
	ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
	TotalTokens           int64 `json:"totalTokens"`
}

// ThreadTokenUsage 是 thread/tokenUsage 与 thread/tokenUsage/updated 的载荷。
type ThreadTokenUsage struct {
	Last               TokenUsageBreakdown `json:"last"`
	Total              TokenUsageBreakdown `json:"total"`
	ModelContextWindow *int64              `json:"modelContextWindow"`
}

// ThreadGoal 是 Thread 目标状态。
type ThreadGoal struct {
	ThreadID        string           `json:"threadId"`
	Objective       string           `json:"objective"`
	Status          ThreadGoalStatus `json:"status"`
	TokensUsed      int64            `json:"tokensUsed"`
	TimeUsedSeconds int64            `json:"timeUsedSeconds"`
	TokenBudget     *int64           `json:"tokenBudget"`
	CreatedAt       int64            `json:"createdAt"`
	UpdatedAt       int64            `json:"updatedAt"`
}

// ThreadBackgroundTerminal 是 thread/backgroundTerminals/list 返回的后台终端。
type ThreadBackgroundTerminal struct {
	Command    string   `json:"command"`
	CpuPercent *float64 `json:"cpuPercent,omitempty"`
	Cwd        string   `json:"cwd"`
	ItemID     string   `json:"itemId"`
	OsPid      *uint32  `json:"osPid,omitempty"`
	ProcessID  string   `json:"processId"`
	RssKb      *uint64  `json:"rssKb,omitempty"`
}

// ThreadListResponse 是 thread/list 的响应。
type ThreadListResponse struct {
	Data            []Thread                   `json:"data"`
	NextCursor      *string                    `json:"nextCursor,omitempty"`
	BackwardsCursor *string                    `json:"backwardsCursor,omitempty"`
	ReadStates      map[string]json.RawMessage `json:"readStates,omitempty"`
}

// ThreadReadResponse 是 thread/read 的响应。
type ThreadReadResponse struct {
	Thread    Thread          `json:"thread"`
	ReadState json.RawMessage `json:"readState,omitempty"`
}

// ThreadListEntry 是 thread/items/list 的一条条目。
type ThreadListEntry struct {
	TurnID         string     `json:"turnId"`
	Item           ThreadItem `json:"item"`
	StartedAtMs    *int64     `json:"startedAtMs,omitempty"`
	CompletedAtMs  *int64     `json:"completedAtMs,omitempty"`
	OutputDeferred bool       `json:"outputDeferred,omitempty"`
}

// ThreadItemsListResponse 是 thread/items/list 的响应。
type ThreadItemsListResponse struct {
	Data            []ThreadListEntry `json:"data"`
	NextCursor      *string           `json:"nextCursor,omitempty"`
	BackwardsCursor *string           `json:"backwardsCursor,omitempty"`
}

// ThreadTurnsListResponse 是 thread/turns/list 的响应。
type ThreadTurnsListResponse struct {
	Data            []Turn  `json:"data"`
	NextCursor      *string `json:"nextCursor,omitempty"`
	BackwardsCursor *string `json:"backwardsCursor,omitempty"`
	ItemsRevision   *string `json:"itemsRevision,omitempty"`
}

// ThreadRuntimeSettings 是 thread/start、resume、fork 响应共有的生效配置。
type ThreadRuntimeSettings struct {
	Thread            Thread          `json:"thread"`
	Cwd               string          `json:"cwd"`
	Model             string          `json:"model"`
	ModelProvider     string          `json:"modelProvider"`
	ReasoningEffort   string          `json:"reasoningEffort"`
	ApprovalPolicy    json.RawMessage `json:"approvalPolicy"`
	ApprovalsReviewer string          `json:"approvalsReviewer"`
	Sandbox           json.RawMessage `json:"sandbox"`
}

// ThreadStartResponse 是 thread/start 的响应。
type ThreadStartResponse struct {
	ThreadRuntimeSettings
}

// ThreadResumeResponse 是 thread/resume 的响应。
type ThreadResumeResponse struct {
	ThreadRuntimeSettings
	InitialTurnsPage     json.RawMessage `json:"initialTurnsPage,omitempty"`
	ItemsBackwardsCursor *string         `json:"itemsBackwardsCursor,omitempty"`
	ItemsRevision        *string         `json:"itemsRevision,omitempty"`
	TurnsBackwardsCursor *string         `json:"turnsBackwardsCursor,omitempty"`
}

// ThreadForkResponse 是 thread/fork 的响应。
type ThreadForkResponse struct {
	ThreadRuntimeSettings
}

// TurnStartResponse 是 turn/start 的响应。
type TurnStartResponse struct {
	Turn Turn `json:"turn"`
}

// ThreadGoalGetResponse 是 thread/goal/get 的响应；没有目标时 Goal 为 nil。
type ThreadGoalGetResponse struct {
	Goal *ThreadGoal `json:"goal"`
}

// ThreadGoalSetResponse 是 thread/goal/set 的响应。
type ThreadGoalSetResponse struct {
	Goal ThreadGoal `json:"goal"`
}

// ThreadBackgroundTerminalsListResponse 是后台终端列表响应。
type ThreadBackgroundTerminalsListResponse struct {
	Data       []ThreadBackgroundTerminal `json:"data"`
	NextCursor *string                    `json:"nextCursor,omitempty"`
}

// 以下是 Phase 1 运行时直接调用的 Thread / Turn 生命周期 RPC 参数。
// 字段保持协议原名；可空/联合类型用 RawMessage 或指针承接，避免把未知值错误折平。

// ThreadStartParams 是 thread/start 的参数。
type ThreadStartParams struct {
	ApprovalPolicy        json.RawMessage `json:"approvalPolicy,omitempty"`
	ApprovalsReviewer     string          `json:"approvalsReviewer,omitempty"`
	BaseInstructions      *string         `json:"baseInstructions,omitempty"`
	Config                map[string]any  `json:"config,omitempty"`
	Cwd                   string          `json:"cwd,omitempty"`
	DeveloperInstructions *string         `json:"developerInstructions,omitempty"`
	Ephemeral             *bool           `json:"ephemeral,omitempty"`
	Model                 string          `json:"model,omitempty"`
	ModelProvider         string          `json:"modelProvider,omitempty"`
	Sandbox               string          `json:"sandbox,omitempty"`
	ServiceTier           *string         `json:"serviceTier,omitempty"`
}

// ThreadResumeParams 是 thread/resume 的参数。
type ThreadResumeParams struct {
	ApprovalPolicy        json.RawMessage `json:"approvalPolicy,omitempty"`
	ApprovalsReviewer     string          `json:"approvalsReviewer,omitempty"`
	BaseInstructions      *string         `json:"baseInstructions,omitempty"`
	Config                map[string]any  `json:"config,omitempty"`
	Cwd                   string          `json:"cwd,omitempty"`
	DeveloperInstructions *string         `json:"developerInstructions,omitempty"`
	ExcludeTurns          bool            `json:"excludeTurns,omitempty"`
	Model                 string          `json:"model,omitempty"`
	ModelProvider         string          `json:"modelProvider,omitempty"`
	Sandbox               string          `json:"sandbox,omitempty"`
	ServiceTier           *string         `json:"serviceTier,omitempty"`
	ThreadID              string          `json:"threadId"`
}

// ThreadForkParams 是 thread/fork 的参数。LastTurnID 与 BeforeTurnID 互斥。
type ThreadForkParams struct {
	ApprovalPolicy        json.RawMessage `json:"approvalPolicy,omitempty"`
	ApprovalsReviewer     string          `json:"approvalsReviewer,omitempty"`
	BeforeTurnID          *string         `json:"beforeTurnId,omitempty"`
	Config                map[string]any  `json:"config,omitempty"`
	Cwd                   string          `json:"cwd,omitempty"`
	DeveloperInstructions *string         `json:"developerInstructions,omitempty"`
	Ephemeral             bool            `json:"ephemeral,omitempty"`
	ExcludeTurns          bool            `json:"excludeTurns,omitempty"`
	LastTurnID            *string         `json:"lastTurnId,omitempty"`
	Model                 string          `json:"model,omitempty"`
	ModelProvider         string          `json:"modelProvider,omitempty"`
	Sandbox               string          `json:"sandbox,omitempty"`
	ThreadID              string          `json:"threadId"`
}

// ThreadReadParams 是 thread/read 的参数。
type ThreadReadParams struct {
	IncludeTurns bool   `json:"includeTurns,omitempty"`
	ThreadID     string `json:"threadId"`
}

// ThreadListParams 是 thread/list 的参数。
type ThreadListParams struct {
	AncestorThreadID       *string         `json:"ancestorThreadId,omitempty"`
	Archived               *bool           `json:"archived,omitempty"`
	AttachedToThreadID     *string         `json:"attachedToThreadId,omitempty"`
	CurrentAccountOnly     bool            `json:"currentAccountOnly,omitempty"`
	Cursor                 *string         `json:"cursor,omitempty"`
	Cwd                    json.RawMessage `json:"cwd,omitempty"`
	ExcludedThreadIDs      []string        `json:"excludedThreadIds,omitempty"`
	IncludeAttachedThreads bool            `json:"includeAttachedThreads,omitempty"`
	IncludedThreadIDs      []string        `json:"includedThreadIds,omitempty"`
	Limit                  *uint32         `json:"limit,omitempty"`
	ModelProviders         []string        `json:"modelProviders,omitempty"`
	ParentThreadID         *string         `json:"parentThreadId,omitempty"`
	SearchTerm             *string         `json:"searchTerm,omitempty"`
	SortDirection          string          `json:"sortDirection,omitempty"`
	SortKey                string          `json:"sortKey,omitempty"`
	SourceKinds            []string        `json:"sourceKinds,omitempty"`
	UseStateDBOnly         bool            `json:"useStateDbOnly,omitempty"`
}

// ThreadItemsListParams 是 thread/items/list 的参数。
type ThreadItemsListParams struct {
	Cursor        json.RawMessage `json:"cursor,omitempty"`
	DeferImages   bool            `json:"deferImages,omitempty"`
	Limit         *uint32         `json:"limit,omitempty"`
	SortDirection string          `json:"sortDirection,omitempty"`
	ThreadID      string          `json:"threadId"`
	TurnID        *string         `json:"turnId,omitempty"`
}

// ThreadTurnsListParams 是 thread/turns/list 的参数。
type ThreadTurnsListParams struct {
	Cursor        *string `json:"cursor,omitempty"`
	DeferImages   bool    `json:"deferImages,omitempty"`
	ItemsView     string  `json:"itemsView,omitempty"`
	Limit         *uint32 `json:"limit,omitempty"`
	SortDirection string  `json:"sortDirection,omitempty"`
	ThreadID      string  `json:"threadId"`
}

// ThreadSetNameParams 是 thread/name/set 的参数。
type ThreadSetNameParams struct {
	ThreadID string `json:"threadId"`
	Name     string `json:"name"`
}

// ThreadIDParams 是只带 threadId 的请求参数（归档、取消归档、压缩等共用）。
type ThreadIDParams struct {
	ThreadID string `json:"threadId"`
}

// ThreadDeleteParams 是 thread/delete 的参数。
type ThreadDeleteParams struct {
	ThreadID         string   `json:"threadId"`
	SavedSideChatIDs []string `json:"savedSideChatIds,omitempty"`
}

// ThreadGoalSetParams 是 thread/goal/set 的参数。
type ThreadGoalSetParams struct {
	ThreadID    string           `json:"threadId"`
	Objective   *string          `json:"objective,omitempty"`
	Origin      string           `json:"origin,omitempty"`
	Status      ThreadGoalStatus `json:"status,omitempty"`
	TokenBudget *int64           `json:"tokenBudget,omitempty"`
}

// ThreadGoalClearParams 是 thread/goal/clear 的参数。
type ThreadGoalClearParams struct {
	ThreadID string `json:"threadId"`
	Origin   string `json:"origin,omitempty"`
}

// TurnStartParams 是 turn/start 的参数。
type TurnStartParams struct {
	ApprovalPolicy      json.RawMessage `json:"approvalPolicy,omitempty"`
	ApprovalsReviewer   string          `json:"approvalsReviewer,omitempty"`
	ClientUserMessageID *string         `json:"clientUserMessageId,omitempty"`
	Cwd                 string          `json:"cwd,omitempty"`
	Effort              string          `json:"effort,omitempty"`
	Input               []UserInput     `json:"input"`
	Model               string          `json:"model,omitempty"`
	SandboxPolicy       json.RawMessage `json:"sandboxPolicy,omitempty"`
	ServiceTier         *string         `json:"serviceTier,omitempty"`
	ThreadID            string          `json:"threadId"`
}

// TurnSteerParams 是 turn/steer 的参数；ExpectedTurnID 是前置条件，必须匹配当前活跃回合。
type TurnSteerParams struct {
	ClientUserMessageID *string     `json:"clientUserMessageId,omitempty"`
	ExpectedTurnID      string      `json:"expectedTurnId"`
	Input               []UserInput `json:"input"`
	ThreadID            string      `json:"threadId"`
}

// TurnInterruptParams 是 turn/interrupt 的参数。
type TurnInterruptParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

// 以下是 Phase 1 运行时需要直接订阅的关键通知方法名。
const (
	NotifyTurnStarted                 = "turn/started"
	NotifyTurnCompleted               = "turn/completed"
	NotifyItemStarted                 = "item/started"
	NotifyItemCompleted               = "item/completed"
	NotifyAgentMessageDelta           = "item/agentMessage/delta"
	NotifyReasoningSummaryTextDelta   = "item/reasoning/summaryTextDelta"
	NotifyReasoningSummaryPartAdded   = "item/reasoning/summaryPartAdded"
	NotifyReasoningTextDelta          = "item/reasoning/textDelta"
	NotifyCommandExecutionOutputDelta = "item/commandExecution/outputDelta"
	NotifyTerminalInteraction         = "item/commandExecution/terminalInteraction"
	NotifyFileChangePatchUpdated      = "item/fileChange/patchUpdated"
	NotifyFileChangeOutputDelta       = "item/fileChange/outputDelta"
	NotifyPlanDelta                   = "item/plan/delta"
	NotifyMCPToolCallProgress         = "item/mcpToolCall/progress"
	NotifyThreadStarted               = "thread/started"
	NotifyThreadNameUpdated           = "thread/name/updated"
	NotifyThreadArchived              = "thread/archived"
	NotifyThreadUnarchived            = "thread/unarchived"
	NotifyThreadDeleted               = "thread/deleted"
	NotifyThreadClosed                = "thread/closed"
	NotifyThreadStatusChanged         = "thread/status/changed"
	NotifyThreadTokenUsageUpdated     = "thread/tokenUsage/updated"
	NotifyThreadGoalUpdated           = "thread/goal/updated"
	NotifyThreadGoalCleared           = "thread/goal/cleared"
	NotifyTurnDiffUpdated             = "turn/diff/updated"
	NotifyContextCompacted            = "thread/compacted"
	NotifyError                       = "error"
	NotifyServerRequestResolved       = "serverRequest/resolved"
)

// TurnStartedNotification 是 turn/started 的载荷。
type TurnStartedNotification struct {
	ThreadID string `json:"threadId"`
	Turn     Turn   `json:"turn"`
}

// TurnCompletedNotification 是 turn/completed 的载荷。
type TurnCompletedNotification struct {
	ThreadID string `json:"threadId"`
	Turn     Turn   `json:"turn"`
}

// ItemStartedNotification 是 item/started 的载荷。
type ItemStartedNotification struct {
	ThreadID    string     `json:"threadId"`
	TurnID      string     `json:"turnId"`
	Item        ThreadItem `json:"item"`
	StartedAtMs int64      `json:"startedAtMs"`
}

// ItemCompletedNotification 是 item/completed 的载荷。
type ItemCompletedNotification struct {
	ThreadID          string     `json:"threadId"`
	TurnID            string     `json:"turnId"`
	Item              ThreadItem `json:"item"`
	CompletedAtMs     int64      `json:"completedAtMs"`
	ContentTokenCount *uint64    `json:"contentTokenCount,omitempty"`
}

// AgentMessageDeltaNotification 是 item/agentMessage/delta 的载荷。
type AgentMessageDeltaNotification struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	ItemID   string `json:"itemId"`
	Delta    string `json:"delta"`
}

// ReasoningSummaryTextDeltaNotification 是思考摘要增量。
type ReasoningSummaryTextDeltaNotification struct {
	ThreadID     string `json:"threadId"`
	TurnID       string `json:"turnId"`
	ItemID       string `json:"itemId"`
	SummaryIndex int64  `json:"summaryIndex"`
	Delta        string `json:"delta"`
}

// ReasoningSummaryPartAddedNotification 表示新的思考摘要段落开始。
type ReasoningSummaryPartAddedNotification struct {
	ThreadID     string `json:"threadId"`
	TurnID       string `json:"turnId"`
	ItemID       string `json:"itemId"`
	SummaryIndex int64  `json:"summaryIndex"`
}

// ReasoningTextDeltaNotification 是思考正文增量。
type ReasoningTextDeltaNotification struct {
	ThreadID     string `json:"threadId"`
	TurnID       string `json:"turnId"`
	ItemID       string `json:"itemId"`
	ContentIndex int64  `json:"contentIndex"`
	Delta        string `json:"delta"`
}

// CommandExecutionOutputDeltaNotification 是命令输出增量。
type CommandExecutionOutputDeltaNotification struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	ItemID   string `json:"itemId"`
	Delta    string `json:"delta"`
}

// TerminalInteractionNotification 是向已有终端写入的交互记录。
type TerminalInteractionNotification struct {
	ThreadID  string `json:"threadId"`
	TurnID    string `json:"turnId"`
	ItemID    string `json:"itemId"`
	ProcessID string `json:"processId"`
	Stdin     string `json:"stdin"`
}

// FileChangePatchUpdatedNotification 是文件变更的增量补丁快照。
type FileChangePatchUpdatedNotification struct {
	ThreadID string             `json:"threadId"`
	TurnID   string             `json:"turnId"`
	ItemID   string             `json:"itemId"`
	Changes  []FileUpdateChange `json:"changes"`
}

// PlanDeltaNotification 是计划条目的实验性流式增量。
type PlanDeltaNotification struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	ItemID   string `json:"itemId"`
	Delta    string `json:"delta"`
}

// MCPToolCallProgressNotification 是 MCP 工具进度消息。
type MCPToolCallProgressNotification struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	ItemID   string `json:"itemId"`
	Message  string `json:"message"`
}

// ThreadStartedNotification 是 thread/started 的载荷。
type ThreadStartedNotification struct {
	Thread Thread `json:"thread"`
}

// ThreadNameUpdatedNotification 是 thread/name/updated 的载荷。
type ThreadNameUpdatedNotification struct {
	ThreadID   string  `json:"threadId"`
	ThreadName *string `json:"threadName,omitempty"`
}

// ThreadIDNotification 是只带 threadId 的线程通知载荷（归档/删除/关闭等）。
type ThreadIDNotification struct {
	ThreadID string `json:"threadId"`
}

// ThreadStatusChangedNotification 是 thread/status/changed 的载荷。
type ThreadStatusChangedNotification struct {
	ThreadID string       `json:"threadId"`
	Status   ThreadStatus `json:"status"`
}

// ThreadTokenUsageUpdatedNotification 是 thread/tokenUsage/updated 的载荷。
type ThreadTokenUsageUpdatedNotification struct {
	ThreadID   string           `json:"threadId"`
	TurnID     string           `json:"turnId"`
	TokenUsage ThreadTokenUsage `json:"tokenUsage"`
}

// ThreadGoalUpdatedNotification 是 thread/goal/updated 的载荷。
type ThreadGoalUpdatedNotification struct {
	ThreadID string     `json:"threadId"`
	TurnID   *string    `json:"turnId,omitempty"`
	Goal     ThreadGoal `json:"goal"`
}

// TurnDiffUpdatedNotification 是 turn/diff/updated 的载荷。
type TurnDiffUpdatedNotification struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	Diff     string `json:"diff"`
}

// ContextCompactedNotification 是已废弃但仍可能由旧 Codex 发出的压缩通知。
type ContextCompactedNotification struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

// ErrorNotification 是独占 error 方法的载荷。
type ErrorNotification struct {
	ThreadID  string    `json:"threadId"`
	TurnID    string    `json:"turnId"`
	Error     TurnError `json:"error"`
	WillRetry bool      `json:"willRetry"`
}

// ServerRequestResolvedNotification 表示某个服务端请求已被处理或撤回。
type ServerRequestResolvedNotification struct {
	RequestID json.RawMessage `json:"requestId"`
	ThreadID  string          `json:"threadId"`
}
