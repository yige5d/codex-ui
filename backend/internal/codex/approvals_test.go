package codex

import (
	"encoding/json"
	"testing"
)

func TestCommandExecutionApprovalDecisionRoundTrip(t *testing.T) {
	acceptExecpolicy := []string{"rm", "-rf"}
	network := &NetworkPolicyAmendment{Action: "allow", Host: "example.com"}
	tests := []struct {
		name     string
		raw      string
		wantKind string
		wantExec []string
		wantNet  *NetworkPolicyAmendment
	}{
		{name: "accept", raw: `"accept"`, wantKind: CommandApprovalAccept},
		{name: "acceptForSession", raw: `"acceptForSession"`, wantKind: CommandApprovalAcceptForSession},
		{name: "decline", raw: `"decline"`, wantKind: CommandApprovalDecline},
		{name: "cancel", raw: `"cancel"`, wantKind: CommandApprovalCancel},
		{
			name:     "acceptWithExecpolicyAmendment",
			raw:      `{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["rm","-rf"]}}`,
			wantKind: CommandApprovalAcceptWithExecpolicyAmendment,
			wantExec: acceptExecpolicy,
		},
		{
			name:     "applyNetworkPolicyAmendment",
			raw:      `{"applyNetworkPolicyAmendment":{"network_policy_amendment":{"action":"allow","host":"example.com"}}}`,
			wantKind: CommandApprovalApplyNetworkPolicyAmendment,
			wantNet:  network,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var d CommandExecutionApprovalDecision
			if err := json.Unmarshal([]byte(tt.raw), &d); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if d.Kind != tt.wantKind {
				t.Fatalf("Kind = %q, want %q", d.Kind, tt.wantKind)
			}
			if len(d.Raw) != 0 {
				t.Fatalf("已知决策不应写 Raw: %s", d.Raw)
			}
			if tt.wantExec != nil {
				if len(d.ExecpolicyAmendment) != len(tt.wantExec) || d.ExecpolicyAmendment[0] != tt.wantExec[0] || d.ExecpolicyAmendment[1] != tt.wantExec[1] {
					t.Fatalf("ExecpolicyAmendment = %v", d.ExecpolicyAmendment)
				}
			}
			if tt.wantNet != nil {
				if d.NetworkPolicyAmendment == nil || *d.NetworkPolicyAmendment != *tt.wantNet {
					t.Fatalf("NetworkPolicyAmendment = %+v", d.NetworkPolicyAmendment)
				}
			}
			got, err := json.Marshal(d)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			assertJSONEqual(t, got, tt.raw)
		})
	}

	var unknown CommandExecutionApprovalDecision
	raw := `{"futureDecision":{"x":1}}`
	if err := json.Unmarshal([]byte(raw), &unknown); err != nil {
		t.Fatalf("未知决策 Unmarshal: %v", err)
	}
	if string(unknown.Raw) != raw {
		t.Fatalf("未知决策 Raw = %s", unknown.Raw)
	}
	got, err := json.Marshal(unknown)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(got) != raw {
		t.Fatalf("未知决策未原样输出: %s", got)
	}

	if _, err := json.Marshal(CommandExecutionApprovalDecision{Kind: "future"}); err == nil {
		t.Fatal("未知决策类型 Marshal 应报错")
	}
	var bad CommandExecutionApprovalDecision
	if err := json.Unmarshal([]byte(`{`), &bad); err == nil {
		t.Fatal("非法 JSON 应报错")
	}
}

func TestFileChangeApprovalResponse(t *testing.T) {
	for _, decision := range []FileChangeApprovalDecision{
		FileChangeApprovalAccept,
		FileChangeApprovalAcceptForSession,
		FileChangeApprovalDecline,
		FileChangeApprovalCancel,
	} {
		resp := FileChangeRequestApprovalResponse{Decision: decision}
		got, err := json.Marshal(resp)
		if err != nil {
			t.Fatalf("Marshal(%s): %v", decision, err)
		}
		assertJSONEqual(t, got, `{"decision":"`+string(decision)+`"}`)

		var decoded FileChangeRequestApprovalResponse
		if err := json.Unmarshal(got, &decoded); err != nil {
			t.Fatalf("Unmarshal(%s): %v", decision, err)
		}
		if decoded.Decision != decision {
			t.Fatalf("Decision = %q, want %q", decoded.Decision, decision)
		}
	}
}

