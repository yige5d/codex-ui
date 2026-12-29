package codex

import (
	"encoding/json"
	"reflect"
	"testing"
)

func assertJSONEqual(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("解析实际 JSON 失败: %v\n实际: %s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("解析期望 JSON 失败: %v\n期望: %s", err, want)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("JSON 不一致\n实际: %s\n期望: %s", got, want)
	}
}

func TestThreadItemDecodeAndRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		check func(t *testing.T, item *ThreadItem)
	}{
		{
			name: "userMessage",
			raw: `{"type":"userMessage","id":"u1","clientId":"c1","startedAtMs":1000,"completedAtMs":2000,
				"content":[{"type":"text","text":"你好","text_elements":[]},{"type":"image","url":"https://example.com/a.png"},{"type":"mention","name":"a.go","path":"/w/a.go"}],
				"futureField":{"x":1}}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.UserMessage == nil {
					t.Fatal("UserMessage = nil")
				}
				if item.UserMessage.ClientID == nil || *item.UserMessage.ClientID != "c1" {
					t.Fatalf("clientId = %v", item.UserMessage.ClientID)
				}
				if len(item.UserMessage.Content) != 3 {
					t.Fatalf("content len = %d", len(item.UserMessage.Content))
				}
				if item.UserMessage.Content[0].Text != "你好" {
					t.Fatalf("text = %q", item.UserMessage.Content[0].Text)
				}
				if item.UserMessage.Content[1].Type != UserInputImage || item.UserMessage.Content[1].URL != "https://example.com/a.png" {
					t.Fatalf("image content = %+v", item.UserMessage.Content[1])
				}
				if item.UserMessage.Content[2].Type != UserInputMention || item.UserMessage.Content[2].Name != "a.go" {
					t.Fatalf("mention content = %+v", item.UserMessage.Content[2])
				}
			},
		},
		{
			name: "hookPrompt",
			raw:  `{"type":"hookPrompt","id":"h1","fragments":[{"hookRunId":"run1","text":"hook 提示"}]}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.HookPrompt == nil || len(item.HookPrompt.Fragments) != 1 {
					t.Fatalf("HookPrompt = %+v", item.HookPrompt)
				}
				if item.HookPrompt.Fragments[0].HookRunID != "run1" || item.HookPrompt.Fragments[0].Text != "hook 提示" {
					t.Fatalf("fragment = %+v", item.HookPrompt.Fragments[0])
				}
			},
		},
		{
			name: "agentMessage",
			raw: `{"type":"agentMessage","id":"a1","text":"完成","phase":"final_answer","delivery":null,
				"fileEnvironment":{"cwd":"/w"},"questions":[{"id":"q1"}]}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.AgentMessage == nil {
					t.Fatal("AgentMessage = nil")
				}
				if item.AgentMessage.Text != "完成" || item.AgentMessage.Phase != MessagePhaseFinalAnswer {
					t.Fatalf("AgentMessage = %+v", item.AgentMessage)
				}
				if len(item.AgentMessage.FileEnvironment) == 0 || len(item.AgentMessage.Questions) == 0 {
					t.Fatalf("可选字段丢失: %+v", item.AgentMessage)
				}
			},
		},
		{
			name: "functionCallOutput",
			raw: `{"type":"functionCallOutput","id":"f1","name":"lookup","namespace":"ns","isSteer":true,
				"kind":"tool","output":[{"type":"input_text","text":"ok"}]}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.FunctionCallOutput == nil {
					t.Fatal("FunctionCallOutput = nil")
				}
				if item.FunctionCallOutput.Name != "lookup" || !item.FunctionCallOutput.IsSteer {
					t.Fatalf("FunctionCallOutput = %+v", item.FunctionCallOutput)
				}
				if string(item.FunctionCallOutput.Output) != `[{"type":"input_text","text":"ok"}]` {
					t.Fatalf("output = %s", item.FunctionCallOutput.Output)
				}
			},
		},
		{
			name: "plan",
			raw:  `{"type":"plan","id":"p1","text":"1. 做 A\n2. 做 B"}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.Plan == nil || item.Plan.Text == "" {
					t.Fatalf("Plan = %+v", item.Plan)
				}
			},
		},
		{
			name: "reasoning",
			raw:  `{"type":"reasoning","id":"r1","summary":["先看代码"],"content":["完整推理"]}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.Reasoning == nil || len(item.Reasoning.Summary) != 1 || len(item.Reasoning.Content) != 1 {
					t.Fatalf("Reasoning = %+v", item.Reasoning)
				}
			},
		},
		{
			name: "commandExecution",
			raw: `{"type":"commandExecution","id":"cmd1","command":"ls -la","cwd":"/w","status":"completed",
				"commandActions":[{"type":"unknown","command":"ls -la"}],"aggregatedOutput":"total 0\n",
				"exitCode":0,"durationMs":42,"processId":"proc1","source":"agent","futureFlag":true}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.CommandExecution == nil {
					t.Fatal("CommandExecution = nil")
				}
				ce := item.CommandExecution
				if ce.Command != "ls -la" || ce.Cwd != "/w" || ce.Status != CommandExecutionCompleted {
					t.Fatalf("CommandExecution = %+v", ce)
				}
				if ce.ExitCode == nil || *ce.ExitCode != 0 || ce.DurationMs == nil || *ce.DurationMs != 42 {
					t.Fatalf("退出码/耗时 = %+v", ce)
				}
				if ce.ProcessID == nil || *ce.ProcessID != "proc1" {
					t.Fatalf("processId = %v", ce.ProcessID)
				}
			},
		},
		{
			name: "fileChange",
			raw: `{"type":"fileChange","id":"fc1","status":"completed","changes":[
				{"path":"a.go","kind":{"type":"update","move_path":"b.go"},"diff":"@@ -1 +1 @@"},
				{"path":"new.txt","kind":{"type":"add"},"diff":"+hi"}]}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.FileChange == nil || len(item.FileChange.Changes) != 2 {
					t.Fatalf("FileChange = %+v", item.FileChange)
				}
				if item.FileChange.Changes[0].Kind.MovePath == nil || *item.FileChange.Changes[0].Kind.MovePath != "b.go" {
					t.Fatalf("move_path = %v", item.FileChange.Changes[0].Kind.MovePath)
				}
				if item.FileChange.Changes[1].Kind.Type != "add" {
					t.Fatalf("kind = %+v", item.FileChange.Changes[1].Kind)
				}
			},
		},
		{
			name: "mcpToolCall",
			raw: `{"type":"mcpToolCall","id":"m1","server":"github","tool":"create_issue","status":"completed",
				"arguments":{"title":"bug"},"durationMs":120,"result":{"content":[{"type":"text","text":"#1"}],"structuredContent":{"number":1}},
				"readOnlyHint":false,"mcpAppResourceUri":"ui://x","extra":"keep"}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.MCPToolCall == nil {
					t.Fatal("MCPToolCall = nil")
				}
				m := item.MCPToolCall
				if m.Server != "github" || m.Tool != "create_issue" || m.Status != MCPToolCallCompleted {
					t.Fatalf("MCPToolCall = %+v", m)
				}
				if m.Result == nil || len(m.Result.Content) != 1 || string(m.Result.StructuredContent) != `{"number":1}` {
					t.Fatalf("result = %+v", m.Result)
				}
				if m.Error != nil {
					t.Fatalf("error = %+v", m.Error)
				}
			},
		},
		{
			name: "dynamicToolCall",
			raw: `{"type":"dynamicToolCall","id":"d1","tool":"weather","namespace":"ns","status":"failed",
				"success":false,"arguments":{"city":"上海"},"durationMs":9,"contentItems":[{"type":"inputText","text":"失败"}]}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.DynamicToolCall == nil {
					t.Fatal("DynamicToolCall = nil")
				}
				d := item.DynamicToolCall
				if d.Tool != "weather" || d.Status != DynamicToolCallFailed || d.Success == nil || *d.Success {
					t.Fatalf("DynamicToolCall = %+v", d)
				}
				if len(d.ContentItems) != 1 || d.ContentItems[0].Text != "失败" {
					t.Fatalf("contentItems = %+v", d.ContentItems)
				}
			},
		},
		{
			name: "collabAgentToolCall",
			raw: `{"type":"collabAgentToolCall","id":"c1","tool":"spawnAgent","status":"completed",
				"senderThreadId":"t1","receiverThreadIds":["t2"],"prompt":"查一下","model":"gpt-5","reasoningEffort":"high",
				"agentsStates":{"t2":{"status":"running","message":"正在查"}}}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.CollabAgentToolCall == nil {
					t.Fatal("CollabAgentToolCall = nil")
				}
				c := item.CollabAgentToolCall
				if c.Tool != CollabAgentSpawn || c.SenderThreadID != "t1" || len(c.ReceiverThreadIDs) != 1 {
					t.Fatalf("CollabAgentToolCall = %+v", c)
				}
				if c.AgentsStates["t2"].Status != CollabAgentRunning || c.AgentsStates["t2"].Message == nil {
					t.Fatalf("agentsStates = %+v", c.AgentsStates)
				}
			},
		},
		{
			name: "subAgentActivity",
			raw: `{"type":"subAgentActivity","id":"sa1","agentPath":"/agents/a","agentThreadId":"t2","kind":"started",
				"model":"gpt-5-mini","reasoningEffort":"low"}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.SubAgentActivity == nil {
					t.Fatal("SubAgentActivity = nil")
				}
				s := item.SubAgentActivity
				if s.AgentThreadID != "t2" || s.Kind != SubAgentActivityStarted || s.Model == nil || *s.Model != "gpt-5-mini" {
					t.Fatalf("SubAgentActivity = %+v", s)
				}
			},
		},
		{
			name: "webSearch",
			raw: `{"type":"webSearch","id":"ws1","query":"codex app-server","action":{"type":"search","query":"codex app-server"},
				"results":[{"title":"文档","url":"https://example.com"}]}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.WebSearch == nil || item.WebSearch.Query != "codex app-server" {
					t.Fatalf("WebSearch = %+v", item.WebSearch)
				}
				if len(item.WebSearch.Action) == 0 || len(item.WebSearch.Results) != 1 {
					t.Fatalf("WebSearch = %+v", item.WebSearch)
				}
			},
		},
		{
			name: "imageView",
			raw:  `{"type":"imageView","id":"iv1","path":"/w/a.png"}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.ImageView == nil || item.ImageView.Path != "/w/a.png" {
					t.Fatalf("ImageView = %+v", item.ImageView)
				}
			},
		},
		{
			name: "sleep",
			raw:  `{"type":"sleep","id":"sl1","durationMs":1500}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.Sleep == nil || item.Sleep.DurationMs != 1500 {
					t.Fatalf("Sleep = %+v", item.Sleep)
				}
			},
		},
		{
			name: "imageGeneration",
			raw: `{"type":"imageGeneration","id":"ig1","status":"completed","fileId":"file-1",
				"savedPath":"/tmp/a.png","generationId":"gen1","revisedPrompt":"一只猫","transparentBackground":false,
				"inputImages":[{"path":"/tmp/ref.png"}],"failure":null}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.ImageGeneration == nil {
					t.Fatal("ImageGeneration = nil")
				}
				ig := item.ImageGeneration
				if ig.Status != "completed" || ig.FileID != "file-1" || ig.SavedPath == nil || *ig.SavedPath != "/tmp/a.png" {
					t.Fatalf("ImageGeneration = %+v", ig)
				}
				if ig.RevisedPrompt == nil || *ig.RevisedPrompt != "一只猫" || len(ig.InputImages) == 0 {
					t.Fatalf("ImageGeneration = %+v", ig)
				}
			},
		},
		{
			name: "enteredReviewMode",
			raw:  `{"type":"enteredReviewMode","id":"er1","review":"review body"}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.EnteredReviewMode == nil || item.EnteredReviewMode.Review != "review body" {
					t.Fatalf("EnteredReviewMode = %+v", item.EnteredReviewMode)
				}
			},
		},
		{
			name: "exitedReviewMode",
			raw:  `{"type":"exitedReviewMode","id":"xr1","review":"done"}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.ExitedReviewMode == nil || item.ExitedReviewMode.Review != "done" {
					t.Fatalf("ExitedReviewMode = %+v", item.ExitedReviewMode)
				}
			},
		},
		{
			name: "contextCompaction",
			raw:  `{"type":"contextCompaction","id":"cc1"}`,
			check: func(t *testing.T, item *ThreadItem) {
				if item.ContextCompaction == nil {
					t.Fatal("ContextCompaction = nil")
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var item ThreadItem
			if err := json.Unmarshal([]byte(tt.raw), &item); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if string(item.Type) != tt.name {
				t.Fatalf("Type = %q, want %q", item.Type, tt.name)
			}
			if item.ID == "" {
				t.Fatal("ID 为空")
			}
			if len(item.Raw) == 0 {
				t.Fatal("Raw 未保留")
			}
			if len(item.Unknown) != 0 {
				t.Fatalf("未知类型不应有已知载荷: %s", item.Unknown)
			}
			tt.check(t, &item)
			got, err := json.Marshal(item)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			assertJSONEqual(t, got, tt.raw)
		})
	}
}

