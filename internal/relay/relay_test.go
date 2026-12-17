package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"modles/internal/domain"
	"modles/internal/pricing"
	"modles/internal/store"
)

// waitFor 轮询等待条件成立（结算是在 handler 返回前完成的，但客户端可能先拿到响应）。
func waitFor(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时: %s", desc)
}

func (e *testEnv) waitLogs(n int) []domain.UsageLog {
	e.t.Helper()
	var out []domain.UsageLog
	waitFor(e.t, fmt.Sprintf("等待 %d 条日志", n), func() bool {
		out = e.logs()
		return len(out) >= n
	})
	return out
}

func expectedCost(prompt, completion, cached int64) int64 {
	return pricing.Cost(pricing.Prices{
		In: priceInMicro, Out: priceOutMicro,
		CacheRead: priceCacheReadMicro, CacheWrite: priceCacheWriteMicro,
	}, pricing.Usage{Prompt: prompt, Completion: completion, Cached: cached})
}

// addBudget 给某个维度加一条预算（计数器只对已配置预算的维度维护）。
func (e *testEnv) addBudget(scope string, scopeID int64, period string, limit int64) {
	e.t.Helper()
	if err := e.st.CreateBudget(context.Background(), &domain.Budget{
		Scope: scope, ScopeID: scopeID, Period: period, LimitMicro: limit, Enabled: true,
	}); err != nil {
		e.t.Fatalf("创建预算失败: %v", err)
	}
}

// ============================ 非流式 chat/completions ============================

func TestChatCompletionsNonStream(t *testing.T) {
	e := newTestEnv(t)
	// 计数器只对配置了预算的维度维护，这里先把各维度预算配上
	const bigLimit int64 = 1_000_000_000
	e.addBudget(domain.ScopeGlobal, 0, domain.PeriodTotal, bigLimit)
	e.addBudget(domain.ScopeAccount, e.accountID, domain.PeriodTotal, bigLimit)
	e.addBudget(domain.ScopeKey, e.keyID, domain.PeriodTotal, bigLimit)
	e.addBudget(domain.ScopeBinding, e.bindingID, domain.PeriodTotal, bigLimit)
	e.addBudget(domain.ScopeSite, e.siteID, domain.PeriodTotal, bigLimit)

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}

	// 上游应该收到的 model 是上游真实名
	e.up.mu.Lock()
	gotModel := e.up.lastModel
	e.up.mu.Unlock()
	if gotModel != e.upstreamName {
		t.Fatalf("上游收到的 model 应为 %s，实际 %s", e.upstreamName, gotModel)
	}

	logs := e.waitLogs(1)
	l := logs[0]
	if l.PromptTokens != 100 || l.CompletionTokens != 20 || l.CachedTokens != 40 || l.TotalTokens != 120 {
		t.Fatalf("usage 记录不正确: %+v", l)
	}
	want := expectedCost(100, 20, 40)
	if l.CostMicro != want {
		t.Fatalf("成本应为 %d micro，实际 %d", want, l.CostMicro)
	}
	if l.ChargedMicro != want {
		t.Fatalf("对外扣费应等于成本价（无售价覆盖）: want %d got %d", want, l.ChargedMicro)
	}
	if l.StatusCode != 200 || l.ErrorCode != "" || l.UsageEstimated {
		t.Fatalf("日志状态字段不正确: %+v", l)
	}
	if l.AccountID != e.accountID || l.APIKeyID != e.keyID || l.BindingID != e.bindingID || l.SiteID != e.siteID {
		t.Fatalf("日志关联 id 不正确: %+v", l)
	}

	// 计数器：key / account / binding 维度按对外售价；global / site 维度按成本价
	used, reserved := e.countersFor(domain.ScopeKey, e.keyID, "*")
	if used != want || reserved != 0 {
		t.Fatalf("key 维度计数器应为 used=%d reserved=0，实际 used=%d reserved=%d", want, used, reserved)
	}
	used, reserved = e.countersFor(domain.ScopeSite, e.siteID, "*")
	if used != want || reserved != 0 {
		t.Fatalf("site 维度计数器错误: used=%d reserved=%d", used, reserved)
	}
	for _, sc := range []struct {
		scope string
		id    int64
	}{{domain.ScopeGlobal, 0}, {domain.ScopeAccount, e.accountID}, {domain.ScopeBinding, e.bindingID}} {
		u, r := e.countersFor(sc.scope, sc.id, "*")
		if u != want || r != 0 {
			t.Fatalf("%s 维度计数器错误: used=%d reserved=%d", sc.scope, u, r)
		}
	}
}

