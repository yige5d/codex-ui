package codexshim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// usageOfficialTimeout 是 /usage 查询官方费用与额度的总等待上限。
// 变量而非常量：单测可以缩短它验证超时降级。
var usageOfficialTimeout = 5 * time.Second

type rpcRequester func(ctx context.Context, method string, params any) (json.RawMessage, error)

// requestRPC 发一条 Codex JSON-RPC 请求；单测通过 shim.rpcRequest 注入假客户端。
func (s *shim) requestRPC(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if s.rpcRequest != nil {
		return s.rpcRequest(ctx, method, params)
	}
	c := s.getClient()
	if c == nil || (s.sharedMode && !c.Alive()) {
		if err := s.ensureConnected(ctx); err != nil {
			return nil, err
		}
		c = s.getClient()
	}
	if c == nil {
		return nil, errors.New("codex app-server 未连接")
	}
	raw, err := c.Request(ctx, method, params)
	// 共享 daemon 被杀的瞬间，Alive 可能还没来得及翻成 false，请求会撞上
	// 「连接已关闭」。重连并恢复 thread 后重试一次；非共享模式保持原样。
	if err != nil && s.sharedMode && ctx.Err() == nil && !c.Alive() {
		if rerr := s.ensureConnected(ctx); rerr == nil {
			if c2 := s.getClient(); c2 != nil {
				return c2.Request(ctx, method, params)
			}
		}
	}
	return raw, err
}

// officialUsageInfo 是 /usage 期望从 Codex 官方账号拿到的可选信息。
// 任一字段为 nil 表示对应接口不可用或没有可读数据，格式化时按段降级。
type officialUsageInfo struct {
	Cost  *officialCostInfo
	Quota *officialQuotaInfo
}

type officialCostInfo struct {
	HasCredits    bool
	CreditsMicros int64
	HasUSD        bool
	USDMicros     int64
	NativeUSD     bool
}

type officialQuotaInfo struct {
	Plan    string
	Credits *officialCreditsInfo
	Buckets []officialQuotaBucket
}

type officialCreditsInfo struct {
	Unlimited bool
	Balance   string
}

type officialQuotaBucket struct {
	Label   string
	Windows []officialQuotaWindow
}

type officialQuotaWindow struct {
	Kind        string
	UsedPercent float64
	HasUsed     bool
	DurationMin int64
	HasDuration bool
	ResetsAt    int64
	HasResets   bool
}

type usageReadResponse struct {
	ThreadUsage *threadUsagePayload `json:"threadUsage"`
}

type threadUsagePayload struct {
	EstimatedUsageCreditsMicros *int64 `json:"estimatedUsageCreditsMicros"`
	EstimatedUsageUsdMicros     *int64 `json:"estimatedUsageUsdMicros"`
	NativeUsageUsdMicros        *int64 `json:"nativeUsageUsdMicros"`
}

type rateLimitsReadResponse struct {
	RateLimits          *rateLimitSnapshotPayload            `json:"rateLimits"`
	RateLimitsByLimitID map[string]*rateLimitSnapshotPayload `json:"rateLimitsByLimitId"`
}

type rateLimitSnapshotPayload struct {
	LimitID   string                  `json:"limitId"`
	LimitName string                  `json:"limitName"`
	Primary   *rateLimitWindowPayload `json:"primary"`
	Secondary *rateLimitWindowPayload `json:"secondary"`
	Credits   *creditsSnapshotPayload `json:"credits"`
	PlanType  *string                 `json:"planType"`
}

type rateLimitWindowPayload struct {
	UsedPercent       *float64 `json:"usedPercent"`
	WindowDurationMin *int64   `json:"windowDurationMins"`
	ResetsAt          *int64   `json:"resetsAt"`
}

type creditsSnapshotPayload struct {
	HasCredits bool    `json:"hasCredits"`
	Unlimited  bool    `json:"unlimited"`
	Balance    *string `json:"balance"`
}

