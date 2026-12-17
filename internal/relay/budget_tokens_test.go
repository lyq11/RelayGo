package relay

import (
	"context"
	"strings"
	"testing"
	"time"

	"modles/internal/domain"
)

// addTokenBudget 给某维度加一条以 token 计的预算。
func (e *testEnv) addTokenBudget(scope string, scopeID int64, period string, limitTokens int64) {
	e.t.Helper()
	if err := e.st.CreateBudget(context.Background(), &domain.Budget{
		Scope: scope, ScopeID: scopeID, Period: period, Unit: domain.BudgetUnitTokens,
		LimitMicro: limitTokens, Enabled: true,
	}); err != nil {
		e.t.Fatalf("创建 token 预算失败: %v", err)
	}
}

// ============================ token 口径预算 ============================

func TestTokenBudgetRejects(t *testing.T) {
	e := newTestEnv(t)
	// 预估 token ≈ estPrompt(≈55) + 输出上限(1024) > 500 → 直接拦截
	e.addTokenBudget(domain.ScopeKey, e.keyID, domain.PeriodTotal, 500)

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 402 {
		t.Fatalf("token 预算不足应返回 402，实际 %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "tokens") {
		t.Fatalf("错误信息应说明 token 上限: %s", raw)
	}
	if e.up.callCount.Load() != 0 {
		t.Fatalf("被拦截的请求不应调用上游")
	}
	_, _, usedTok, reservedTok, _ := e.st.CounterValuesAll(context.Background(), domain.ScopeKey, e.keyID, "*")
	if usedTok != 0 || reservedTok != 0 {
		t.Fatalf("被拦截的请求不应计入 token 用量: used=%d reserved=%d", usedTok, reservedTok)
	}
}

func TestTokenBudgetSettlesActualTokens(t *testing.T) {
	e := newTestEnv(t)
	// 足够大的 token 预算：放行后按实际 total tokens 结算（prompt 100 + completion 20 = 120）
	e.addTokenBudget(domain.ScopeKey, e.keyID, domain.PeriodTotal, 5000)

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	logs := e.waitLogs(1)
	if logs[0].TotalTokens != 120 {
		t.Fatalf("明细 total_tokens 应为 120，实际 %d", logs[0].TotalTokens)
	}
	usedMicro, reservedMicro, usedTok, reservedTok, err := e.st.CounterValuesAll(context.Background(), domain.ScopeKey, e.keyID, "*")
	if err != nil {
		t.Fatalf("查询计数器失败: %v", err)
	}
	if usedTok != 120 || reservedTok != 0 {
		t.Fatalf("token 预算应结算为 used_tokens=120 reserved=0，实际 used=%d reserved=%d", usedTok, reservedTok)
	}
	// token 口径预算不会写金额计数（金额预算由 unit=micro 的预算负责）
	if usedMicro != 0 || reservedMicro != 0 {
		t.Fatalf("没有金额预算时不应累加金额计数: used=%d reserved=%d", usedMicro, reservedMicro)
	}
}

func TestTokenBudgetDailyRejectedDoesNotReserve(t *testing.T) {
	e := newTestEnv(t)
	e.addTokenBudget(domain.ScopeAccount, e.accountID, domain.PeriodDay, 100)
	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 402 {
		t.Fatalf("应被日 token 预算拦截，实际 %d: %s", resp.StatusCode, raw)
	}
	_, _, usedTok, reservedTok, _ := e.st.CounterValuesAll(context.Background(), domain.ScopeAccount, e.accountID,
		time.Now().Format("2006-01-02"))
	if usedTok != 0 || reservedTok != 0 {
		t.Fatalf("被拦截后日 token 计数不应残留: used=%d reserved=%d", usedTok, reservedTok)
	}
}
