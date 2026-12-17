package relay

import (
	"context"
	"strings"
	"testing"

	"modles/internal/domain"
)

func TestMetricsRecordedOnRequest(t *testing.T) {
	e := newTestEnv(t)
	e.addBudget(domain.ScopeKey, e.keyID, domain.PeriodTotal, 1_000_000_000)

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	e.waitLogs(1)

	// 指标在 finish() 里写入，等待出现
	waitFor(t, "请求计数指标出现", func() bool {
		return strings.Contains(e.srv.Metrics().Render(), `modles_relay_requests_total{endpoint="chat.completions",result="ok",stream="false"} 1`)
	})
	out := e.srv.Metrics().Render()
	for _, want := range []string{
		`modles_relay_tokens_total{kind="prompt"} 100`,
		`modles_relay_tokens_total{kind="completion"} 20`,
		`modles_relay_tokens_total{kind="cached"} 40`,
		`modles_upstream_attempts_total{endpoint="chat.completions",result="ok"} 1`,
		"modles_relay_inflight 0",
		"# TYPE modles_relay_charged_micro_total counter",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("指标应包含 %q\n%s", want, out)
		}
	}
}

func TestMetricsBudgetAndRateLimitRejects(t *testing.T) {
	e := newTestEnv(t)
	e.addBudget(domain.ScopeKey, e.keyID, domain.PeriodTotal, 100) // 一定被拦

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 402 {
		t.Fatalf("期望 402，实际 %d: %s", resp.StatusCode, raw)
	}
	e.waitLogs(1)
	waitFor(t, "预算拒绝指标出现", func() bool {
		return strings.Contains(e.srv.Metrics().Render(), `modles_budget_rejected_total{scope="key"} 1`)
	})
	out := e.srv.Metrics().Render()
	for _, want := range []string{
		`modles_relay_requests_total{endpoint="chat.completions",result="error",stream="false"} 1`,
		`modles_relay_errors_total{code="insufficient_quota"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("指标应包含 %q\n%s", want, out)
		}
	}

	// 余额不足也会计入 budget_rejected{scope="balance"}
	e2 := newTestEnv(t)
	e2.makeKeyPrepaid(t, 10)
	resp2, _ := e2.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp2.StatusCode != 402 {
		t.Fatalf("余额不足应 402，实际 %d", resp2.StatusCode)
	}
	waitFor(t, "余额拒绝指标出现", func() bool {
		return strings.Contains(e2.srv.Metrics().Render(), `modles_budget_rejected_total{scope="balance"} 1`)
	})
	_ = context.Background()
}