func TestThreadItemUnknownTypePreserved(t *testing.T) {
	raw := `{"type":"futureItem","id":"f1","startedAtMs":123,"payload":{"x":[1,2]},"unknown":true}`
	var item ThreadItem
	if err := json.Unmarshal([]byte(raw), &item); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if item.Type != "futureItem" || item.ID != "f1" {
		t.Fatalf("信封 = %+v", item)
	}
	if item.StartedAtMs == nil || *item.StartedAtMs != 123 {
		t.Fatalf("startedAtMs = %v", item.StartedAtMs)
	}
	if len(item.Unknown) == 0 || string(item.Unknown) != raw {
		t.Fatalf("Unknown = %s", item.Unknown)
	}
	got, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(got) != raw {
		t.Fatalf("未知条目未原样输出: %s", got)
	}
}

func TestThreadItemConstructedMarshal(t *testing.T) {
	start := int64(1700000000123)
	item := ThreadItem{
		Type:        ThreadItemCommandExecution,
		ID:          "cmd1",
		StartedAtMs: &start,
		CommandExecution: &CommandExecutionItem{
			Command: "echo hi",
			Cwd:     "/w",
			Status:  CommandExecutionCompleted,
		},
	}
	got, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	assertJSONEqual(t, got, `{"type":"commandExecution","id":"cmd1","startedAtMs":1700000000123,
		"command":"echo hi","cwd":"/w","status":"completed","commandActions":null}`)

	if _, err := json.Marshal(ThreadItem{Type: ThreadItemPlan, ID: "p"}); err == nil {
		t.Fatal("缺少载荷时应报错")
	}
}