// fetchOfficialUsage 并发读取当前 Thread 的费用估算与账号额度。
// 两个请求共享 5 秒上限；失败、超时或非官方账号都只返回空字段，由格式化层降级。
func (s *shim) fetchOfficialUsage(threadID string) officialUsageInfo {
	ctx, cancel := context.WithTimeout(context.Background(), usageOfficialTimeout)
	defer cancel()
	params := map[string]any{}
	if strings.TrimSpace(threadID) != "" {
		params["threadId"] = threadID
	}
	type result struct {
		raw json.RawMessage
		err error
	}
	usageCh := make(chan result, 1)
	rateCh := make(chan result, 1)
	go func() {
		raw, err := s.requestRPC(ctx, "account/usage/read", params)
		usageCh <- result{raw: raw, err: err}
	}()
	go func() {
		raw, err := s.requestRPC(ctx, "account/rateLimits/read", params)
		rateCh <- result{raw: raw, err: err}
	}()
	var usageRes, rateRes result
	select {
	case usageRes = <-usageCh:
	case <-ctx.Done():
		usageRes.err = ctx.Err()
	}
	select {
	case rateRes = <-rateCh:
	case <-ctx.Done():
		rateRes.err = ctx.Err()
	}
	var out officialUsageInfo
	if usageRes.err == nil {
		out.Cost = parseOfficialCost(usageRes.raw)
	}
	if rateRes.err == nil {
		out.Quota = parseOfficialQuota(rateRes.raw)
	}
	return out
}

func parseOfficialCost(raw json.RawMessage) *officialCostInfo {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var resp usageReadResponse
	if json.Unmarshal(trimmed, &resp) != nil || resp.ThreadUsage == nil {
		return nil
	}
	tu := resp.ThreadUsage
	out := &officialCostInfo{}
	if tu.EstimatedUsageCreditsMicros != nil {
		out.HasCredits = true
		out.CreditsMicros = *tu.EstimatedUsageCreditsMicros
	}
	if tu.NativeUsageUsdMicros != nil {
		out.HasUSD = true
		out.USDMicros = *tu.NativeUsageUsdMicros
		out.NativeUSD = true
	} else if tu.EstimatedUsageUsdMicros != nil {
		out.HasUSD = true
		out.USDMicros = *tu.EstimatedUsageUsdMicros
	}
	if !out.HasCredits && !out.HasUSD {
		return nil
	}
	return out
}

func parseOfficialQuota(raw json.RawMessage) *officialQuotaInfo {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var resp rateLimitsReadResponse
	if json.Unmarshal(trimmed, &resp) != nil {
		return nil
	}
	if resp.RateLimits == nil && len(resp.RateLimitsByLimitID) == 0 {
		return nil
	}
	out := &officialQuotaInfo{}
	// 先读单桶视图的套餐/余额信息，再按 limit id 排序读分桶，保证输出顺序稳定。
	if resp.RateLimits != nil {
		applyRateLimitMeta(out, resp.RateLimits)
	}
	ids := make([]string, 0, len(resp.RateLimitsByLimitID))
	for id := range resp.RateLimitsByLimitID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		snap := resp.RateLimitsByLimitID[id]
		if snap == nil {
			continue
		}
		applyRateLimitMeta(out, snap)
		label := rateLimitLabel(snap, id)
		if bucket, ok := rateLimitBucketFrom(label, snap); ok {
			out.Buckets = append(out.Buckets, bucket)
		}
	}
	// 分桶视图没有可展示窗口时，再退回单桶视图（与设置页账号区块同一口径）。
	if len(out.Buckets) == 0 && resp.RateLimits != nil {
		label := rateLimitLabel(resp.RateLimits, "")
		if bucket, ok := rateLimitBucketFrom(label, resp.RateLimits); ok {
			out.Buckets = append(out.Buckets, bucket)
		}
	}
	if out.Plan == "" && out.Credits == nil && len(out.Buckets) == 0 {
		return nil
	}
	return out
}

