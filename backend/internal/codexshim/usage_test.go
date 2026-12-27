package codexshim

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOfficialUsageBuildsFullSection(t *testing.T) {
	usageRaw := json.RawMessage(`{
		"summary":{"lifetimeTokens":123},
		"dailyUsageBuckets":null,
		"threadUsage":{
			"threadId":"thread-1",
			"estimatedUsageCreditsMicros":12500000,
			"estimatedUsageUsdMicros":100000,
			"nativeUsageUsdMicros":1230000
		}
	}`)
	rateRaw := json.RawMessage(`{
		"ordinaryUsageAllowed":true,
		"rateLimits":{
			"limitId":"codex",
			"limitName":"Codex",
			"planType":"plus",
			"primary":{"usedPercent":23,"windowDurationMins":300,"resetsAt":1767000000},
			"secondary":{"usedPercent":41.6,"windowDurationMins":10080,"resetsAt":1767500000},
			"credits":{"hasCredits":true,"unlimited":false,"balance":"$9.50"}
		}
	}`)
	official := officialUsageInfo{
		Cost:  parseOfficialCost(usageRaw),
		Quota: parseOfficialQuota(rateRaw),
	}
	if official.Cost == nil || official.Quota == nil {
		t.Fatalf("official parse failed: %#v", official)
	}
	last := tokenUsage{InputTokens: 40000, CachedInputTokens: 30000, OutputTokens: 500, TotalTokens: 40500}
	total := tokenUsage{InputTokens: 120000, CachedInputTokens: 90000, OutputTokens: 2000, TotalTokens: 122000}
	out := buildUsageInfo("m1", last, total, official)
	for _, want := range []string{
		"累计总 tokens：122K",
		"最近一次请求：40.0K 输入 / 500 输出",
		"当前对话费用：$1.23（约 12.50 credits）",
		"官方套餐：plus",
		"Credits 余额：$9.50",
		"官方额度（Codex，主窗口 5 小时）：已用 23%，重置 " + formatUsageResetTime(1767000000),
		"官方额度（Codex，次窗口 7 天）：已用 42%，重置 " + formatUsageResetTime(1767500000),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("/usage 缺少 %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "当前连接未使用 Codex 官方账号") || strings.Contains(out, "暂无（官方接口未返回）") {
		t.Errorf("完整官方数据不应出现降级文案:\n%s", out)
	}
}

func TestOfficialUsageEstimatedUSDAndPartialFallback(t *testing.T) {
	cost := parseOfficialCost(json.RawMessage(`{
		"threadUsage":{
			"estimatedUsageCreditsMicros":2500000,
			"estimatedUsageUsdMicros":500000,
			"nativeUsageUsdMicros":null
		}
	}`))
	if cost == nil {
		t.Fatal("cost parse failed")
	}
	out := buildUsageInfo("m1", tokenUsage{}, tokenUsage{}, officialUsageInfo{Cost: cost})
	if !strings.Contains(out, "当前对话费用估算：约 $0.50（约 2.50 credits）") {
		t.Errorf("缺少 USD 估算与 credits:\n%s", out)
	}
	if !strings.Contains(out, "- 官方额度：暂无（官方接口未返回）") {
		t.Errorf("缺少额度缺失说明:\n%s", out)
	}
	if !strings.Contains(out, "尚无已结算请求的用量数据") {
		t.Errorf("零 token 仍应保留统计说明:\n%s", out)
	}

	// 只有额度：从分桶视图读取，并按 id 稳定排序；缺失的费用段单独说明。
	quota := parseOfficialQuota(json.RawMessage(`{
		"rateLimitsByLimitId":{
			"z-bucket":{"limitName":"Z","primary":{"usedPercent":5,"windowDurationMins":60}},
			"a-bucket":{"limitName":"A","primary":{"usedPercent":80,"windowDurationMins":300},"secondary":{"usedPercent":10,"windowDurationMins":10080}}
		}
	}`))
	if quota == nil {
		t.Fatal("quota parse failed")
	}
	out = buildUsageInfo("m1", tokenUsage{}, tokenUsage{}, officialUsageInfo{Quota: quota})
	if !strings.Contains(out, "官方额度（A，主窗口 5 小时）：已用 80%") ||
		!strings.Contains(out, "官方额度（A，次窗口 7 天）：已用 10%") ||
		!strings.Contains(out, "官方额度（Z，主窗口 1 小时）：已用 5%") {
		t.Errorf("分桶额度输出不正确:\n%s", out)
	}
	if strings.Index(out, "（A，") > strings.Index(out, "（Z，") {
		t.Errorf("分桶应按 limit id 稳定排序:\n%s", out)
	}
	if !strings.Contains(out, "- 当前对话费用估算：暂无（官方接口未返回）") {
		t.Errorf("缺少费用缺失说明:\n%s", out)
	}
}

func TestOfficialUsageAllUnavailableKeepsTokenStats(t *testing.T) {
	empty := buildUsageInfo("", tokenUsage{}, tokenUsage{}, officialUsageInfo{})
	if !strings.Contains(empty, "模型：codex") ||
		!strings.Contains(empty, "尚无已结算请求的用量数据") ||
		!strings.Contains(empty, "费用与额度：当前连接未使用 Codex 官方账号，或官方接口暂不可用。") {
		t.Errorf("全部不可用时的降级输出不正确:\n%s", empty)
	}
	if strings.Contains(empty, "官方额度（") {
		t.Errorf("不可用时不应编造额度窗口:\n%s", empty)
	}

	total := tokenUsage{InputTokens: 100, OutputTokens: 20, TotalTokens: 120}
	out := buildUsageInfo("m1", tokenUsage{}, total, officialUsageInfo{})
	if !strings.Contains(out, "累计总 tokens：120") ||
		!strings.Contains(out, "费用与额度：当前连接未使用 Codex 官方账号，或官方接口暂不可用。") {
		t.Errorf("官方不可用时仍应保留 token 统计:\n%s", out)
	}
}

func TestOfficialUsageMalformedAndOptionalFields(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ``},
		{"null", `null`},
		{"bad-json", `{`},
		{"empty-object", `{}`},
		{"null-thread", `{"threadUsage":null}`},
		{"no-fields", `{"threadUsage":{}}`},
	}
	for _, c := range cases {
		if got := parseOfficialCost(json.RawMessage(c.raw)); got != nil {
			t.Errorf("%s: cost 应返回 nil，实际 %#v", c.name, got)
		}
	}
	quotaCases := []struct {
		name string
		raw  string
	}{
		{"empty", ``},
		{"null", `null`},
		{"bad-json", `{`},
		{"empty-object", `{}`},
		{"no-windows", `{"rateLimits":{"planType":"plus"}}`},
		{"window-missing-used", `{"rateLimits":{"primary":{"windowDurationMins":300}}}`},
	}
	for _, c := range quotaCases {
		got := parseOfficialQuota(json.RawMessage(c.raw))
		if c.name == "no-windows" {
			if got == nil || got.Plan != "plus" {
				t.Errorf("%s: 只含套餐信息时仍应保留，实际 %#v", c.name, got)
			}
			continue
		}
		if got != nil {
			t.Errorf("%s: quota 应返回 nil，实际 %#v", c.name, got)
		}
	}
	if got := parseOfficialQuota(json.RawMessage(`{"rateLimits":{"credits":{"hasCredits":false,"unlimited":true}}}`)); got == nil || got.Credits == nil || !got.Credits.Unlimited {
		t.Errorf("unlimited credits 应可读: %#v", got)
	}
}

