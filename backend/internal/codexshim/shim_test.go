package codexshim

import (
	"encoding/json"
	"reflect"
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