func applyRateLimitMeta(dst *officialQuotaInfo, snap *rateLimitSnapshotPayload) {
	if snap == nil {
		return
	}
	if dst.Plan == "" && snap.PlanType != nil {
		dst.Plan = strings.TrimSpace(*snap.PlanType)
	}
	if dst.Credits == nil && snap.Credits != nil {
		c := &officialCreditsInfo{Unlimited: snap.Credits.Unlimited}
		if snap.Credits.Balance != nil {
			c.Balance = strings.TrimSpace(*snap.Credits.Balance)
		}
		if snap.Credits.HasCredits || c.Unlimited || c.Balance != "" {
			dst.Credits = c
		}
	}
}

func rateLimitLabel(snap *rateLimitSnapshotPayload, fallback string) string {
	if snap != nil {
		if v := strings.TrimSpace(snap.LimitName); v != "" {
			return v
		}
		if v := strings.TrimSpace(snap.LimitID); v != "" {
			return v
		}
	}
	return strings.TrimSpace(fallback)
}

func rateLimitBucketFrom(label string, snap *rateLimitSnapshotPayload) (officialQuotaBucket, bool) {
	bucket := officialQuotaBucket{Label: label}
	if snap == nil {
		return bucket, false
	}
	add := func(kind string, w *rateLimitWindowPayload) {
		if w == nil || w.UsedPercent == nil {
			return
		}
		window := officialQuotaWindow{Kind: kind, UsedPercent: *w.UsedPercent, HasUsed: true}
		if w.WindowDurationMin != nil && *w.WindowDurationMin > 0 {
			window.DurationMin = *w.WindowDurationMin
			window.HasDuration = true
		}
		if w.ResetsAt != nil && *w.ResetsAt > 0 {
			window.ResetsAt = *w.ResetsAt
			window.HasResets = true
		}
		bucket.Windows = append(bucket.Windows, window)
	}
	add("主窗口", snap.Primary)
	add("次窗口", snap.Secondary)
	return bucket, len(bucket.Windows) > 0
}

