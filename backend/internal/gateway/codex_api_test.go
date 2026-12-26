package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseCodexAccountPayload(t *testing.T) {
	raw := json.RawMessage(`{"account":{"type":"chatgpt","email":"a@example.com","planType":"plus"},"userId":"user-1","requiresOpenaiAuth":true}`)
	got, err := parseCodexAccountPayload(raw)
	if err != nil {
		t.Fatalf("parseCodexAccountPayload: %v", err)
	}
	if got.UserID == nil || *got.UserID != "user-1" {
		t.Fatalf("user_id = %v", got.UserID)
	}
	if !got.RequiresOpenAIAuth {
		t.Fatal("requires_openai_auth 应为 true")
	}
	var acct map[string]any
	if err := json.Unmarshal(got.Account, &acct); err != nil {
		t.Fatalf("account 不是合法 JSON: %v", err)
	}
	if acct["email"] != "a@example.com" || acct["type"] != "chatgpt" {
		t.Fatalf("account = %v", acct)
	}
}

func TestParseCodexAccountPayloadNullAccount(t *testing.T) {
	got, err := parseCodexAccountPayload(json.RawMessage(`{"account":null,"userId":null,"requiresOpenaiAuth":false}`))
	if err != nil {
		t.Fatalf("parseCodexAccountPayload: %v", err)
	}
	if got.UserID != nil || got.RequiresOpenAIAuth {
		t.Fatalf("payload = %+v", got)
	}
	if strings.TrimSpace(string(got.Account)) != "null" {
		t.Fatalf("account = %s", got.Account)
	}

	// account 字段整体缺失也归一化成 null，而不是空字节（空字节会让 JSON 输出缺字段）。
	got, err = parseCodexAccountPayload(json.RawMessage(`{"requiresOpenaiAuth":false}`))
	if err != nil {
		t.Fatalf("parseCodexAccountPayload: %v", err)
	}
	if strings.TrimSpace(string(got.Account)) != "null" {
		t.Fatalf("account = %s", got.Account)
	}
}

func TestParseCodexAccountPayloadInvalidJSON(t *testing.T) {
	if _, err := parseCodexAccountPayload(json.RawMessage(`{`)); err == nil {
		t.Fatal("非法 JSON 应报错")
	}
}

func TestCodexAccountRoutesRequireAuth(t *testing.T) {
	srv, _ := newTestServer(t, "secret")
	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/codex/account"},
		{http.MethodPost, "/api/codex/account/login"},
		{http.MethodPost, "/api/codex/account/cancel"},
		{http.MethodPost, "/api/codex/account/logout"},
	}
	for _, rt := range routes {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(rt.method, rt.path, strings.NewReader(`{}`)))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s 无 token 应 401，实际 %d", rt.method, rt.path, rec.Code)
		}
	}
}

func TestCodexAccountRoutesNeedService(t *testing.T) {
	srv, _ := newTestServer(t, "")
	for _, path := range []string{"/api/codex/account", "/api/codex/account/login", "/api/codex/account/cancel", "/api/codex/account/logout"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
		if path == "/api/codex/account" {
			req = httptest.NewRequest(http.MethodGet, path, nil)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s 未装配 Codex 应 503，实际 %d", path, rec.Code)
		}
	}
}
