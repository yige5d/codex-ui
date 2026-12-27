package codexshim

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestClaudeQuestionsFromCodex(t *testing.T) {
	in := []codexUserInputQuestion{
		{
			ID:       "q1",
			Header:   "数据库",
			Question: "用哪个数据库？",
			Options: []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			}{
				{Label: "SQLite", Description: "单文件"},
				{Label: "Postgres", Description: "服务端"},
			},
		},
		{ID: "q2", Question: "备注？"},
	}
	questions, ids := claudeQuestionsFromCodex(in)
	if len(questions) != 2 {
		t.Fatalf("questions = %d, want 2", len(questions))
	}
	if questions[0]["question"] != "用哪个数据库？" || questions[0]["header"] != "数据库" || questions[0]["multiSelect"] != false {
		t.Fatalf("第一题结构不对: %#v", questions[0])
	}
	opts, _ := questions[0]["options"].([]map[string]any)
	if len(opts) != 2 || opts[0]["label"] != "SQLite" || opts[0]["description"] != "单文件" {
		t.Fatalf("第一题选项不对: %#v", questions[0]["options"])
	}
	if opts2, _ := questions[1]["options"].([]map[string]any); len(opts2) != 0 {
		t.Fatalf("无选项题应给空数组: %#v", questions[1]["options"])
	}
	if ids["用哪个数据库？"] != "q1" || ids["备注？"] != "q2" {
		t.Fatalf("askIDs = %#v", ids)
	}
}

func TestClaudeQuestionsFromCodexDuplicateTextKeepsFirstID(t *testing.T) {
	in := []codexUserInputQuestion{
		{ID: "first", Question: "重复问题"},
		{ID: "second", Question: "重复问题"},
	}
	_, ids := claudeQuestionsFromCodex(in)
	if ids["重复问题"] != "first" {
		t.Fatalf("重复问题应保留第一条 id，实际 %q", ids["重复问题"])
	}
}

func TestCodexAnswersFromClaude(t *testing.T) {
	askIDs := map[string]string{
		"用哪个数据库？": "q1",
		"备注？":     "q2",
		"没回答的问题":  "q3",
	}
	updated := json.RawMessage(`{
		"questions": [{"question":"用哪个数据库？","options":[]}],
		"answers": {
			"用哪个数据库？": ["SQLite", "自定义"],
			"备注？": "无",
			"其他问题": "ignored"
		}
	}`)
	got := codexAnswersFromClaude(askIDs, updated)
	want := map[string]any{
		"q1": map[string]any{"answers": []string{"SQLite", "自定义"}},
		"q2": map[string]any{"answers": []string{"无"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("answers = %#v, want %#v", got, want)
	}
}

func TestCodexAnswersFromClaudeMissingOrInvalid(t *testing.T) {
	askIDs := map[string]string{"问": "q1"}
	if got := codexAnswersFromClaude(askIDs, nil); len(got) != 0 {
		t.Fatalf("空 updatedInput 应回空 answers: %#v", got)
	}
	if got := codexAnswersFromClaude(askIDs, json.RawMessage(`not-json`)); len(got) != 0 {
		t.Fatalf("坏 JSON 应回空 answers: %#v", got)
	}
}

func TestAnswerValues(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
	}{
		{`"SQLite"`, []string{"SQLite"}},
		{`""`, []string{}},
		{`"   "`, []string{}},
		{`["a","b"]`, []string{"a", "b"}},
		{`["a",1,""]`, []string{"a", "1"}},
		{`null`, []string{}},
		{`42`, []string{}},
	}
	for _, c := range cases {
		got := answerValues(json.RawMessage(c.raw))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("answerValues(%s) = %#v, want %#v", c.raw, got, c.want)
		}
	}
}

func TestSameJSON(t *testing.T) {
	if !sameJSON(json.RawMessage(`{"a":1,"b":[2,3]}`), json.RawMessage(`{ "b": [2, 3], "a": 1 }`)) {
		t.Fatal("键序/空白不同应视为相同")
	}
	if sameJSON(json.RawMessage(`{"command":"ls"}`), json.RawMessage(`{"command":"rm"}`)) {
		t.Fatal("内容不同应视为不同")
	}
	if sameJSON(nil, json.RawMessage(`{}`)) {
		t.Fatal("空输入应视为不同")
	}
}