// buildUsageInfo 组装 /usage 的本地摘要：始终保留会话 token 统计，
// 官方费用/额度能取到多少展示多少，全部不可用时给出降级说明。
func buildUsageInfo(model string, last, total tokenUsage, official officialUsageInfo) string {
	if model == "" {
		model = "codex"
	}
	var b strings.Builder
	b.WriteString("**会话用量（Codex）**\n\n")
	b.WriteString("- 模型：" + model + "\n")
	if total.TotalTokens == 0 && last.TotalTokens == 0 {
		b.WriteString("- 尚无已结算请求的用量数据。\n")
	} else {
		tin, tcache, twrite, tout := claudeUsageFields(total)
		b.WriteString("- 累计总 tokens：" + formatTokensShort(total.TotalTokens) + "\n")
		b.WriteString("- 累计输入：" + formatTokensShort(tin+tcache+twrite) + "（缓存读取 " + formatTokensShort(tcache) + "）\n")
		b.WriteString("- 累计输出：" + formatTokensShort(tout) + "（含推理 " + formatTokensShort(total.ReasoningTokens) + "）\n")
		if last.TotalTokens > 0 {
			lin, lcache, lwrite, lout := claudeUsageFields(last)
			b.WriteString("- 最近一次请求：" + formatTokensShort(lin+lcache+lwrite) + " 输入 / " + formatTokensShort(lout) + " 输出\n")
		}
	}
	b.WriteString("\n**官方账号**\n\n")
	for _, line := range formatOfficialUsageLines(official) {
		b.WriteString(line + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatOfficialUsageLines(official officialUsageInfo) []string {
	if official.Cost == nil && official.Quota == nil {
		return []string{"- 费用与额度：当前连接未使用 Codex 官方账号，或官方接口暂不可用。"}
	}
	var lines []string
	if official.Cost != nil {
		lines = append(lines, formatOfficialCostLine(official.Cost))
	} else {
		lines = append(lines, "- 当前对话费用估算：暂无（官方接口未返回）")
	}
	if official.Quota != nil {
		lines = append(lines, formatOfficialQuotaLines(official.Quota)...)
	} else {
		lines = append(lines, "- 官方额度：暂无（官方接口未返回）")
	}
	return lines
}

func formatOfficialCostLine(cost *officialCostInfo) string {
	var usd, credits string
	if cost.HasUSD {
		usd = formatUsageMicros(cost.USDMicros)
		if !cost.NativeUSD {
			usd = "约 $" + usd
		} else {
			usd = "$" + usd
		}
	}
	if cost.HasCredits {
		credits = "约 " + formatUsageMicros(cost.CreditsMicros) + " credits"
	}
	prefix := "当前对话费用估算："
	if cost.HasUSD && cost.NativeUSD {
		prefix = "当前对话费用："
	}
	switch {
	case usd != "" && credits != "":
		return "- " + prefix + usd + "（" + credits + "）"
	case usd != "":
		return "- " + prefix + usd
	default:
		return "- " + prefix + credits
	}
}

func formatOfficialQuotaLines(quota *officialQuotaInfo) []string {
	var lines []string
	if quota.Plan != "" {
		lines = append(lines, "- 官方套餐："+quota.Plan)
	}
	if quota.Credits != nil {
		if quota.Credits.Unlimited {
			lines = append(lines, "- Credits：不限")
		} else if quota.Credits.Balance != "" {
			lines = append(lines, "- Credits 余额："+quota.Credits.Balance)
		}
	}
	for _, bucket := range quota.Buckets {
		for _, window := range bucket.Windows {
			parts := []string{}
			if window.HasUsed {
				parts = append(parts, fmt.Sprintf("已用 %.0f%%", window.UsedPercent))
			}
			if window.HasResets {
				parts = append(parts, "重置 "+formatUsageResetTime(window.ResetsAt))
			}
			if len(parts) == 0 {
				continue
			}
			head := window.Kind
			if window.HasDuration {
				head += " " + formatUsageWindowDuration(window.DurationMin)
			}
			label := "官方额度"
			if bucket.Label != "" {
				label += "（" + bucket.Label + "，" + head + "）"
			} else {
				label += "（" + head + "）"
			}
			lines = append(lines, "- "+label+"："+strings.Join(parts, "，"))
		}
	}
	if len(lines) == 0 {
		lines = append(lines, "- 官方额度：接口未返回可读的额度信息")
	}
	return lines
}

func formatUsageMicros(micros int64) string {
	sign := ""
	if micros < 0 {
		sign = "-"
		micros = -micros
	}
	whole := micros / 1_000_000
	frac := micros % 1_000_000
	fracStr := strings.TrimRight(fmt.Sprintf("%06d", frac), "0")
	if len(fracStr) < 2 {
		fracStr += strings.Repeat("0", 2-len(fracStr))
	}
	if len(fracStr) > 4 {
		fracStr = fracStr[:4]
	}
	return fmt.Sprintf("%s%d.%s", sign, whole, fracStr)
}

func formatUsageWindowDuration(mins int64) string {
	switch {
	case mins > 0 && mins%1440 == 0:
		return fmt.Sprintf("%d 天", mins/1440)
	case mins > 0 && mins%60 == 0:
		return fmt.Sprintf("%d 小时", mins/60)
	default:
		return fmt.Sprintf("%d 分钟", mins)
	}
}

func formatUsageResetTime(v int64) string {
	sec := v
	if v > 1e12 {
		sec = v / 1000
	}
	return time.Unix(sec, 0).Local().Format("2006-01-02 15:04")
}