func TestThreadItemInvalidJSON(t *testing.T) {
	var item ThreadItem
	if err := json.Unmarshal([]byte(`{"type":"agentMessage"`), &item); err == nil {
		t.Fatal("非法 JSON 应报错")
	}
}

func TestUserInputVariants(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		check func(t *testing.T, u UserInput)
	}{
		{
			name: "text",
			raw:  `{"type":"text","text":"你好","text_elements":[{"byteRange":{"start":0,"end":6}}]}`,
			check: func(t *testing.T, u UserInput) {
				if u.Text != "你好" || len(u.TextElements) != 1 {
					t.Fatalf("text = %+v", u)
				}
			},
		},
		{
			name: "image_url",
			raw:  `{"type":"image","url":"https://example.com/a.png","detail":"high"}`,
			check: func(t *testing.T, u UserInput) {
				if u.URL != "https://example.com/a.png" || u.Detail != "high" {
					t.Fatalf("image = %+v", u)
				}
			},
		},
		{
			name: "image_file_id",
			raw:  `{"type":"image","fileId":"file-1"}`,
			check: func(t *testing.T, u UserInput) {
				if u.FileID != "file-1" {
					t.Fatalf("image = %+v", u)
				}
			},
		},
		{
			name: "localImage",
			raw:  `{"type":"localImage","path":"/w/a.png","detail":"auto"}`,
			check: func(t *testing.T, u UserInput) {
				if u.Path != "/w/a.png" || u.Detail != "auto" {
					t.Fatalf("localImage = %+v", u)
				}
			},
		},
		{
			name: "image_ref",
			raw:  `{"type":"image","imageRef":{"index":0,"itemId":"u1","turnId":"turn1"}}`,
			check: func(t *testing.T, u UserInput) {
				if len(u.ImageRef) == 0 {
					t.Fatalf("imageRef = %s", u.ImageRef)
				}
			},
		},
		{
			name: "audio",
			raw:  `{"type":"audio","url":"https://example.com/a.ogg"}`,
			check: func(t *testing.T, u UserInput) {
				if u.URL != "https://example.com/a.ogg" {
					t.Fatalf("audio = %+v", u)
				}
			},
		},
		{
			name: "localAudio",
			raw:  `{"type":"localAudio","path":"/w/a.ogg"}`,
			check: func(t *testing.T, u UserInput) {
				if u.Path != "/w/a.ogg" {
					t.Fatalf("localAudio = %+v", u)
				}
			},
		},
		{
			name: "skill",
			raw:  `{"type":"skill","name":"review","path":"/skills/review/SKILL.md"}`,
			check: func(t *testing.T, u UserInput) {
				if u.Name != "review" || u.Path != "/skills/review/SKILL.md" {
					t.Fatalf("skill = %+v", u)
				}
			},
		},
		{
			name: "mention",
			raw:  `{"type":"mention","name":"a.go","path":"/w/a.go"}`,
			check: func(t *testing.T, u UserInput) {
				if u.Name != "a.go" || u.Path != "/w/a.go" {
					t.Fatalf("mention = %+v", u)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var u UserInput
			if err := json.Unmarshal([]byte(tt.raw), &u); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if len(u.Raw) != 0 {
				t.Fatalf("已知类型不应写 Raw: %s", u.Raw)
			}
			tt.check(t, u)
			got, err := json.Marshal(u)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			assertJSONEqual(t, got, tt.raw)
		})
	}

	var unknown UserInput
	raw := `{"type":"futureInput","foo":1}`
	if err := json.Unmarshal([]byte(raw), &unknown); err != nil {
		t.Fatalf("未知 UserInput Unmarshal: %v", err)
	}
	if len(unknown.Raw) == 0 || unknown.Type != "futureInput" {
		t.Fatalf("未知 UserInput = %+v", unknown)
	}
	got, err := json.Marshal(unknown)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(got) != raw {
		t.Fatalf("未知 UserInput 未原样输出: %s", got)
	}
}