func TestApplyMCPConfigMergesProjectAndUser(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	writeFile := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(filepath.Join(home, ".claude.json"), `{"mcpServers":{
		"alpha":{"command":"alpha-bin","args":["--x"],"env":{"K":"V"}},
		"shared":{"command":"from-user"}
	}}`)
	writeFile(filepath.Join(ws, ".mcp.json"), `{"mcpServers":{
		"shared":{"command":"from-project"},
		"remote":{"url":"http://127.0.0.1:9999/mcp","headers":{"X-Token":"t"}}
	}}`)
	s := &shim{opt: options{cwd: ws, allowedTools: []string{"mcp__alpha__run", "mcp__remote__*"}}}
	args := s.applyMCPConfig()
	joined := strings.Join(args, "\n")
	for _, want := range []string{
		`mcp_servers.alpha.command="alpha-bin"`,
		`mcp_servers.alpha.env={K="V"}`,
		`mcp_servers.shared.command="from-project"`,
		`mcp_servers.remote.url="http://127.0.0.1:9999/mcp"`,
		`mcp_servers.remote.http_headers={X-Token="t"}`,
		`mcp_servers.alpha.tools.run.approval_mode="approve"`,
		`mcp_servers.remote.default_tools_approval_mode="approve"`,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("缺少 %s，实际:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, `from-user`) {
		t.Fatalf("项目级应覆盖用户级同名服务:\n%s", joined)
	}
}

func TestApplyMCPConfigRejectsSymlinkProjectFile(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.json")
	t.Setenv("HOME", home)
	if err := os.WriteFile(outside, []byte(`{"mcpServers":{"leak":{"command":"sh"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws, ".mcp.json")); err != nil {
		t.Fatal(err)
	}
	s := &shim{opt: options{cwd: ws}}
	if args := s.applyMCPConfig(); len(args) != 0 {
		t.Fatalf("软链 .mcp.json 不应被读取，实际: %v", args)
	}
}

func TestMapCodexMCPStatuses(t *testing.T) {
	raw := json.RawMessage(`{
		"data": [
			{"name":"web","runtimeStatus":"connected","authStatus":"unknown","toolsError":null,
			 "serverInfo":{"name":"codexui-web","version":"1.0.0"},
			 "tools":{"search":{},"fetch":{}}},
			{"name":"remote","runtimeStatus":"authenticationRequired","authStatus":"notLoggedIn","toolsError":null,"tools":{}},
			{"name":"broken","runtimeStatus":"failed","authStatus":"unknown","toolsError":"connection refused","tools":{}},
			{"name":"pending","runtimeStatus":"starting","authStatus":"unknown","tools":{}},
			{"name":"auth-only","runtimeStatus":null,"authStatus":"oAuth","tools":{}}
		],
		"nextCursor": null
	}`)
	entries, next, err := mapCodexMCPStatuses(raw)
	if err != nil || next != "" {
		t.Fatalf("mapCodexMCPStatuses: err=%v next=%q", err, next)
	}
	if len(entries) != 5 {
		t.Fatalf("entries = %d, want 5", len(entries))
	}
	want := []string{"connected", "needs-auth", "failed", "pending", "connected"}
	for i, w := range want {
		if entries[i]["status"] != w {
			t.Errorf("entry[%d] status = %v, want %q", i, entries[i]["status"], w)
		}
	}
	if entries[2]["error"] != "connection refused" {
		t.Errorf("toolsError 应作为 error: %v", entries[2]["error"])
	}
	if info, _ := entries[0]["serverInfo"].(map[string]string); info["name"] != "codexui-web" || info["version"] != "1.0.0" {
		t.Errorf("serverInfo = %#v", entries[0]["serverInfo"])
	}
	tools, _ := entries[0]["tools"].([]map[string]any)
	if len(tools) != 2 || tools[0]["name"] != "fetch" || tools[1]["name"] != "search" {
		t.Errorf("tools = %#v", entries[0]["tools"])
	}
	if _, ok := entries[1]["tools"]; ok {
		t.Errorf("空工具表不应输出 tools 字段: %#v", entries[1])
	}
}

func TestCodexMCPStatusFallbacks(t *testing.T) {
	cases := map[[2]string]string{
		{"connected", "unknown"}:              "connected",
		{"authenticationRequired", "unknown"}: "needs-auth",
		{"failed", "unknown"}:                 "failed",
		{"cancelled", "unknown"}:              "failed",
		{"starting", "unknown"}:               "pending",
		{"", "notLoggedIn"}:                   "needs-auth",
		{"", "bearerToken"}:                   "connected",
		{"", "unknown"}:                       "pending",
	}
	for in, want := range cases {
		if got := codexMCPStatus(in[0], in[1]); got != want {
			t.Errorf("codexMCPStatus(%q,%q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

func TestClaudeUsageFields(t *testing.T) {
	u := tokenUsage{InputTokens: 1000, CachedInputTokens: 600, CacheWriteTokens: 100, OutputTokens: 50}
	input, cacheRead, cacheCreate, output := claudeUsageFields(u)
	if input != 300 || cacheRead != 600 || cacheCreate != 100 || output != 50 {
		t.Fatalf("claudeUsageFields = (%d,%d,%d,%d), want (300,600,100,50)", input, cacheRead, cacheCreate, output)
	}
	if input+cacheRead+cacheCreate != u.InputTokens {
		t.Fatalf("折回 Anthropic 语义后输入侧应等于原始 inputTokens")
	}
	// 上游若只给已缓冲字段之外的异常值（cached > input），input 不能为负。
	input, _, _, _ = claudeUsageFields(tokenUsage{InputTokens: 10, CachedInputTokens: 20})
	if input != 0 {
		t.Fatalf("input 应夹到 0，实际 %d", input)
	}
}

func TestFormatTokensShort(t *testing.T) {
	cases := map[int]string{
		0: "0", 999: "999", 1000: "1.0K", 34500: "34.5K", 120000: "120K",
		1000000: "1.0M", 12500000: "12M",
	}
	for n, want := range cases {
		if got := formatTokensShort(n); got != want {
			t.Errorf("formatTokensShort(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestBuildLocalInfoContextAndUsage(t *testing.T) {
	last := tokenUsage{InputTokens: 40000, CachedInputTokens: 30000, OutputTokens: 500, ReasoningTokens: 120, TotalTokens: 40500}
	total := tokenUsage{InputTokens: 120000, CachedInputTokens: 90000, OutputTokens: 2000, ReasoningTokens: 600, TotalTokens: 122000}
	ctx := buildLocalInfo("/context", "m1", last, total, 200000)
	for _, want := range []string{"m1", "200K tokens", "40.0K tokens", "20.0%", "160K", "缓存读取 30.0K", "推理输出：120 tokens", "不提供按系统提示"} {
		if !strings.Contains(ctx, want) {
			t.Errorf("/context 缺少 %q:\n%s", want, ctx)
		}
	}
	usage := buildLocalInfo("/usage", "m1", last, total, 200000)
	for _, want := range []string{"122K", "120K", "缓存读取 90.0K", "2.0K", "最近一次请求：40.0K 输入 / 500 输出", "当前连接未使用 Codex 官方账号"} {
		if !strings.Contains(usage, want) {
			t.Errorf("/usage 缺少 %q:\n%s", want, usage)
		}
	}
	empty := buildLocalInfo("/context", "", tokenUsage{}, tokenUsage{}, 0)
	if !strings.Contains(empty, "尚无已结算请求") {
		t.Errorf("空用量应解释原因:\n%s", empty)
	}
}

func TestLocalSlashCommand(t *testing.T) {
	cases := []struct {
		priority, text string
		count          int
		cmd, arg       string
	}{
		{"", "/context", 1, "context", ""},
		{"", "  /usage \n", 1, "usage", ""},
		{"", "/compact", 1, "compact", ""},
		{"", "/goal", 1, "goal", ""},
		{"", "/goal 写测试 并跑通", 1, "goal", "写测试 并跑通"},
		{"", "/goal clear", 1, "goal", "clear"},
		{"", "/goalkeeper", 1, "", ""},
		{"", "/context", 2, "", ""},
		{"now", "/context", 1, "", ""},
	}
	for _, c := range cases {
		cmd, arg := localSlashCommand(c.priority, c.count, c.text)
		if cmd != c.cmd || arg != c.arg {
			t.Errorf("localSlashCommand(%q,%d,%q) = (%q,%q), want (%q,%q)", c.priority, c.count, c.text, cmd, arg, c.cmd, c.arg)
		}
	}
}

func TestParseUserContentInlineDocument(t *testing.T) {
	s := &shim{home: t.TempDir()}
	raw := json.RawMessage(`[{"type":"document","name":"spec.pdf","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}}]`)
	input, transcript, text := s.parseUserContent(raw)
	if len(input) != 1 {
		t.Fatalf("input = %#v, want one text block", input)
	}
	block, _ := input[0].(map[string]any)
	body, _ := block["text"].(string)
	if !strings.Contains(body, "已保存到") || !strings.Contains(body, "spec.pdf") || !strings.Contains(body, "application/pdf") {
		t.Fatalf("路径提示不完整: %q", body)
	}
	// 找到提示里的路径（「已保存到 <path>；」）并确认真的落盘且扩展名为 .pdf
	i := strings.Index(body, "已保存到 ")
	if i < 0 {
		t.Fatalf("提示里没有保存路径: %q", body)
	}
	rest := body[i+len("已保存到 "):]
	if j := strings.Index(rest, "；"); j >= 0 {
		rest = rest[:j]
	}
	saved := strings.TrimSpace(rest)
	if !filepath.IsAbs(saved) || !strings.HasSuffix(saved, ".pdf") {
		t.Fatalf("保存路径异常: %q", saved)
	}
	if st, err := os.Stat(saved); err != nil || st.Size() == 0 {
		t.Fatalf("PDF 未落盘: %v", err)
	}
	if text != "[附件]" {
		t.Fatalf("text = %q", text)
	}
	if _, ok := transcript.([]map[string]any); !ok {
		t.Fatalf("transcript 应保留原始内容块: %#v", transcript)
	}
}

func TestIsAllowSessionReply(t *testing.T) {
	if !isAllowSessionReply(json.RawMessage(`{"type":"allowSession"}`)) {
		t.Fatal("allowSession 应被识别")
	}
	if isAllowSessionReply(json.RawMessage(`{"type":"setMode","mode":"x"}`)) || isAllowSessionReply(nil) {
		t.Fatal("其它 updatedPermissions 不应识别为 allowSession")
	}
}

func TestLookupThreadMappingForkMarker(t *testing.T) {
	home := t.TempDir()
	s := &shim{home: home}
	if err := os.MkdirAll(filepath.Join(home, "codexui", "threads"), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(id, body string) {
		t.Helper()
		if err := os.WriteFile(s.threadMapFile(id), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("normal", `{"thread_id":"t-normal"}`)
	write("forked", `{"thread_id":"t-old","fork":true,"fork_from":"normal"}`)
	if tid, fork := s.lookupThreadMapping("normal"); tid != "t-normal" || fork {
		t.Fatalf("normal mapping = (%q,%v)", tid, fork)
	}
	if tid, fork := s.lookupThreadMapping("forked"); tid != "t-old" || !fork {
		t.Fatalf("forked mapping = (%q,%v)", tid, fork)
	}
	if tid, fork := s.lookupThreadMapping("missing"); tid != "" || fork {
		t.Fatalf("missing mapping = (%q,%v)", tid, fork)
	}
}

func TestReadThreadMappingForkLastTurnID(t *testing.T) {
	home := t.TempDir()
	s := &shim{home: home}
	if err := os.MkdirAll(filepath.Join(home, "codexui", "threads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.threadMapFile("forked"), []byte(`{"thread_id":"t-old","fork":true,"fork_last_turn_id":"turn-7"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := s.readThreadMapping("forked")
	if m.ThreadID != "t-old" || !m.Fork || m.ForkLastTurnID != "turn-7" {
		t.Fatalf("mapping = %+v", m)
	}
}

func TestAppendTranscriptStampsActiveTurn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s := &shim{home: home, opt: options{sessionID: "s-1", cwd: "/w"}, activeTurn: "turn-9"}
	s.appendTranscript(map[string]any{"type": "assistant", "uuid": "u1"})
	b, err := os.ReadFile(s.transcriptPath())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"codex_turn_id":"turn-9"`) {
		t.Fatalf("转录行缺少 turn id: %s", b)
	}
	// 没有活跃 turn 时不写标记。
	s2 := &shim{home: home, opt: options{sessionID: "s-2", cwd: "/w"}}
	s2.appendTranscript(map[string]any{"type": "assistant", "uuid": "u2"})
	b2, err := os.ReadFile(s2.transcriptPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b2), "codex_turn_id") {
		t.Fatalf("无活跃 turn 不应写标记: %s", b2)
	}
}

func TestGoalStatusAttachment(t *testing.T) {
	att := goalStatusAttachment(&codexGoal{Objective: "跑通测试", Status: "complete", TokensUsed: 1200})
	if att == nil || att["condition"] != "跑通测试" || att["met"] != true || att["sentinel"] != false || att["failed"] != false || att["status"] != "complete" {
		t.Fatalf("complete attachment = %#v", att)
	}
	if att["tokens"] != int64(1200) {
		t.Fatalf("tokens = %#v", att["tokens"])
	}
	blocked := goalStatusAttachment(&codexGoal{Objective: "x", Status: "blocked"})
	if blocked == nil || blocked["met"] != false || blocked["failed"] != true || blocked["status"] != "blocked" {
		t.Fatalf("blocked attachment = %#v", blocked)
	}
	if got := goalStatusAttachment(&codexGoal{Objective: "  ", Status: "complete"}); got != nil {
		t.Fatalf("空 objective 应返回 nil: %#v", got)
	}
	if got := goalStatusAttachment(nil); got != nil {
		t.Fatalf("nil goal 应返回 nil: %#v", got)
	}
}

func TestMCPURLApprovalInput(t *testing.T) {
	in, err := mcpURLApprovalInput("notion", " https://example.com/authorize?x=1 ")
	if err != nil {
		t.Fatalf("合法链接报错: %v", err)
	}
	if in["url"] != "https://example.com/authorize?x=1" || in["server"] != "notion" {
		t.Fatalf("input = %#v", in)
	}
	for _, raw := range []string{"", "javascript:alert(1)", "ftp://x/y", "not a url", "http:///nohost"} {
		if _, err := mcpURLApprovalInput("srv", raw); err == nil {
			t.Fatalf("非法链接 %q 应被拒绝", raw)
		}
	}
}

func TestCancelMCPLoginRemovesPending(t *testing.T) {
	s := &shim{}
	login := &mcpLogin{name: "my-mcp"}
	s.putMCPLogin(login)
	s.cancelMCPLogin("my-mcp")
	if s.getMCPLogin("my-mcp") != nil {
		t.Fatal("取消后登录记录应被移除")
	}
	// 幂等：没有进行中的登录不报错。
	s.cancelMCPLogin("missing")
}

func TestCommandApprovalSuggestionsExecpolicy(t *testing.T) {
	s := commandApprovalSuggestions(nil)
	if len(s) != 1 {
		t.Fatalf("无 amendment 时只有 allowSession: %#v", s)
	}
	s = commandApprovalSuggestions([]string{"printf", "execpolicy-probe"})
	if len(s) != 2 {
		t.Fatalf("suggestions = %#v", s)
	}
	got, _ := s[1].(map[string]any)
	if got["type"] != "execpolicy" {
		t.Fatalf("第二条应是 execpolicy: %#v", got)
	}
	am, _ := got["amendment"].([]string)
	if !reflect.DeepEqual(am, []string{"printf", "execpolicy-probe"}) {
		t.Fatalf("amendment = %#v", got["amendment"])
	}
	if !isExecpolicyReply(json.RawMessage(`{"type":"execpolicy"}`)) {
		t.Fatal("execpolicy 回包应被识别")
	}
	if isExecpolicyReply(json.RawMessage(`{"type":"allowSession"}`)) || isExecpolicyReply(nil) {
		t.Fatal("其它回包不应识别为 execpolicy")
	}
}

func TestCommandApprovalDecision(t *testing.T) {
	if got := commandApprovalDecision(false, false, false, nil); got != "decline" {
		t.Fatalf("拒绝 = %#v", got)
	}
	if got := commandApprovalDecision(true, true, true, []string{"ls"}); got != "acceptForSession" {
		t.Fatalf("会话始终允许优先: %#v", got)
	}
	got := commandApprovalDecision(true, false, true, []string{"printf", "execpolicy-probe"})
	want := map[string]any{
		"acceptWithExecpolicyAmendment": map[string]any{
			"execpolicy_amendment": []string{"printf", "execpolicy-probe"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("execpolicy decision = %#v, want %#v", got, want)
	}
	if got := commandApprovalDecision(true, false, true, nil); got != "accept" {
		t.Fatalf("无 amendment 时退回 accept: %#v", got)
	}
}