// ============================ 流式 chat/completions ============================

func TestChatCompletionsStream(t *testing.T) {
	e := newTestEnv(t)

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"stream":   true,
		"messages": []any{map[string]any{"role": "user", "content": "hello"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("流式响应 Content-Type 应为 text/event-stream，实际 %s", ct)
	}
	body := string(raw)
	if !strings.Contains(body, "Hello") || !strings.Contains(body, "[DONE]") {
		t.Fatalf("流式响应应透传上游数据: %s", body)
	}

	// 应该给上游注入了 stream_options.include_usage
	e.up.mu.Lock()
	injected := e.up.lastInject
	e.up.mu.Unlock()
	if !injected {
		t.Fatalf("流式请求应自动注入 stream_options.include_usage")
	}

	logs := e.waitLogs(1)
	l := logs[0]
	if !l.Stream {
		t.Fatalf("日志应标记为流式")
	}
	if l.PromptTokens != 100 || l.CompletionTokens != 20 || l.CachedTokens != 40 {
		t.Fatalf("流式 usage 解析不正确: %+v", l)
	}
	if l.CostMicro != expectedCost(100, 20, 40) {
		t.Fatalf("流式成本不正确: %d", l.CostMicro)
	}
	if l.TTFTMs < 0 {
		t.Fatalf("TTFT 记录异常")
	}
}

// 上游不认识 stream_options：应自动去掉注入重试一次
func TestStreamOptionsRejectedRetry(t *testing.T) {
	e := newTestEnv(t)
	e.up.mu.Lock()
	e.up.failStatus = 400
	e.up.failContains = true
	e.up.mu.Unlock()

	resp, _ := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"stream":   true,
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	// 去掉注入后上游依然返回 400（假上游对任何请求都失败），但必须确认发起了第二次不带 stream_options 的请求
	if resp.StatusCode != 400 {
		t.Fatalf("上游 400 应原样透传，实际 %d", resp.StatusCode)
	}
	if got := e.up.callCount.Load(); got != 2 {
		t.Fatalf("应去掉 stream_options 重试一次，实际上游调用次数 %d", got)
	}
	logs := e.waitLogs(1)
	attempts, err := e.st.ListAttempts(context.Background(), logs[0].RequestID)
	if err != nil || len(attempts) != 2 {
		t.Fatalf("应分别记录两次发送: %+v, err=%v", attempts, err)
	}
	for i, a := range attempts {
		if a.AttemptNo != i+1 || a.SiteID != e.siteID || a.StatusCode != 400 {
			t.Fatalf("第 %d 次尝试记录不正确: %+v", i+1, a)
		}
	}
	// 失败请求不应留下预授权
	waitFor(t, "预授权应被释放", func() bool {
		_, reserved := e.countersFor(domain.ScopeSite, e.siteID, "*")
		return reserved == 0
	})
}

func TestStreamOptionsRetryExcludedWhenAttemptsExhausted(t *testing.T) {
	e := newTestEnv(t)
	e.cfg.Relay.MaxRetries = 0
	e.up.mu.Lock()
	e.up.failStatus = 400
	e.up.failContains = true
	e.up.mu.Unlock()

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"stream":   true,
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 400 || !strings.Contains(string(raw), "stream_options") {
		t.Fatalf("应透传首次上游错误，实际 %d: %s", resp.StatusCode, raw)
	}
	if got := e.up.callCount.Load(); got != 1 {
		t.Fatalf("只允许一次发送，实际 %d", got)
	}
	logs := e.waitLogs(1)
	attempts, err := e.st.ListAttempts(context.Background(), logs[0].RequestID)
	if err != nil || len(attempts) != 1 || attempts[0].StatusCode != 400 {
		t.Fatalf("应只记录首次 400: %+v, err=%v", attempts, err)
	}
}

// ============================ Responses API ============================

func TestResponsesNonStream(t *testing.T) {
	e := newTestEnv(t)
	resp, raw := e.post("/v1/responses", map[string]any{
		"model": "my-gpt-4o",
		"input": "hello",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	logs := e.waitLogs(1)
	l := logs[0]
	if l.Endpoint != "responses" {
		t.Fatalf("endpoint 应记录为 responses，实际 %s", l.Endpoint)
	}
	if l.PromptTokens != 100 || l.CompletionTokens != 20 || l.CachedTokens != 40 {
		t.Fatalf("responses usage 解析不正确: %+v", l)
	}
}

func TestResponsesStream(t *testing.T) {
	e := newTestEnv(t)
	resp, raw := e.post("/v1/responses", map[string]any{
		"model":  "my-gpt-4o",
		"input":  "hello",
		"stream": true,
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "response.completed") {
		t.Fatalf("流式响应应包含 response.completed 事件: %s", raw)
	}
	logs := e.waitLogs(1)
	l := logs[0]
	if l.PromptTokens != 100 || l.CompletionTokens != 20 || l.CachedTokens != 40 {
		t.Fatalf("responses 流式 usage 解析不正确: %+v", l)
	}
}

// ============================ 上游不返回 usage 时的兜底估算 ============================

func TestUsageFallbackEstimate(t *testing.T) {
	e := newTestEnv(t)
	e.up.mu.Lock()
	e.up.noUsage = true
	e.up.mu.Unlock()

	resp, _ := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d", resp.StatusCode)
	}
	logs := e.waitLogs(1)
	l := logs[0]
	if !l.UsageEstimated {
		t.Fatalf("上游未返回 usage 时应标记 usage_estimated")
	}
	// 非流式且上游没给 usage：按请求体估算输入 + 响应文本估算输出，绝不能静默按 0 计
	if l.PromptTokens <= 0 || l.CompletionTokens <= 0 {
		t.Fatalf("兜底估算应得到非 0 的输入/输出 token: %+v", l)
	}
	if l.CostMicro <= 0 {
		t.Fatalf("兜底估算后成本不应为 0: %+v", l)
	}

	// 流式兜底：同样要计入 prompt 估算，不能只算输出
	resp2, _ := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"stream":   true,
		"messages": []any{map[string]any{"role": "user", "content": "hello stream"}},
	})
	if resp2.StatusCode != 200 {
		t.Fatalf("流式期望 200，实际 %d", resp2.StatusCode)
	}
	logs = e.waitLogs(2)
	l2 := logs[0]
	if l2.Stream != true || !l2.UsageEstimated {
		t.Fatalf("流式兜底应标记 estimated: %+v", l2)
	}
	if l2.PromptTokens <= 0 || l2.CompletionTokens <= 0 {
		t.Fatalf("流式兜底估算应得到非 0 的输入/输出 token: %+v", l2)
	}
}

// ============================ 预算拦截 ============================

func TestKeyBudgetExceeded(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()

	// 预算：该 key 总额度 1000 micro（约 $0.001），单次预授权 ~2105 micro 就会超
	if err := e.st.CreateBudget(ctx, &domain.Budget{
		Scope: domain.ScopeKey, ScopeID: e.keyID, Period: domain.PeriodTotal, LimitMicro: 1000, Enabled: true,
	}); err != nil {
		t.Fatalf("创建预算失败: %v", err)
	}

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}},
	})
	if resp.StatusCode != 402 {
		t.Fatalf("预算不足应返回 402，实际 %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "insufficient_quota") {
		t.Fatalf("错误码应为 insufficient_quota: %s", raw)
	}
	// 被拦截后不应残留预授权，也不应有 usage
	if used, reserved := e.countersFor(domain.ScopeKey, e.keyID, "*"); used != 0 || reserved != 0 {
		t.Fatalf("被拦截的请求不应计入用量: used=%d reserved=%d", used, reserved)
	}
	logs := e.waitLogs(1)
	if logs[0].StatusCode != 402 {
		t.Fatalf("应记录拒绝日志，实际 %+v", logs[0])
	}
}