func TestThreadDecode(t *testing.T) {
	raw := `{
		"id":"t1","sessionId":"s1","cliVersion":"0.180.0","cwd":"/w","name":"标题","preview":"你好",
		"createdAt":1700000000,"updatedAt":1700000100,"recencyAt":1700000100,
		"source":{"subAgent":{"parentThreadId":"p1"}},
		"modelProvider":"openai","model":"gpt-5","reasoningEffort":"high",
		"parentThreadId":"p1","ephemeral":false,"forkedFromId":null,"path":null,
		"originator":"codex-ui","projectId":null,
		"status":{"type":"active","activeFlags":["waitingOnApproval"]},
		"turns":[{"id":"turn1","status":"inProgress","itemsView":"full","startedAt":1700000001,
			"items":[{"type":"agentMessage","id":"a1","text":"hi","phase":"final_answer"}]}]
	}`
	var th Thread
	if err := json.Unmarshal([]byte(raw), &th); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if th.ID != "t1" || th.SessionID != "s1" || th.Cwd != "/w" || th.Name != "标题" {
		t.Fatalf("Thread = %+v", th)
	}
	if th.SourceKind() != "subAgent" {
		t.Fatalf("SourceKind = %q", th.SourceKind())
	}
	if th.Status.Type != ThreadStatusActive || len(th.Status.ActiveFlags) != 1 || th.Status.ActiveFlags[0] != ThreadActiveFlagWaitingOnApproval {
		t.Fatalf("Status = %+v", th.Status)
	}
	if len(th.Turns) != 1 || th.Turns[0].Status != TurnStatusInProgress || len(th.Turns[0].Items) != 1 {
		t.Fatalf("Turns = %+v", th.Turns)
	}
	if th.Turns[0].Items[0].AgentMessage == nil || th.Turns[0].Items[0].AgentMessage.Text != "hi" {
		t.Fatalf("item = %+v", th.Turns[0].Items[0])
	}
}