func TestCommandExecutionApprovalParamsDecode(t *testing.T) {
	raw := `{
		"itemId":"cmd1","startedAtMs":1700000000123,"threadId":"t1","turnId":"turn1",
		"approvalId":"approval-1","command":"rm -rf build","cwd":"/w","reason":"需要清理",
		"kind":"command",
		"availableDecisions":["accept","acceptForSession",{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["rm"]}},"decline","cancel"],
		"commandActions":[{"type":"unknown","command":"rm -rf build"}],
		"proposedExecpolicyAmendment":["rm"],
		"proposedNetworkPolicyAmendments":[{"action":"allow","host":"example.com"}],
		"networkApprovalContext":{"host":"example.com","protocol":"https"},
		"additionalPermissions":{"fileSystem":{"entries":[{"path":"/x"}],"read":["/tmp"],"write":["/w/out"],"globScanMaxDepth":2},"network":{"enabled":true}},
		"environmentId":"env1",
		"futureField":123
	}`
	req, err := ParseApprovalRequest(MethodCommandExecutionRequestApproval, json.RawMessage(raw))
	if err != nil {
		t.Fatalf("ParseApprovalRequest: %v", err)
	}
	if req.CommandExecution == nil {
		t.Fatal("CommandExecution = nil")
	}
	p := req.CommandExecution
	if p.ItemID != "cmd1" || p.ThreadID != "t1" || p.TurnID != "turn1" || p.StartedAtMs != 1700000000123 {
		t.Fatalf("params = %+v", p)
	}
	if p.Command == nil || *p.Command != "rm -rf build" || p.Cwd == nil || *p.Cwd != "/w" {
		t.Fatalf("command/cwd = %v/%v", p.Command, p.Cwd)
	}
	if p.ApprovalID == nil || *p.ApprovalID != "approval-1" || p.Kind != "command" {
		t.Fatalf("approvalId/kind = %v/%q", p.ApprovalID, p.Kind)
	}
	if len(p.AvailableDecisions) != 5 {
		t.Fatalf("availableDecisions len = %d", len(p.AvailableDecisions))
	}
	if p.AvailableDecisions[2].Kind != CommandApprovalAcceptWithExecpolicyAmendment || len(p.AvailableDecisions[2].ExecpolicyAmendment) != 1 {
		t.Fatalf("structured decision = %+v", p.AvailableDecisions[2])
	}
	if p.NetworkApprovalContext == nil || p.NetworkApprovalContext.Protocol != "https" {
		t.Fatalf("network context = %+v", p.NetworkApprovalContext)
	}
	if len(p.ProposedNetworkPolicyAmendments) != 1 || p.ProposedNetworkPolicyAmendments[0].Action != "allow" {
		t.Fatalf("proposed network amendments = %+v", p.ProposedNetworkPolicyAmendments)
	}
	if p.AdditionalPermissions == nil || p.AdditionalPermissions.FileSystem == nil || p.AdditionalPermissions.Network == nil {
		t.Fatalf("additionalPermissions = %+v", p.AdditionalPermissions)
	}
	if p.AdditionalPermissions.FileSystem.GlobScanMaxDepth == nil || *p.AdditionalPermissions.FileSystem.GlobScanMaxDepth != 2 {
		t.Fatalf("globScanMaxDepth = %v", p.AdditionalPermissions.FileSystem.GlobScanMaxDepth)
	}
	if len(p.AdditionalPermissions.FileSystem.Entries) == 0 || p.AdditionalPermissions.Network.Enabled == nil || !*p.AdditionalPermissions.Network.Enabled {
		t.Fatalf("additionalPermissions 字段丢失: %+v", p.AdditionalPermissions)
	}
	if p.EnvironmentID == nil || *p.EnvironmentID != "env1" {
		t.Fatalf("environmentId = %v", p.EnvironmentID)
	}

	resp := CommandExecutionRequestApprovalResponse{
		Decision: CommandExecutionApprovalDecision{
			Kind:                CommandApprovalAcceptWithExecpolicyAmendment,
			ExecpolicyAmendment: []string{"rm"},
		},
	}
	got, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal response: %v", err)
	}
	assertJSONEqual(t, got, `{"decision":{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["rm"]}}}`)
}

