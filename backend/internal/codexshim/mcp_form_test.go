package codexshim

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func formFieldForProp(t *testing.T, questions []map[string]any, meta map[string]formFieldMeta, prop string) (string, formFieldMeta) {
	t.Helper()
	for q, f := range meta {
		if f.Name != prop {
			continue
		}
		found := false
		for _, item := range questions {
			if item["question"] == q {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("meta 里有问题 %q，但 questions 里没有", q)
		}
		return q, f
	}
	t.Fatalf("meta 里找不到属性 %q", prop)
	return "", formFieldMeta{}
}

func questionByHeader(t *testing.T, questions []map[string]any, header string) map[string]any {
	t.Helper()
	for _, q := range questions {
		if q["header"] == header {
			return q
		}
	}
	t.Fatalf("找不到 header=%q 的题目: %#v", header, questions)
	return nil
}

func TestMCPFormToQuestionsBasic(t *testing.T) {
	schema := json.RawMessage(`{
		"type": "object",
		"properties": {
			"name": {"type": "string", "title": "名称", "description": "你的名字是什么？", "default": "Alice", "minLength": 1},
			"age": {"type": "integer", "title": "年龄", "minimum": 0, "maximum": 120},
			"agree": {"type": "boolean", "title": "同意条款", "default": true},
			"color": {"type": "string", "title": "颜色", "description": "选一个颜色", "enum": ["red", "blue"]},
			"size": {"type": "string", "title": "尺寸", "oneOf": [{"const": "s", "title": "小号"}, {"const": "l", "title": "大号"}]},
			"tags": {"type": "array", "title": "标签", "items": {"anyOf": [{"const": "a", "title": "Alpha"}, {"const": "b", "title": "Beta"}]}},
			"count": {"type": "number", "minimum": 0, "maximum": 10}
		},
		"required": ["name", "agree"]
	}`)
	questions, meta, err := mcpFormToQuestions(schema)
	if err != nil {
		t.Fatalf("mcpFormToQuestions error: %v", err)
	}
	if len(questions) != 7 {
		t.Fatalf("questions = %d, want 7", len(questions))
	}
	if len(meta) != 7 {
		t.Fatalf("meta = %d, want 7", len(meta))
	}

	// 属性名排序后问题顺序稳定：age, agree, color, count, name, size, tags
	wantOrder := []string{"年龄", "同意条款（默认：true）", "选一个颜色", "count", "你的名字是什么？（默认：Alice）", "尺寸", "标签"}
	for i, want := range wantOrder {
		if got, _ := questions[i]["question"].(string); got != want {
			t.Fatalf("questions[%d].question = %q, want %q", i, got, want)
		}
	}

	nameQ, nameF := formFieldForProp(t, questions, meta, "name")
	if nameQ != "你的名字是什么？（默认：Alice）" || !nameF.Required || nameF.Kind != "string" {
		t.Fatalf("name meta = %#v (question %q)", nameF, nameQ)
	}
	if nameF.MinLen == nil || *nameF.MinLen != 1 {
		t.Fatalf("name minLength = %v, want 1", nameF.MinLen)
	}
	nameCard := questionByHeader(t, questions, "名称")
	if opts, _ := nameCard["options"].([]map[string]any); len(opts) != 0 {
		t.Fatalf("string 字段不应有选项: %#v", nameCard["options"])
	}
	if nameCard["multiSelect"] != false {
		t.Fatalf("name multiSelect = %v", nameCard["multiSelect"])
	}

	_, ageF := formFieldForProp(t, questions, meta, "age")
	if ageF.Kind != "integer" || ageF.Required || ageF.Min == nil || *ageF.Min != 0 || ageF.Max == nil || *ageF.Max != 120 {
		t.Fatalf("age meta = %#v", ageF)
	}

	_, agreeF := formFieldForProp(t, questions, meta, "agree")
	if agreeF.Kind != "boolean" || !agreeF.Required {
		t.Fatalf("agree meta = %#v", agreeF)
	}
	agreeCard := questionByHeader(t, questions, "同意条款")
	agreeOpts, _ := agreeCard["options"].([]map[string]any)
	if len(agreeOpts) != 2 || agreeOpts[0]["label"] != "是" || agreeOpts[0]["description"] != "true" ||
		agreeOpts[1]["label"] != "否" || agreeOpts[1]["description"] != "false" {
		t.Fatalf("boolean 选项不对: %#v", agreeCard["options"])
	}

	_, colorF := formFieldForProp(t, questions, meta, "color")
	if colorF.Kind != "enum" || len(colorF.Options) != 2 || colorF.Options[0].Value != "red" || colorF.Options[1].Value != "blue" {
		t.Fatalf("color meta = %#v", colorF)
	}

	_, sizeF := formFieldForProp(t, questions, meta, "size")
	if sizeF.Kind != "enum" || len(sizeF.Options) != 2 || sizeF.Options[0].Label != "s" || sizeF.Options[0].Description != "小号" ||
		sizeF.Options[0].Value != "s" || sizeF.Options[1].Label != "l" {
		t.Fatalf("size meta = %#v", sizeF)
	}

	_, tagsF := formFieldForProp(t, questions, meta, "tags")
	if !tagsF.Multi || tagsF.Kind != "array" || tagsF.ItemKind != "enum" || len(tagsF.Options) != 2 ||
		tagsF.Options[0].Label != "a" || tagsF.Options[0].Description != "Alpha" {
		t.Fatalf("tags meta = %#v", tagsF)
	}
	tagsCard := questionByHeader(t, questions, "标签")
	if tagsCard["multiSelect"] != true {
		t.Fatalf("tags 应 multiSelect: %#v", tagsCard)
	}

	_, countF := formFieldForProp(t, questions, meta, "count")
	if countF.Kind != "number" || countF.Required {
		t.Fatalf("count meta = %#v", countF)
	}
}

func TestMCPFormToQuestionsDuplicateQuestionText(t *testing.T) {
	schema := json.RawMessage(`{
		"type": "object",
		"properties": {
			"p1": {"type": "string", "description": "说明"},
			"p2": {"type": "string", "description": "说明"},
			"p3": {"type": "boolean", "description": "说明"}
		}
	}`)
	questions, meta, err := mcpFormToQuestions(schema)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	want := []string{"说明", "说明（p2）", "说明（p3）"}
	seen := map[string]bool{}
	for i, item := range questions {
		q := item["question"].(string)
		if q != want[i] {
			t.Fatalf("questions[%d].question = %q, want %q", i, q, want[i])
		}
		if seen[q] {
			t.Fatalf("问题文本重复: %q", q)
		}
		seen[q] = true
	}
	// header 缺 title 时用属性名
	if questions[0]["header"] != "p1" || questions[1]["header"] != "p2" {
		t.Fatalf("header 回退属性名失败: %#v", questions)
	}
	q2, f2 := formFieldForProp(t, questions, meta, "p2")
	if q2 != "说明（p2）" || f2.Name != "p2" || f2.Kind != "string" {
		t.Fatalf("p2 meta = %#v (q=%q)", f2, q2)
	}
}

func TestMCPFormToQuestionsNumericAndLegacyEnum(t *testing.T) {
	schema := json.RawMessage(`{
		"properties": {
			"level": {"type": "string", "enum": ["1", "2"], "enumNames": ["低", "高"]},
			"num": {"type": "number", "enum": [1, 2.5]},
			"fixed": {"type": "string", "const": "only"},
			"arr": {"type": "array", "items": {"type": "integer"}},
			"raw": {"type": "array"}
		}
	}`)
	questions, meta, err := mcpFormToQuestions(schema)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	_, levelF := formFieldForProp(t, questions, meta, "level")
	if len(levelF.Options) != 2 || levelF.Options[0].Description != "低" || levelF.Options[1].Value != "2" {
		t.Fatalf("legacy enum meta = %#v", levelF)
	}
	_, numF := formFieldForProp(t, questions, meta, "num")
	if len(numF.Options) != 2 || numF.Options[1].Value != 2.5 || numF.Options[1].Label != "2.5" {
		t.Fatalf("numeric enum meta = %#v", numF)
	}
	_, fixedF := formFieldForProp(t, questions, meta, "fixed")
	if fixedF.Kind != "enum" || len(fixedF.Options) != 1 || fixedF.Options[0].Value != "only" {
		t.Fatalf("const meta = %#v", fixedF)
	}
	_, arrF := formFieldForProp(t, questions, meta, "arr")
	if !arrF.Multi || arrF.ItemKind != "integer" || len(arrF.Options) != 0 {
		t.Fatalf("array integer meta = %#v", arrF)
	}
	_, rawF := formFieldForProp(t, questions, meta, "raw")
	if !rawF.Multi || rawF.ItemKind != "string" {
		t.Fatalf("array 无 items meta = %#v", rawF)
	}
}

func TestMCPFormToQuestionsTruncatesLongText(t *testing.T) {
	longDesc := strings.Repeat("长", maxFormTextLen+100)
	longTitle := strings.Repeat("题", maxFormHeaderLen+100)
	schema := json.RawMessage(fmt.Sprintf(`{
		"type": "object",
		"properties": {
			"p": {"type": "string", "title": %q, "description": %q}
		}
	}`, longTitle, longDesc))
	questions, meta, err := mcpFormToQuestions(schema)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	q := questions[0]["question"].(string)
	if n := len([]rune(q)); n > maxFormTextLen {
		t.Fatalf("问题文本长度 %d 超过上限 %d", n, maxFormTextLen)
	}
	h := questions[0]["header"].(string)
	if n := len([]rune(h)); n > maxFormHeaderLen {
		t.Fatalf("header 长度 %d 超过上限 %d", n, maxFormHeaderLen)
	}
	if _, ok := meta[q]; !ok {
		t.Fatal("截断后的问题文本应仍能映射回 meta")
	}
}

func TestMCPFormToQuestionsInvalidSchemas(t *testing.T) {
	// 构造 51 个字段与 101 个选项，验证上限。
	props := make([]string, 0, maxFormFields+1)
	for i := 0; i <= maxFormFields; i++ {
		props = append(props, fmt.Sprintf(`"f%d":{"type":"string"}`, i))
	}
	tooManyProps := `{"type":"object","properties":{` + strings.Join(props, ",") + `}}`

	enumVals := make([]string, 0, maxFormOptions+1)
	for i := 0; i <= maxFormOptions; i++ {
		enumVals = append(enumVals, fmt.Sprintf(`"v%d"`, i))
	}
	tooManyOptions := `{"type":"object","properties":{"e":{"type":"string","enum":[` + strings.Join(enumVals, ",") + `]}}}`

	cases := map[string]string{
		"empty":              ``,
		"null":               `null`,
		"not json":           `{bad`,
		"array":              `[]`,
		"missing properties": `{"type":"object"}`,
		"empty properties":   `{"type":"object","properties":{}}`,
		"wrong type":         `{"type":"array","properties":{"a":{"type":"string"}}}`,
		"property not obj":   `{"type":"object","properties":{"a":"string"}}`,
		"nested object":      `{"type":"object","properties":{"a":{"type":"object"}}}`,
		"empty enum":         `{"type":"object","properties":{"a":{"type":"string","enum":[]}}}`,
		"bad oneOf":          `{"type":"object","properties":{"a":{"oneOf":[{"title":"no const"}]}}}`,
		"too many props":     tooManyProps,
		"too many options":   tooManyOptions,
	}
	for name, raw := range cases {
		if _, _, err := mcpFormToQuestions(json.RawMessage(raw)); err == nil {
			t.Errorf("%s: 应返回错误，实际成功", name)
		}
	}
}

func TestMCPFormContentFromAnswersConversions(t *testing.T) {
	schema := json.RawMessage(`{
		"type": "object",
		"properties": {
			"name": {"type": "string", "minLength": 1, "maxLength": 10},
			"bio": {"type": "string"},
			"count": {"type": "integer", "minimum": 1, "maximum": 10},
			"ratio": {"type": "number"},
			"agree": {"type": "boolean"},
			"color": {"type": "string", "enum": ["red", "blue"]},
			"level": {"type": "number", "enum": [1, 2]},
			"tags": {"type": "array", "items": {"enum": ["a", "b"]}},
			"words": {"type": "array", "items": {"type": "string"}},
			"extra": {"type": "string"}
		},
		"required": ["name", "count", "agree", "color"]
	}`)
	questions, meta, err := mcpFormToQuestions(schema)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	q := func(prop string) string {
		key, _ := formFieldForProp(t, questions, meta, prop)
		return key
	}
	answers := map[string]any{
		q("name"):  "Alice",
		q("count"): "3",
		q("ratio"): "2.5",
		q("agree"): "是",
		q("color"): "blue",
		q("level"): "2",
		q("tags"):  []string{"a", "b"},
		q("words"): []string{"x", "y"},
		q("bio"):   askSkipZHText,
	}
	updated, _ := json.Marshal(map[string]any{"answers": answers})
	content, err := mcpFormContentFromAnswers(meta, updated)
	if err != nil {
		t.Fatalf("content error: %v", err)
	}
	want := map[string]any{
		"name":  "Alice",
		"count": int64(3),
		"ratio": 2.5,
		"agree": true,
		"color": "blue",
		"level": float64(2),
		"tags":  []any{"a", "b"},
		"words": []any{"x", "y"},
	}
	if !reflect.DeepEqual(content, want) {
		t.Fatalf("content = %#v, want %#v", content, want)
	}
	if _, ok := content["bio"]; ok {
		t.Fatal("可选字段跳过时不应出现在 content 里")
	}
	if _, ok := content["extra"]; ok {
		t.Fatal("缺失的可选字段不应出现在 content 里")
	}
}

func TestMCPFormContentBooleanAliases(t *testing.T) {
	cases := map[string]bool{
		"是": true, "true": true, "TRUE": true, "yes": true, "Yes": true, "y": true, "1": true,
		"否": false, "false": false, "no": false, "n": false, "0": false,
	}
	for raw, want := range cases {
		got, err := convertFormScalar("boolean", raw, formFieldMeta{Kind: "boolean"})
		if err != nil {
			t.Errorf("convertFormScalar(boolean, %q): %v", raw, err)
			continue
		}
		if got != want {
			t.Errorf("convertFormScalar(boolean, %q) = %v, want %v", raw, got, want)
		}
	}
	for _, bad := range []string{"maybe", "2", ""} {
		if _, err := convertFormScalar("boolean", bad, formFieldMeta{Kind: "boolean"}); err == nil {
			t.Errorf("convertFormScalar(boolean, %q) 应报错", bad)
		}
	}
}

func TestMCPFormContentOptionalSkipAndRequiredStringSkip(t *testing.T) {
	schema := json.RawMessage(`{
		"type": "object",
		"properties": {
			"req": {"type": "string"},
			"opt_zh": {"type": "string"},
			"opt_en": {"type": "string"},
			"opt_no": {"type": "string"},
			"opt_empty": {"type": "string"}
		},
		"required": ["req"]
	}`)
	questions, meta, err := mcpFormToQuestions(schema)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	q := func(prop string) string {
		key, _ := formFieldForProp(t, questions, meta, prop)
		return key
	}
	updated, _ := json.Marshal(map[string]any{"answers": map[string]any{
		q("req"):       askSkipENText,
		q("opt_zh"):    askSkipZHText,
		q("opt_en"):    askSkipENText,
		q("opt_no"):    askNoSelectionText,
		q("opt_empty"): "   ",
	}})
	content, err := mcpFormContentFromAnswers(meta, updated)
	if err != nil {
		t.Fatalf("content error: %v", err)
	}
	want := map[string]any{"req": askSkipENText}
	if !reflect.DeepEqual(content, want) {
		t.Fatalf("content = %#v, want %#v", content, want)
	}
}

func TestMCPFormContentErrors(t *testing.T) {
	schema := json.RawMessage(`{
		"type": "object",
		"properties": {
			"name": {"type": "string", "minLength": 2, "maxLength": 4},
			"count": {"type": "integer", "minimum": 1},
			"ratio": {"type": "number", "maximum": 5},
			"agree": {"type": "boolean"},
			"color": {"type": "string", "enum": ["red", "blue"]},
			"tags": {"type": "array", "items": {"enum": ["a", "b"]}},
			"rtags": {"type": "array", "items": {"enum": ["a", "b"]}},
			"req": {"type": "string"}
		},
		"required": ["name", "count", "agree", "color", "rtags", "req"]
	}`)
	questions, meta, err := mcpFormToQuestions(schema)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	q := func(prop string) string {
		key, _ := formFieldForProp(t, questions, meta, prop)
		return key
	}
	base := func(over map[string]any) map[string]any {
		m := map[string]any{
			q("name"):  "Abc",
			q("count"): "2",
			q("agree"): "是",
			q("color"): "red",
			q("rtags"): []string{"a"},
			q("req"):   "ok",
		}
		for k, v := range over {
			if v == nil {
				delete(m, k)
				continue
			}
			m[k] = v
		}
		return m
	}
	cases := []struct {
		name    string
		answers map[string]any
		wantSub string
	}{
		{"missing required", base(map[string]any{q("req"): nil}), "缺少必填字段"},
		{"required bool skipped", base(map[string]any{q("agree"): askSkipZHText}), "必填字段被跳过"},
		{"bad integer", base(map[string]any{q("count"): "3.5"}), "不是有效整数"},
		{"bad integer text", base(map[string]any{q("count"): "abc"}), "不是有效数字"},
		{"min violated", base(map[string]any{q("count"): "0"}), "小于最小值"},
		{"bad number", base(map[string]any{q("ratio"): "x"}), "不是有效数字"},
		{"max violated", base(map[string]any{q("ratio"): "6"}), "大于最大值"},
		{"bad enum", base(map[string]any{q("color"): "green"}), "不是有效选项"},
		{"enum skipped required", base(map[string]any{q("color"): askSkipZHText}), "必填字段被跳过"},
		{"string too short", base(map[string]any{q("name"): "A"}), "小于最小长度"},
		{"string too long", base(map[string]any{q("name"): "Abcde"}), "大于最大长度"},
		{"multi enum invalid", base(map[string]any{q("tags"): []string{"a", "c"}}), "不是有效选项"},
		{"empty required multi", base(map[string]any{q("rtags"): []string{}}), "必填的多选字段为空"},
		{"bad answer type", base(map[string]any{q("name"): 123}), "既不是字符串也不是数组"},
	}
	for _, c := range cases {
		updated, _ := json.Marshal(map[string]any{"answers": c.answers})
		_, err := mcpFormContentFromAnswers(meta, updated)
		if err == nil {
			t.Errorf("%s: 应返回错误", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.wantSub) {
			t.Errorf("%s: error = %v, 应包含 %q", c.name, err, c.wantSub)
		}
	}
	// updatedInput 本身非法
	if _, err := mcpFormContentFromAnswers(meta, json.RawMessage(`not-json`)); err == nil {
		t.Error("非法 updatedInput 应报错")
	}
	if _, err := mcpFormContentFromAnswers(meta, nil); err == nil {
		t.Error("空 updatedInput 应报错")
	}
	// 空 meta 返回空 content
	if content, err := mcpFormContentFromAnswers(nil, nil); err != nil || len(content) != 0 {
		t.Fatalf("空 meta 应返回空 content: %#v, %v", content, err)
	}
}

func TestMCPFormContentMultiFreeAndMultiInteger(t *testing.T) {
	schema := json.RawMessage(`{
		"type": "object",
		"properties": {
			"words": {"type": "array"},
			"nums": {"type": "array", "items": {"type": "integer"}}
		}
	}`)
	questions, meta, err := mcpFormToQuestions(schema)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	q := func(prop string) string {
		key, _ := formFieldForProp(t, questions, meta, prop)
		return key
	}
	updated, _ := json.Marshal(map[string]any{"answers": map[string]any{
		q("words"): []string{"你好", "世界"},
		q("nums"):  []string{"1", "2"},
	}})
	content, err := mcpFormContentFromAnswers(meta, updated)
	if err != nil {
		t.Fatalf("content error: %v", err)
	}
	want := map[string]any{
		"words": []any{"你好", "世界"},
		"nums":  []any{int64(1), int64(2)},
	}
	if !reflect.DeepEqual(content, want) {
		t.Fatalf("content = %#v, want %#v", content, want)
	}
}