func TestBudgetDailyWindow(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	day := time.Now().Format("2006-01-02")

	if err := e.st.CreateBudget(ctx, &domain.Budget{
		Scope: domain.ScopeAccount, ScopeID: e.accountID, Period: domain.PeriodDay, LimitMicro: 1000, Enabled: true,
	}); err != nil {
		t.Fatalf("创建日预算失败: %v", err)
	}
	resp, _ := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}},
	})
	if resp.StatusCode != 402 {
		t.Fatalf("日预算不足应返回 402，实际 %d", resp.StatusCode)
	}
	if used, reserved := e.countersFor(domain.ScopeAccount, e.accountID, day); used != 0 || reserved != 0 {
		t.Fatalf("日维度不应残留: used=%d reserved=%d", used, reserved)
	}
}

// 并发下预算不能被击穿：used + reserved 任何时刻都不能超过上限
func TestConcurrentBudgetNoOverspend(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	e.up.mu.Lock()
	e.up.compTok = 1024 // 让实际输出 token 接近预授权上限
	e.up.cachedTok = 0
	e.up.mu.Unlock()

	const limit int64 = 10000
	if err := e.st.CreateBudget(ctx, &domain.Budget{
		Scope: domain.ScopeKey, ScopeID: e.keyID, Period: domain.PeriodTotal, LimitMicro: limit, Enabled: true,
	}); err != nil {
		t.Fatalf("创建预算失败: %v", err)
	}

	const n = 30
	var okCount, rejected, other atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, _ := e.post("/v1/chat/completions", map[string]any{
				"model":      "my-gpt-4o",
				"max_tokens": 1024,
				"messages":   []any{map[string]any{"role": "user", "content": "hello"}},
			})
			switch resp.StatusCode {
			case 200:
				okCount.Add(1)
			case 402:
				rejected.Add(1)
			default:
				other.Add(1)
			}
		}()
	}
	wg.Wait()

	if other.Load() != 0 {
		t.Fatalf("出现非预期状态码（应为 200 或 402），数量 %d", other.Load())
	}
	if okCount.Load() == 0 {
		t.Fatalf("至少要有一个请求成功")
	}

	// 等所有结算完成
	waitFor(t, "所有预授权应结算完毕", func() bool {
		_, reserved := e.countersFor(domain.ScopeKey, e.keyID, "*")
		return reserved == 0
	})

	used, reserved := e.countersFor(domain.ScopeKey, e.keyID, "*")
	if reserved != 0 {
		t.Fatalf("结算后 reserved 应为 0，实际 %d", reserved)
	}
	if used > limit {
		t.Fatalf("预算被击穿：used=%d > limit=%d", used, limit)
	}
	perReq := expectedCost(100, 1024, 0)
	if used != perReq*okCount.Load() {
		t.Fatalf("计费与成功次数不符: used=%d, 单次=%d, 成功=%d", used, perReq, okCount.Load())
	}
	t.Logf("并发预算测试: 成功=%d 拒绝=%d used=%d/%d", okCount.Load(), rejected.Load(), used, limit)
}