func TestFileChangeApprovalParamsDecode(t *testing.T) {
	req, err := ParseApprovalRequest(MethodFileChangeRequestApproval, json.RawMessage(`{
		"itemId":"fc1","startedAtMs":10,"threadId":"t1","turnId":"turn1","grantRoot":"/w","reason":"写文件"
	}`))
	if err != nil {
		t.Fatalf("ParseApprovalRequest: %v", err)
	}
	p := req.FileChange
	if p == nil || p.ItemID != "fc1" || p.GrantRoot == nil || *p.GrantRoot != "/w" || p.Reason == nil || *p.Reason != "写文件" {
		t.Fatalf("params = %+v", p)
	}
}

func TestToolRequestUserInputDecodeAndResponse(t *testing.T) {
	raw := `{
		"isBlocking":true,"itemId":"q1","threadId":"t1","turnId":"turn1","autoResolutionMs":5000,
		"questions":[{"header":"语言","id":"lang","question":"选哪个？","isOther":true,"isSecret":false,
			"options":[{"label":"Go","description":"后端"},{"label":"TS","description":"前端"}]}]
	}`
	req, err := ParseApprovalRequest(MethodToolRequestUserInput, json.RawMessage(raw))
	if err != nil {
		t.Fatalf("ParseApprovalRequest: %v", err)
	}
	p := req.UserInput
	if p == nil || !p.IsBlocking || p.ItemID != "q1" || p.AutoResolutionMs == nil || *p.AutoResolutionMs != 5000 {
		t.Fatalf("params = %+v", p)
	}
	if len(p.Questions) != 1 {
		t.Fatalf("questions = %+v", p.Questions)
	}
	q := p.Questions[0]
	if q.ID != "lang" || q.Header != "语言" || q.Question != "选哪个？" || !q.IsOther || q.IsSecret {
		t.Fatalf("question = %+v", q)
	}
	if len(q.Options) != 2 || q.Options[0].Label != "Go" || q.Options[0].Description != "后端" {
		t.Fatalf("options = %+v", q.Options)
	}

	resp := ToolRequestUserInputResponse{Answers: map[string]ToolRequestUserInputAnswer{
		"lang": {Answers: []string{"Go", "TS"}},
	}}
	got, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	assertJSONEqual(t, got, `{"answers":{"lang":{"answers":["Go","TS"]}}}`)

	var decoded ToolRequestUserInputResponse
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(decoded.Answers["lang"].Answers) != 2 {
		t.Fatalf("decoded = %+v", decoded)
	}
}

func TestPermissionsApprovalDecodeAndResponse(t *testing.T) {
	raw := `{
		"cwd":"/w","itemId":"p1","startedAtMs":1,"threadId":"t1","turnId":"turn1","environmentId":"env1","reason":"需要网络",
		"permissions":{"fileSystem":{"read":["/data"],"write":["/w"]},"network":{"enabled":true}}
	}`
	req, err := ParseApprovalRequest(MethodPermissionsRequestApproval, json.RawMessage(raw))
	if err != nil {
		t.Fatalf("ParseApprovalRequest: %v", err)
	}
	p := req.Permissions
	if p == nil || p.Cwd != "/w" || p.ItemID != "p1" || p.Reason == nil || *p.Reason != "需要网络" {
		t.Fatalf("params = %+v", p)
	}
	if p.Permissions.Network == nil || p.Permissions.Network.Enabled == nil || !*p.Permissions.Network.Enabled {
		t.Fatalf("permissions = %+v", p.Permissions)
	}
	if p.Permissions.FileSystem == nil || len(p.Permissions.FileSystem.Read) != 1 || p.Permissions.FileSystem.Read[0] != "/data" {
		t.Fatalf("fileSystem = %+v", p.Permissions.FileSystem)
	}

	strict := true
	resp := PermissionsRequestApprovalResponse{
		Permissions: PermissionProfile{
			FileSystem: &FileSystemPermissionProfile{Read: []string{"/data"}},
			Network:    &NetworkPermissionProfile{Enabled: boolPtr(true)},
		},
		Scope:            PermissionGrantSession,
		StrictAutoReview: &strict,
	}
	got, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	assertJSONEqual(t, got, `{"permissions":{"fileSystem":{"read":["/data"]},"network":{"enabled":true}},
		"scope":"session","strictAutoReview":true}`)
}