func TestFetchOfficialUsageCallsBothRPCsWithThreadID(t *testing.T) {
	usageRaw := json.RawMessage(`{"threadUsage":{"estimatedUsageCreditsMicros":1000000}}`)
	rateRaw := json.RawMessage(`{"rateLimits":{"primary":{"usedPercent":12,"windowDurationMins":300}}}`)
	var mu sync.Mutex
	calls := map[string]map[string]any{}
	s := &shim{rpcRequest: func(_ context.Context, method string, params any) (json.RawMessage, error) {
		mu.Lock()
		if p, ok := params.(map[string]any); ok {
			calls[method] = p
		} else {
			calls[method] = nil
		}
		mu.Unlock()
		switch method {
		case "account/usage/read":
			return usageRaw, nil
		case "account/rateLimits/read":
			return rateRaw, nil
		default:
			return nil, errors.New("unexpected method")
		}
	}}
	got := s.fetchOfficialUsage("thread-xyz")
	if got.Cost == nil || got.Quota == nil {
		t.Fatalf("应解析两段官方数据: %#v", got)
	}
	for _, method := range []string{"account/usage/read", "account/rateLimits/read"} {
		p, ok := calls[method]
		if !ok {
			t.Errorf("未调用 %s", method)
			continue
		}
		if p["threadId"] != "thread-xyz" {
			t.Errorf("%s params = %#v, want threadId", method, p)
		}
	}
}

func TestFetchOfficialUsageErrorsAndTimeoutDegrade(t *testing.T) {
	s := &shim{rpcRequest: func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		return nil, errors.New("third-party provider: " + method)
	}}
	got := s.fetchOfficialUsage("thread-1")
	if got.Cost != nil || got.Quota != nil {
		t.Fatalf("接口失败应返回空数据: %#v", got)
	}

	old := usageOfficialTimeout
	usageOfficialTimeout = 30 * time.Millisecond
	defer func() { usageOfficialTimeout = old }()
	s = &shim{rpcRequest: func(ctx context.Context, _ string, _ any) (json.RawMessage, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	start := time.Now()
	got = s.fetchOfficialUsage("thread-1")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("超时降级耗时过长: %v", elapsed)
	}
	if got.Cost != nil || got.Quota != nil {
		t.Fatalf("超时应返回空数据: %#v", got)
	}

	// 未连接 app-server 时也不应 panic，直接降级。
	got = (&shim{}).fetchOfficialUsage("thread-1")
	if got.Cost != nil || got.Quota != nil {
		t.Fatalf("无客户端应返回空数据: %#v", got)
	}
}