// ============================ 上游故障转移 ============================

func TestFallbackToSecondTarget(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()

	// 第二个上游：正常
	up2 := newFakeUpstream(t)
	site2 := &domain.Site{Name: "备用站点", BaseURL: up2.srv.URL + "/v1", Headers: map[string]string{}, TimeoutMs: 15000, InjectStreamUsage: true, Enabled: true}
	if err := e.st.CreateSite(ctx, site2); err != nil {
		t.Fatalf("创建站点失败: %v", err)
	}
	sm2 := &domain.SiteModel{
		SiteID: site2.ID, UpstreamName: "backup-model", DisplayName: "备用模型",
		PriceInMicro: priceInMicro, PriceOutMicro: priceOutMicro, PriceCacheReadMicro: priceCacheReadMicro,
		PriceCacheWriteMicro: priceCacheWriteMicro, SupportsStream: true, SupportsResponses: true, Enabled: true,
	}
	if err := e.st.CreateSiteModel(ctx, sm2); err != nil {
		t.Fatalf("创建上游模型失败: %v", err)
	}
	// priority 1：排在原目标之后
	if err := e.st.CreateBindingTarget(ctx, &domain.BindingTarget{
		BindingID: e.bindingID, SiteModelID: sm2.ID, Priority: 1, Weight: 1, Enabled: true,
	}); err != nil {
		t.Fatalf("创建绑定目标失败: %v", err)
	}

	// 主上游挂掉
	e.up.mu.Lock()
	e.up.failStatus = 503
	e.up.mu.Unlock()

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("主上游 5xx 时应自动切换备用上游，实际 %d: %s", resp.StatusCode, raw)
	}
	logs := e.waitLogs(1)
	l := logs[0]
	if l.SiteID != site2.ID {
		t.Fatalf("日志应记录实际服务的备用站点 %d，实际 %d", site2.ID, l.SiteID)
	}
	if l.PromptTokens != 100 || l.CompletionTokens != 20 {
		t.Fatalf("备用上游 usage 未正确入库: %+v", l)
	}
	// 失败的上游不应留下预授权
	waitFor(t, "预授权应结清", func() bool {
		_, r1 := e.countersFor(domain.ScopeSite, e.siteID, "*")
		_, r2 := e.countersFor(domain.ScopeSite, site2.ID, "*")
		return r1 == 0 && r2 == 0
	})
}

