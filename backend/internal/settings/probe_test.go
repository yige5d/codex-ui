package settings

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 验证模型失败时要把**原始响应体**带回去。
//
// `Detail` 里那份被截到 200 字符、且换行压成了空格：JSON 一旦被截断，前端就解析
// 不出来，只能把一坨转义过的原文原样贴在界面上（用户截图报的就是这个）。
// 界面现在按字段渲染（`lib/apiError`），要的是能 `JSON.parse` 的那一份。
func TestVerifyModelReturnsRawBody(t *testing.T) {
	// 比 200 字符长：正是「Detail 装不下、Raw 装得下」的那条分界线。
	body := `{"code":6004,"msg":"usage exceeds frequency limit, please wait until it resets",` +
		`"requestId":"01a2563721d403dc0a4ded43c843baa8","resetAt":1796788840,` +
		`"padding":"` + strings.Repeat("x", 200) + `"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()

	p := Provider{ID: "gw", BaseURL: srv.URL, APIKey: "sk-test", Auth: AuthXAPIKey}
	res := VerifyModel(context.Background(), p, "v-model")
	if res.OK {
		t.Fatalf("429 不该判成可用: %+v", res)
	}
	if res.Status != http.StatusTooManyRequests {
		t.Fatalf("status = %d", res.Status)
	}
	if res.Raw != body {
		t.Fatalf("Raw 应与响应体一致（长度 %d vs %d）", len(res.Raw), len(body))
	}
	// `Detail` 仍是给人一眼扫的那份（带截断），两者职责不同。
	if len(res.Detail) >= len(body) {
		t.Fatalf("Detail 不该比 Raw 还长: %d", len(res.Detail))
	}
}

// 401/403 **不带回原文**：provider 的鉴权错误体常常回显密钥的一部分「帮忙排查」，
// 而 `Raw` 要进浏览器状态（再被截图 / 导出 / 复制）。前端解析层同样会清空认证类的
// `raw`，两道一起挡。
func TestVerifyModelAuthFailureDropsRaw(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"type":"authentication_error","message":"invalid x-api-key sk-ant-SECRET"}}`)
	}))
	defer srv.Close()

	p := Provider{ID: "gw", BaseURL: srv.URL, APIKey: "sk-test", Auth: AuthXAPIKey}
	res := VerifyModel(context.Background(), p, "v-model")
	if res.OK {
		t.Fatalf("401 不该判成可用: %+v", res)
	}
	if res.Status != http.StatusUnauthorized {
		t.Fatalf("status = %d", res.Status)
	}
	if res.Raw != "" {
		t.Fatalf("认证类失败不该带回原文: %q", res.Raw)
	}
}

// 成功时不带原文：没有要看的东西，白白把一次正常响应塞进界面状态。
func TestVerifyModelSuccessOmitsRaw(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_1","content":[{"type":"text","text":"ok"}]}`)
	}))
	defer srv.Close()

	p := Provider{ID: "gw", BaseURL: srv.URL, APIKey: "sk-test", Auth: AuthXAPIKey}
	res := VerifyModel(context.Background(), p, "v-model")
	if !res.OK {
		t.Fatalf("200 应判成可用: %+v", res)
	}
	if res.Raw != "" {
		t.Fatalf("成功不该带原文: %q", res.Raw)
	}
}

// conversationTestPayload 校验最小对话请求体的形状（按 wire_api 二选一）。
func assertConversationPayload(t *testing.T, wire string, body map[string]any, model string) {
	t.Helper()
	if got, _ := body["model"].(string); got != model {
		t.Fatalf("%s: payload.model = %v，期望 %q", wire, body["model"], model)
	}
	if wire == WireAPIChat {
		if got, _ := body["max_tokens"].(float64); got != 1 {
			t.Fatalf("chat: payload.max_tokens = %v，期望 1", body["max_tokens"])
		}
		msgs, ok := body["messages"].([]any)
		if !ok || len(msgs) != 1 {
			t.Fatalf("chat: payload.messages = %v", body["messages"])
		}
		msg, _ := msgs[0].(map[string]any)
		if msg["role"] != "user" || msg["content"] != "ping" {
			t.Fatalf("chat: payload.messages[0] = %v", msgs[0])
		}
		if _, present := body["input"]; present {
			t.Fatalf("chat: 不该带 input: %v", body)
		}
		return
	}
	if got, _ := body["input"].(string); got != "ping" {
		t.Fatalf("responses: payload.input = %v，期望 ping", body["input"])
	}
	if got, _ := body["max_output_tokens"].(float64); got != 16 {
		t.Fatalf("responses: payload.max_output_tokens = %v，期望 16", body["max_output_tokens"])
	}
	if _, present := body["messages"]; present {
		t.Fatalf("responses: 不该带 messages: %v", body)
	}
}