func TestThreadSourceKind(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{`"cli"`, "cli"},
		{`"appServer"`, "appServer"},
		{`"unknown"`, "unknown"},
		{`{"custom":"x"}`, "custom"},
		{`{"subAgent":{"parentThreadId":"p"}}`, "subAgent"},
		{`null`, ""},
		{`{"other":1}`, ""},
	}
	for _, tt := range tests {
		th := Thread{Source: json.RawMessage(tt.raw)}
		if got := th.SourceKind(); got != tt.want {
			t.Errorf("SourceKind(%s) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}

func TestThreadResponsesAndPagination(t *testing.T) {
	var list ThreadListResponse
	if err := json.Unmarshal([]byte(`{
		"data":[{"id":"t1","source":"cli","status":{"type":"idle"},"turns":[]},{"id":"t2","source":{"custom":"x"},"status":{"type":"notLoaded"},"turns":[]}],
		"nextCursor":"c1","backwardsCursor":"b1","readStates":{"t1":{"hasUnseen":true}}
	}`), &list); err != nil {
		t.Fatalf("ThreadListResponse: %v", err)
	}
	if len(list.Data) != 2 || list.Data[0].ID != "t1" || list.NextCursor == nil || *list.NextCursor != "c1" {
		t.Fatalf("list = %+v", list)
	}

	var read ThreadReadResponse
	if err := json.Unmarshal([]byte(`{"thread":{"id":"t1","status":{"type":"idle"},"turns":[]},"readState":{"hasUnseen":false}}`), &read); err != nil {
		t.Fatalf("ThreadReadResponse: %v", err)
	}
	if read.Thread.ID != "t1" || len(read.ReadState) == 0 {
		t.Fatalf("read = %+v", read)
	}

	var items ThreadItemsListResponse
	if err := json.Unmarshal([]byte(`{"data":[{"turnId":"turn1","startedAtMs":10,"completedAtMs":20,
		"item":{"type":"plan","id":"p1","text":"计划"}}],"nextCursor":"ic1"}`), &items); err != nil {
		t.Fatalf("ThreadItemsListResponse: %v", err)
	}
	if len(items.Data) != 1 || items.Data[0].TurnID != "turn1" || items.Data[0].Item.Plan == nil {
		t.Fatalf("items = %+v", items)
	}

	var deferred ThreadItemsListResponse
	if err := json.Unmarshal([]byte(`{"data":[
		{"turnId":"turn1","item":{"type":"userMessage","id":"u1","content":[{"type":"image","imageRef":{"index":0,"itemId":"u1","turnId":"turn1"}}]}},
		{"turnId":"turn1","item":{"type":"imageGeneration","id":"ig1","imageRef":{"index":0,"itemId":"ig1","turnId":"turn1"},"status":"completed"}}
	]}`), &deferred); err != nil {
		t.Fatalf("延迟图片条目: %v", err)
	}
	if len(deferred.Data) != 2 ||
		deferred.Data[0].Item.UserMessage == nil || len(deferred.Data[0].Item.UserMessage.Content[0].ImageRef) == 0 ||
		deferred.Data[1].Item.ImageGeneration == nil || len(deferred.Data[1].Item.ImageGeneration.ImageRef) == 0 {
		t.Fatalf("deferred = %+v", deferred)
	}

	var turns ThreadTurnsListResponse
	if err := json.Unmarshal([]byte(`{"data":[{"id":"turn1","status":"completed","itemsView":"summary","items":[]}],"nextCursor":"tc1"}`), &turns); err != nil {
		t.Fatalf("ThreadTurnsListResponse: %v", err)
	}
	if len(turns.Data) != 1 || turns.Data[0].Status != TurnStatusCompleted || turns.NextCursor == nil {
		t.Fatalf("turns = %+v", turns)
	}

	var resume ThreadResumeResponse
	if err := json.Unmarshal([]byte(`{
		"thread":{"id":"t1","status":{"type":"idle"},"turns":[]},
		"cwd":"/w","model":"gpt-5","modelProvider":"openai","reasoningEffort":"high",
		"approvalPolicy":"on-request","approvalsReviewer":"user","sandbox":{"type":"workspaceWrite"},
		"initialTurnsPage":null,"itemsBackwardsCursor":"ib","itemsRevision":"rev1","turnsBackwardsCursor":"tb"
	}`), &resume); err != nil {
		t.Fatalf("ThreadResumeResponse: %v", err)
	}
	if resume.Thread.ID != "t1" || resume.Model != "gpt-5" || string(resume.ApprovalPolicy) != `"on-request"` {
		t.Fatalf("resume = %+v", resume)
	}
	if resume.Sandbox == nil || string(resume.Sandbox) != `{"type":"workspaceWrite"}` {
		t.Fatalf("sandbox = %s", resume.Sandbox)
	}
	if resume.ItemsRevision == nil || *resume.ItemsRevision != "rev1" {
		t.Fatalf("itemsRevision = %v", resume.ItemsRevision)
	}
}

func TestLifecycleParamsMarshal(t *testing.T) {
	ephemeral := false
	start := ThreadStartParams{
		Cwd:            "/w",
		Model:          "gpt-5",
		ModelProvider:  "openai",
		ApprovalPolicy: json.RawMessage(`"on-request"`),
		Sandbox:        "workspace-write",
		Ephemeral:      &ephemeral,
		Config:         map[string]any{"model_reasoning_effort": "high"},
	}
	b, err := json.Marshal(start)
	if err != nil {
		t.Fatalf("ThreadStartParams: %v", err)
	}
	assertJSONEqual(t, b, `{"cwd":"/w","model":"gpt-5","modelProvider":"openai","approvalPolicy":"on-request",
		"sandbox":"workspace-write","ephemeral":false,"config":{"model_reasoning_effort":"high"}}`)

	lastTurn := "turn1"
	fork := ThreadForkParams{ThreadID: "t1", LastTurnID: &lastTurn, ExcludeTurns: true}
	b, err = json.Marshal(fork)
	if err != nil {
		t.Fatalf("ThreadForkParams: %v", err)
	}
	assertJSONEqual(t, b, `{"threadId":"t1","lastTurnId":"turn1","excludeTurns":true}`)

	turn := TurnStartParams{
		ThreadID: "t1",
		Input: []UserInput{
			{Type: UserInputText, Text: "看图"},
			{Type: UserInputLocalImage, Path: "/w/a.png"},
		},
		Model:  "gpt-5",
		Effort: "high",
	}
	b, err = json.Marshal(turn)
	if err != nil {
		t.Fatalf("TurnStartParams: %v", err)
	}
	assertJSONEqual(t, b, `{"threadId":"t1","input":[{"type":"text","text":"看图"},{"type":"localImage","path":"/w/a.png"}],
		"model":"gpt-5","effort":"high"}`)

	steer := TurnSteerParams{ThreadID: "t1", ExpectedTurnID: "turn1", Input: []UserInput{{Type: UserInputText, Text: "补充"}}}
	b, err = json.Marshal(steer)
	if err != nil {
		t.Fatalf("TurnSteerParams: %v", err)
	}
	assertJSONEqual(t, b, `{"threadId":"t1","expectedTurnId":"turn1","input":[{"type":"text","text":"补充"}]}`)

	b, err = json.Marshal(ThreadItemsListParams{ThreadID: "t1", TurnID: &lastTurn, Limit: uint32Ptr(50)})
	if err != nil {
		t.Fatalf("ThreadItemsListParams: %v", err)
	}
	assertJSONEqual(t, b, `{"threadId":"t1","turnId":"turn1","limit":50}`)
}

func TestNotificationsDecode(t *testing.T) {
	var completed TurnCompletedNotification
	if err := json.Unmarshal([]byte(`{"threadId":"t1","turn":{"id":"turn1","status":"completed","itemsView":"full","error":{"message":"失败"},"items":[]}}`), &completed); err != nil {
		t.Fatalf("turn/completed: %v", err)
	}
	if completed.ThreadID != "t1" || completed.Turn.Status != TurnStatusCompleted || completed.Turn.Error == nil || completed.Turn.Error.Message != "失败" {
		t.Fatalf("completed = %+v", completed)
	}

	var started ItemStartedNotification
	if err := json.Unmarshal([]byte(`{"threadId":"t1","turnId":"turn1","startedAtMs":100,"item":{"type":"commandExecution","id":"cmd1","command":"ls","cwd":"/w","status":"inProgress","commandActions":[]}}`), &started); err != nil {
		t.Fatalf("item/started: %v", err)
	}
	if started.Item.CommandExecution == nil || started.Item.ID != "cmd1" || started.StartedAtMs != 100 {
		t.Fatalf("started = %+v", started)
	}

	var delta AgentMessageDeltaNotification
	if err := json.Unmarshal([]byte(`{"threadId":"t1","turnId":"turn1","itemId":"a1","delta":"你好"}`), &delta); err != nil {
		t.Fatalf("agent delta: %v", err)
	}
	if delta.Delta != "你好" || delta.ItemID != "a1" {
		t.Fatalf("delta = %+v", delta)
	}

	var summary ReasoningSummaryTextDeltaNotification
	if err := json.Unmarshal([]byte(`{"threadId":"t1","turnId":"turn1","itemId":"r1","summaryIndex":1,"delta":"摘要"}`), &summary); err != nil {
		t.Fatalf("reasoning delta: %v", err)
	}
	if summary.SummaryIndex != 1 || summary.Delta != "摘要" {
		t.Fatalf("summary = %+v", summary)
	}

	var patch FileChangePatchUpdatedNotification
	if err := json.Unmarshal([]byte(`{"threadId":"t1","turnId":"turn1","itemId":"fc1","changes":[{"path":"a.go","kind":{"type":"add"},"diff":"+x"}]}`), &patch); err != nil {
		t.Fatalf("patch updated: %v", err)
	}
	if len(patch.Changes) != 1 || patch.Changes[0].Path != "a.go" {
		t.Fatalf("patch = %+v", patch)
	}

	var usage ThreadTokenUsageUpdatedNotification
	if err := json.Unmarshal([]byte(`{"threadId":"t1","turnId":"turn1","tokenUsage":{"last":{"inputTokens":10,"cachedInputTokens":2,"outputTokens":3,"reasoningOutputTokens":1,"totalTokens":13},"total":{"inputTokens":100,"cachedInputTokens":20,"cacheWriteInputTokens":5,"outputTokens":30,"reasoningOutputTokens":4,"totalTokens":130},"modelContextWindow":258400}}`), &usage); err != nil {
		t.Fatalf("token usage: %v", err)
	}
	if usage.TokenUsage.Last.TotalTokens != 13 || usage.TokenUsage.Total.CacheWriteInputTokens != 5 || usage.TokenUsage.ModelContextWindow == nil || *usage.TokenUsage.ModelContextWindow != 258400 {
		t.Fatalf("usage = %+v", usage)
	}

	var goal ThreadGoalUpdatedNotification
	if err := json.Unmarshal([]byte(`{"threadId":"t1","turnId":null,"goal":{"threadId":"t1","objective":"完成测试","status":"active","tokensUsed":12,"timeUsedSeconds":3,"tokenBudget":null,"createdAt":1,"updatedAt":2}}`), &goal); err != nil {
		t.Fatalf("goal updated: %v", err)
	}
	if goal.Goal.Status != ThreadGoalActive || goal.Goal.Objective != "完成测试" || goal.TurnID != nil {
		t.Fatalf("goal = %+v", goal)
	}

	var name ThreadNameUpdatedNotification
	if err := json.Unmarshal([]byte(`{"threadId":"t1","threadName":"新标题"}`), &name); err != nil {
		t.Fatalf("name updated: %v", err)
	}
	if name.ThreadName == nil || *name.ThreadName != "新标题" {
		t.Fatalf("name = %+v", name)
	}

	var status ThreadStatusChangedNotification
	if err := json.Unmarshal([]byte(`{"threadId":"t1","status":{"type":"active","activeFlags":["waitingOnUserInput"]}}`), &status); err != nil {
		t.Fatalf("status changed: %v", err)
	}
	if status.Status.Type != ThreadStatusActive || len(status.Status.ActiveFlags) != 1 {
		t.Fatalf("status = %+v", status)
	}

	var errNote ErrorNotification
	if err := json.Unmarshal([]byte(`{"threadId":"t1","turnId":"turn1","willRetry":true,"error":{"message":"网络抖动","additionalDetails":"稍后重试"}}`), &errNote); err != nil {
		t.Fatalf("error note: %v", err)
	}
	if !errNote.WillRetry || errNote.Error.Message != "网络抖动" || errNote.Error.AdditionalDetails == nil {
		t.Fatalf("errNote = %+v", errNote)
	}

	var resolved ServerRequestResolvedNotification
	if err := json.Unmarshal([]byte(`{"threadId":"t1","requestId":"req-1"}`), &resolved); err != nil {
		t.Fatalf("resolved: %v", err)
	}
	if resolved.ThreadID != "t1" || string(resolved.RequestID) != `"req-1"` {
		t.Fatalf("resolved = %+v", resolved)
	}
}

func uint32Ptr(v uint32) *uint32 { return &v }