// ============================ 鉴权 / 模型白名单 / 模型列表 ============================

func TestKeyBindingAllowlist(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()

	// 把 key 限制在另一个绑定上（这里直接限制为不含当前绑定）
	if err := e.st.UpdateKey(ctx, &domain.APIKey{
		ID: e.keyID, Name: "测试 key", Enabled: true, AllowedAllBindings: false,
	}, []int64{9999}, true); err != nil {
		t.Fatalf("更新 key 失败: %v", err)
	}
	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}},
	})
	if resp.StatusCode != 403 {
		t.Fatalf("未授权的模型应返回 403，实际 %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "model_not_allowed") {
		t.Fatalf("错误码应为 model_not_allowed: %s", raw)
	}
}

func TestUnknownModel(t *testing.T) {
	e := newTestEnv(t)
	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "no-such-model",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}},
	})
	if resp.StatusCode != 404 {
		t.Fatalf("未知模型应返回 404，实际 %d: %s", resp.StatusCode, raw)
	}
}

func TestModelsEndpoint(t *testing.T) {
	e := newTestEnv(t)
	req, _ := http.NewRequest("GET", e.httpServer.URL+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+e.keySecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d", resp.StatusCode)
	}
	var out struct {
		Object string `json:"object"`
		Data   []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if out.Object != "list" || len(out.Data) != 1 || out.Data[0].ID != "my-gpt-4o" {
		t.Fatalf("模型列表不正确: %+v", out)
	}
}

func TestInvalidAPIKey(t *testing.T) {
	e := newTestEnv(t)
	req, _ := http.NewRequest("POST", e.httpServer.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"my-gpt-4o","messages":[]}`))
	req.Header.Set("Authorization", "Bearer sk-ml-wrong")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("错误 key 应返回 401，实际 %d", resp.StatusCode)
	}
}

// 绑定层设置对外售价后：charged 用售价、cost 用上游价，预算维度口径不同
func TestBindingPriceOverride(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	const bigLimit int64 = 1_000_000_000
	e.addBudget(domain.ScopeKey, e.keyID, domain.PeriodTotal, bigLimit)
	e.addBudget(domain.ScopeSite, e.siteID, domain.PeriodTotal, bigLimit)

	b, err := e.st.GetBinding(ctx, e.bindingID)
	if err != nil {
		t.Fatalf("读取绑定失败: %v", err)
	}
	sellIn, sellOut := int64(2_000_000), int64(4_000_000) // 2x 加价
	b.PriceInMicro = &sellIn
	b.PriceOutMicro = &sellOut
	b.PriceCacheReadMicro = &sellIn
	if err := e.st.UpdateBinding(ctx, b); err != nil {
		t.Fatalf("更新绑定失败: %v", err)
	}
	// 清缓存，避免读到旧路由
	e.srv.routes = newRouteCache(2 * time.Second)

	resp, _ := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d", resp.StatusCode)
	}
	logs := e.waitLogs(1)
	l := logs[0]
	wantCost := expectedCost(100, 20, 40)
	wantCharged := pricing.Cost(pricing.Prices{In: sellIn, Out: sellOut, CacheRead: sellIn, CacheWrite: sellIn},
		pricing.Usage{Prompt: 100, Completion: 20, Cached: 40})
	if l.CostMicro != wantCost {
		t.Fatalf("成本应按上游价: want %d got %d", wantCost, l.CostMicro)
	}
	if l.ChargedMicro != wantCharged {
		t.Fatalf("对外扣费应按售价: want %d got %d", wantCharged, l.ChargedMicro)
	}
	// key 维度按售价，site 维度按成本价
	keyUsed, _ := e.countersFor(domain.ScopeKey, e.keyID, "*")
	siteUsed, _ := e.countersFor(domain.ScopeSite, e.siteID, "*")
	if keyUsed != wantCharged {
		t.Fatalf("key 维度应按售价 %d，实际 %d", wantCharged, keyUsed)
	}
	if siteUsed != wantCost {
		t.Fatalf("site 维度应按成本价 %d，实际 %d", wantCost, siteUsed)
	}
}

// 限流：RPM = 2，连续 3 次请求第 3 次应 429
func TestRPMLimit(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()

	k, err := e.st.GetKey(ctx, e.keyID)
	if err != nil {
		t.Fatalf("读取 key 失败: %v", err)
	}
	k.RPMLimit = 2
	if err := e.st.UpdateKey(ctx, k, nil, false); err != nil {
		t.Fatalf("更新 key 失败: %v", err)
	}
	codes := []int{}
	for i := 0; i < 3; i++ {
		resp, _ := e.post("/v1/chat/completions", map[string]any{
			"model":    "my-gpt-4o",
			"messages": []any{map[string]any{"role": "user", "content": "hello"}},
		})
		codes = append(codes, resp.StatusCode)
	}
	if codes[0] != 200 || codes[1] != 200 || codes[2] != 429 {
		t.Fatalf("RPM 限流不符合预期，状态码序列: %v", codes)
	}
}

var _ = store.ErrNotFound

func TestResponsesPaths(t *testing.T) {
	e := newTestEnv(t)
	for _, path := range []string{"/responses", "/responses/", "/v1/responses", "/v1/responses/"} {
		resp, raw := e.post(path, map[string]any{"model": "my-gpt-4o", "input": "hello", "stream": true})
		if resp.StatusCode != 200 || !strings.Contains(string(raw), "response.completed") {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, raw)
		}
	}
	if e.up.callCount.Load() != 4 {
		t.Fatal("unexpected upstream count")
	}
	for _, log := range e.waitLogs(4) {
		if log.Endpoint != "responses" || log.ChargedMicro != 104 {
			t.Fatalf("%+v", log)
		}
	}
}