func TestMCPElicitationModes(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantMode string
		check    func(t *testing.T, p *MCPServerElicitationRequestParams)
	}{
		{
			name:     "form",
			raw:      `{"serverName":"srv","threadId":"t1","turnId":"turn1","mode":"form","message":"填表","requestedSchema":{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}}`,
			wantMode: "form",
			check: func(t *testing.T, p *MCPServerElicitationRequestParams) {
				if len(p.RequestedSchema) == 0 || p.Message != "填表" {
					t.Fatalf("form = %+v", p)
				}
				if p.ParseMeta().CodexApprovalKind != "" || p.IsToolApproval() {
					t.Fatalf("不应识别为工具审批: %+v", p.ParseMeta())
				}
			},
		},
		{
			name:     "openai/form",
			raw:      `{"serverName":"srv","threadId":"t1","mode":"openai/form","message":"填表","requestedSchema":{"type":"object","properties":{"age":{"type":"integer"}}}}`,
			wantMode: "openai/form",
			check: func(t *testing.T, p *MCPServerElicitationRequestParams) {
				if len(p.RequestedSchema) == 0 || p.TurnID != nil {
					t.Fatalf("openai/form = %+v", p)
				}
			},
		},
		{
			name:     "openaiForm",
			raw:      `{"serverName":"srv","threadId":"t1","mode":"openaiForm","message":"填表","requestedSchema":{"type":"object","properties":{}}}`,
			wantMode: "openaiForm",
			check: func(t *testing.T, p *MCPServerElicitationRequestParams) {
				if len(p.RequestedSchema) == 0 {
					t.Fatalf("openaiForm = %+v", p)
				}
			},
		},
		{
			name:     "url",
			raw:      `{"serverName":"srv","threadId":"t1","mode":"url","message":"去授权","url":"https://example.com/auth","elicitationId":"elic-1"}`,
			wantMode: "url",
			check: func(t *testing.T, p *MCPServerElicitationRequestParams) {
				if p.URL != "https://example.com/auth" || p.ElicitationID != "elic-1" {
					t.Fatalf("url = %+v", p)
				}
			},
		},
		{
			name:     "userVerification",
			raw:      `{"serverName":"srv","threadId":"t1","mode":"openai/userVerification","challenge":"ch-1","title":"验证","description":"请在设备上确认"}`,
			wantMode: "openai/userVerification",
			check: func(t *testing.T, p *MCPServerElicitationRequestParams) {
				if p.Challenge != "ch-1" || p.Title != "验证" || p.Description != "请在设备上确认" {
					t.Fatalf("userVerification = %+v", p)
				}
			},
		},
		{
			name: "toolApproval",
			raw: `{"serverName":"github","threadId":"t1","turnId":"turn1","mode":"form","message":"允许调用？","requestedSchema":{"type":"object","properties":{}},
				"_meta":{"codex_approval_kind":"mcp_tool_call","tool_name":"create_issue","tool_description":"建 issue","tool_params":{"title":"x"}}}`,
			wantMode: "form",
			check: func(t *testing.T, p *MCPServerElicitationRequestParams) {
				if !p.IsToolApproval() {
					t.Fatalf("IsToolApproval = false, meta=%s", p.Meta)
				}
				meta := p.ParseMeta()
				if meta.ToolName != "create_issue" || meta.ToolDescription != "建 issue" || string(meta.ToolParams) != `{"title":"x"}` {
					t.Fatalf("meta = %+v", meta)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := ParseApprovalRequest(MethodMCPServerElicitationRequest, json.RawMessage(tt.raw))
			if err != nil {
				t.Fatalf("ParseApprovalRequest: %v", err)
			}
			p := req.MCPElicitation
			if p == nil || p.Mode != tt.wantMode || p.ServerName == "" || p.ThreadID != "t1" {
				t.Fatalf("params = %+v", p)
			}
			tt.check(t, p)
		})
	}
}