// VerifyModel 按提供商的 wire_api 走对应协议：默认/空/responses → /v1/responses，
// chat → /v1/chat/completions；base 带 /v1 时也不能拼成 /v1/v1/...。
func TestVerifyModelUsesWireAPIProtocol(t *testing.T) {
	cases := []struct {
		name       string
		wireAPI    string
		wantPath   string
		wantMethod string
	}{
		{"空值默认 Responses", "", "/v1/responses", "POST /v1/responses"},
		{"显式 responses", WireAPIResponses, "/v1/responses", "POST /v1/responses"},
		{"chat", WireAPIChat, "/v1/chat/completions", "POST /v1/chat/completions"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			var gotRaw []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotRaw, _ = io.ReadAll(r.Body)
				w.Header().Set("content-type", "application/json")
				_, _ = io.WriteString(w, `{"id":"ok"}`)
			}))
			defer srv.Close()

			p := Provider{ID: "gw", BaseURL: srv.URL + "/v1", APIKey: "sk-test", Auth: AuthXAPIKey, WireAPI: tc.wireAPI}
			res := VerifyModel(context.Background(), p, "v-model")
			if !res.OK {
				t.Fatalf("200 应判成可用: %+v", res)
			}
			if gotPath != tc.wantPath {
				t.Fatalf("请求路径 = %q，期望 %q", gotPath, tc.wantPath)
			}
			if res.Method != tc.wantMethod {
				t.Fatalf("Method = %q，期望 %q", res.Method, tc.wantMethod)
			}
			var gotBody map[string]any
			if err := json.Unmarshal(gotRaw, &gotBody); err != nil {
				t.Fatalf("解析请求体失败: %v", err)
			}
			assertConversationPayload(t, tc.wireAPI, gotBody, "v-model")
		})
	}
}

// Probe 拉不到模型列表时，最后那次最小对话请求同样按 wire_api 走对应协议。
func TestProbeFallbackUsesWireAPIProtocol(t *testing.T) {
	cases := []struct {
		name       string
		wireAPI    string
		wantPath   string
		wantMethod string
	}{
		{"默认 Responses", "", "/v1/responses", "POST /v1/responses"},
		{"chat", WireAPIChat, "/v1/chat/completions", "POST /v1/chat/completions"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			var gotRaw []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					http.NotFound(w, r)
					return
				}
				gotPath = r.URL.Path
				gotRaw, _ = io.ReadAll(r.Body)
				w.Header().Set("content-type", "application/json")
				_, _ = io.WriteString(w, `{"id":"ok"}`)
			}))
			defer srv.Close()

			p := Provider{
				ID: "gw", BaseURL: srv.URL + "/v1", APIKey: "sk-test", Auth: AuthXAPIKey,
				WireAPI: tc.wireAPI, Models: []string{"m1"},
			}
			res := Probe(context.Background(), p)
			if !res.OK {
				t.Fatalf("兜底对话请求成功应判可用: %+v", res)
			}
			if gotPath != tc.wantPath {
				t.Fatalf("请求路径 = %q，期望 %q", gotPath, tc.wantPath)
			}
			if res.Method != tc.wantMethod {
				t.Fatalf("Method = %q，期望 %q", res.Method, tc.wantMethod)
			}
			var gotBody map[string]any
			if err := json.Unmarshal(gotRaw, &gotBody); err != nil {
				t.Fatalf("解析请求体失败: %v", err)
			}
			assertConversationPayload(t, tc.wireAPI, gotBody, "m1")
		})
	}
}

// 认证方式选错时换头重试必须沿用同一条协议路径与 payload（不能退回首条消息协议）。
func TestVerifyModelAuthSwitchRetriesSameProtocol(t *testing.T) {
	cases := []struct {
		name       string
		wireAPI    string
		wantPath   string
		wantMethod string
	}{
		{"默认 Responses", "", "/v1/responses", "POST /v1/responses"},
		{"chat", WireAPIChat, "/v1/chat/completions", "POST /v1/chat/completions"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			var seenPaths, seenAuths, seenKeys []string
			var seenBodies [][]byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				seenPaths = append(seenPaths, r.URL.Path)
				seenAuths = append(seenAuths, r.Header.Get("authorization"))
				seenKeys = append(seenKeys, r.Header.Get("x-api-key"))
				raw, _ := io.ReadAll(r.Body)
				seenBodies = append(seenBodies, raw)
				w.Header().Set("content-type", "application/json")
				if calls == 1 {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = io.WriteString(w, `{"error":{"message":"invalid x-api-key"}}`)
					return
				}
				_, _ = io.WriteString(w, `{"id":"ok"}`)
			}))
			defer srv.Close()

			p := Provider{ID: "gw", BaseURL: srv.URL, APIKey: "sk-test", Auth: AuthXAPIKey, WireAPI: tc.wireAPI}
			res := VerifyModel(context.Background(), p, "v-model")
			if !res.OK || res.AuthSwitchedTo != AuthBearer || res.Status != http.StatusOK {
				t.Fatalf("换头重试后应可用: %+v", res)
			}
			if res.Method != tc.wantMethod {
				t.Fatalf("Method = %q，期望 %q", res.Method, tc.wantMethod)
			}
			if calls != 2 {
				t.Fatalf("应恰好请求两次，实际 %d", calls)
			}
			if seenKeys[0] != "sk-test" || seenAuths[0] != "" {
				t.Fatalf("首次应只发 x-api-key，实际 x-api-key=%q authorization=%q", seenKeys[0], seenAuths[0])
			}
			if seenAuths[1] != "Bearer sk-test" || seenKeys[1] != "" {
				t.Fatalf("重试应只发 Bearer，实际 x-api-key=%q authorization=%q", seenKeys[1], seenAuths[1])
			}
			for i, path := range seenPaths {
				if path != tc.wantPath {
					t.Fatalf("第 %d 次路径 = %q，期望 %q", i+1, path, tc.wantPath)
				}
				var body map[string]any
				if err := json.Unmarshal(seenBodies[i], &body); err != nil {
					t.Fatalf("第 %d 次解析请求体失败: %v", i+1, err)
				}
				assertConversationPayload(t, tc.wireAPI, body, "v-model")
			}
		})
	}
}