func TestMCPElicitationResponse(t *testing.T) {
	declined := MCPServerElicitationRequestResponse{Action: MCPElicitationDecline}
	got, err := json.Marshal(declined)
	if err != nil {
		t.Fatalf("Marshal decline: %v", err)
	}
	assertJSONEqual(t, got, `{"action":"decline","content":null}`)
	if string(got) != `{"action":"decline","content":null}` {
		t.Fatalf("拒绝响应必须显式带 content:null: %s", got)
	}

	accepted := MCPServerElicitationRequestResponse{
		Action:  MCPElicitationAccept,
		Content: json.RawMessage(`{"name":"Codex","count":2}`),
		Meta:    json.RawMessage(`{"source":"ui"}`),
	}
	got, err = json.Marshal(accepted)
	if err != nil {
		t.Fatalf("Marshal accept: %v", err)
	}
	assertJSONEqual(t, got, `{"action":"accept","content":{"name":"Codex","count":2},"_meta":{"source":"ui"}}`)
}

func TestReviewDecisionRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "approved", raw: `"approved"`},
		{name: "approved_for_session", raw: `"approved_for_session"`},
		{name: "approved_mcp_policy_amendment", raw: `"approved_mcp_policy_amendment"`},
		{name: "timed_out", raw: `"timed_out"`},
		{name: "abort", raw: `"abort"`},
		{name: "approved_execpolicy_amendment", raw: `{"approved_execpolicy_amendment":{"proposed_execpolicy_amendment":["git","status"]}}`},
		{name: "network_policy_amendment", raw: `{"network_policy_amendment":{"network_policy_amendment":{"action":"deny","host":"bad.example"}}}`},
		{name: "denied", raw: `{"denied":{"rejection":"用户拒绝"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var d ReviewDecision
			if err := json.Unmarshal([]byte(tt.raw), &d); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if d.Kind != tt.name {
				t.Fatalf("Kind = %q, want %q", d.Kind, tt.name)
			}
			if len(d.Raw) != 0 {
				t.Fatalf("已知决策不应写 Raw: %s", d.Raw)
			}
			got, err := json.Marshal(d)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			assertJSONEqual(t, got, tt.raw)
		})
	}

	var unknown ReviewDecision
	raw := `{"futureReview":true}`
	if err := json.Unmarshal([]byte(raw), &unknown); err != nil {
		t.Fatalf("未知 ReviewDecision Unmarshal: %v", err)
	}
	if string(unknown.Raw) != raw {
		t.Fatalf("Raw = %s", unknown.Raw)
	}
	got, err := json.Marshal(unknown)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(got) != raw {
		t.Fatalf("未知 ReviewDecision 未原样输出: %s", got)
	}
	if _, err := json.Marshal(ReviewDecision{Kind: "future"}); err == nil {
		t.Fatal("未知 ReviewDecision Marshal 应报错")
	}
}

func TestParseApprovalRequestAllMethods(t *testing.T) {
	tests := []struct {
		method string
		params string
		check  func(t *testing.T, req ApprovalRequest)
	}{
		{
			method: MethodCommandExecutionRequestApproval,
			params: `{"itemId":"cmd1","startedAtMs":1,"threadId":"t1","turnId":"turn1"}`,
			check: func(t *testing.T, req ApprovalRequest) {
				if req.CommandExecution == nil || req.CommandExecution.ItemID != "cmd1" {
					t.Fatalf("CommandExecution = %+v", req.CommandExecution)
				}
			},
		},
		{
			method: MethodFileChangeRequestApproval,
			params: `{"itemId":"fc1","startedAtMs":1,"threadId":"t1","turnId":"turn1"}`,
			check: func(t *testing.T, req ApprovalRequest) {
				if req.FileChange == nil || req.FileChange.ItemID != "fc1" {
					t.Fatalf("FileChange = %+v", req.FileChange)
				}
			},
		},
		{
			method: MethodToolRequestUserInput,
			params: `{"isBlocking":true,"itemId":"q1","threadId":"t1","turnId":"turn1","questions":[]}`,
			check: func(t *testing.T, req ApprovalRequest) {
				if req.UserInput == nil || req.UserInput.ItemID != "q1" {
					t.Fatalf("UserInput = %+v", req.UserInput)
				}
			},
		},
		{
			method: MethodPermissionsRequestApproval,
			params: `{"cwd":"/w","itemId":"p1","startedAtMs":1,"threadId":"t1","turnId":"turn1","permissions":{}}`,
			check: func(t *testing.T, req ApprovalRequest) {
				if req.Permissions == nil || req.Permissions.ItemID != "p1" {
					t.Fatalf("Permissions = %+v", req.Permissions)
				}
			},
		},
		{
			method: MethodMCPServerElicitationRequest,
			params: `{"serverName":"srv","threadId":"t1","mode":"form","message":"填表","requestedSchema":{"type":"object","properties":{}}}`,
			check: func(t *testing.T, req ApprovalRequest) {
				if req.MCPElicitation == nil || req.MCPElicitation.ServerName != "srv" {
					t.Fatalf("MCPElicitation = %+v", req.MCPElicitation)
				}
			},
		},
		{
			method: MethodExecCommandApproval,
			params: `{"callId":"c1","conversationId":"t1","command":["ls","-la"],"cwd":"/w","parsedCmd":[{"type":"unknown"}],"reason":"看看"}`,
			check: func(t *testing.T, req ApprovalRequest) {
				p := req.LegacyExec
				if p == nil || p.CallID != "c1" || p.ConversationID != "t1" || len(p.Command) != 2 || p.Reason == nil || *p.Reason != "看看" {
					t.Fatalf("LegacyExec = %+v", p)
				}
				if len(p.ParsedCmd) == 0 {
					t.Fatalf("parsedCmd 丢失: %+v", p)
				}
			},
		},
		{
			method: MethodApplyPatchApproval,
			params: `{"callId":"c2","conversationId":"t1","fileChanges":{"a.go":{"add":{"content":"x"}}},"grantRoot":"/w","reason":"写文件"}`,
			check: func(t *testing.T, req ApprovalRequest) {
				p := req.LegacyPatch
				if p == nil || p.CallID != "c2" || len(p.FileChanges) != 1 || p.GrantRoot == nil {
					t.Fatalf("LegacyPatch = %+v", p)
				}
				if string(p.FileChanges["a.go"]) != `{"add":{"content":"x"}}` {
					t.Fatalf("fileChanges 未保真: %s", p.FileChanges["a.go"])
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			if !IsApprovalMethod(tt.method) {
				t.Fatalf("IsApprovalMethod(%q) = false", tt.method)
			}
			req, err := ParseApprovalRequest(tt.method, json.RawMessage(tt.params))
			if err != nil {
				t.Fatalf("ParseApprovalRequest: %v", err)
			}
			if req.Method != tt.method {
				t.Fatalf("Method = %q", req.Method)
			}
			tt.check(t, req)
		})
	}

	for _, method := range []string{"item/tool/call", "account/chatgptAuthTokens/refresh", "attestation/generate", ""} {
		if IsApprovalMethod(method) {
			t.Errorf("IsApprovalMethod(%q) = true", method)
		}
		if _, err := ParseApprovalRequest(method, json.RawMessage(`{}`)); err == nil {
			t.Errorf("ParseApprovalRequest(%q) 应报错", method)
		}
	}
	if _, err := ParseApprovalRequest(MethodCommandExecutionRequestApproval, json.RawMessage(`{`)); err == nil {
		t.Fatal("非法 params 应报错")
	}
}

func TestLegacyApprovalResponses(t *testing.T) {
	execResp := ExecCommandApprovalResponse{Decision: ReviewDecision{
		Kind:                ReviewDecisionApprovedExecpolicy,
		ExecpolicyAmendment: []string{"git", "status"},
	}}
	got, err := json.Marshal(execResp)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	assertJSONEqual(t, got, `{"decision":{"approved_execpolicy_amendment":{"proposed_execpolicy_amendment":["git","status"]}}}`)

	patchResp := ApplyPatchApprovalResponse{Decision: ReviewDecision{
		Kind:      ReviewDecisionDenied,
		Rejection: "不允许写入",
	}}
	got, err = json.Marshal(patchResp)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	assertJSONEqual(t, got, `{"decision":{"denied":{"rejection":"不允许写入"}}}`)
}

func boolPtr(v bool) *bool { return &v }
