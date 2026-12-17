package relay

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"modles/internal/domain"
	"modles/internal/store"
)

// makeKeyPrepaid 为测试 Key 所属账户开启预付费并充值。
func (e *testEnv) makeKeyPrepaid(t *testing.T, topup int64) {
	t.Helper()
	ctx := context.Background()
	k, err := e.st.GetAccount(ctx, e.accountID)
	if err != nil {
		t.Fatalf("读取账户失败: %v", err)
	}
	k.Prepaid = true
	if err := e.st.UpdateAccount(ctx, k); err != nil {
		t.Fatalf("切换预付费模式失败: %v", err)
	}
	if topup > 0 {
		if _, _, err := e.st.TopUpAccount(ctx, e.accountID, topup, "", "测试充值", "tester"); err != nil {
			t.Fatalf("充值失败: %v", err)
		}
	}
}

// ============================ 预付费：预扣 + 结算 ============================

func TestPrepaidBalanceReserveAndSettle(t *testing.T) {
	e := newTestEnv(t)
	e.makeKeyPrepaid(t, 100_000)

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	logs := e.waitLogs(1)
	want := expectedCost(100, 20, 40)
	if logs[0].ChargedMicro != want {
		t.Fatalf("扣费应为 %d，实际 %d", want, logs[0].ChargedMicro)
	}

	balance, err := e.st.GetAccountBalance(context.Background(), e.accountID)
	if err != nil {
		t.Fatalf("查询余额失败: %v", err)
	}
	if balance != 100_000-want {
		t.Fatalf("余额应为 %d（= 100000 - 实际扣费 %d），实际 %d", 100_000-want, want, balance)
	}

	// 账本：充值一条 + 用量一条，余额快照连续
	entries, total, err := e.st.ListAccountLedger(context.Background(), e.accountID, 1, 20)
	if err != nil {
		t.Fatalf("查询账本失败: %v", err)
	}
	if total != 2 {
		t.Fatalf("账本应有 2 条（topup + usage），实际 %d: %+v", total, entries)
	}
	// 倒序：最新是 usage
	if entries[0].Reason != store.LedgerReasonUsage || entries[0].DeltaMicro != -want {
		t.Fatalf("最新账本条目应为用量扣费: %+v", entries[0])
	}
	if entries[0].BalanceAfterMicro != balance || entries[0].RefRequestID != logs[0].RequestID {
		t.Fatalf("账本应关联 request_id 并记录余额快照: %+v", entries[0])
	}
	if entries[1].Reason != store.LedgerReasonTopUp || entries[1].DeltaMicro != 100_000 {
		t.Fatalf("最早条目应为充值: %+v", entries[1])
	}

	// 结算幂等：重复结算不会二次扣余额
	err = e.st.Settle(context.Background(), &store.SettleRequest{
		RequestID: logs[0].RequestID, ChargedMicro: want, CostMicro: want,
		PromptTokens: 100, CompletionTokens: 20, APIKeyID: e.keyID, AccountID: e.accountID,
	})
	if err != nil {
		t.Fatalf("重复结算应幂等: %v", err)
	}
	balance2, _ := e.st.GetAccountBalance(context.Background(), e.accountID)
	if balance2 != balance {
		t.Fatalf("重复结算不应再次扣余额: before=%d after=%d", balance, balance2)
	}
}

func TestPrepaidInsufficientBalanceRejected(t *testing.T) {
	e := newTestEnv(t)
	e.makeKeyPrepaid(t, 100) // 远小于一次请求的预授权（≈ estPrompt + 1024 输出）

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 402 {
		t.Fatalf("余额不足应返回 402，实际 %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "insufficient_quota") || !strings.Contains(string(raw), "余额") {
		t.Fatalf("错误信息应说明余额不足: %s", raw)
	}
	if got := e.up.callCount.Load(); got != 0 {
		t.Fatalf("余额不足时不应调用上游，实际 %d 次", got)
	}
	balance, _ := e.st.GetAccountBalance(context.Background(), e.accountID)
	if balance != 100 {
		t.Fatalf("被拒绝的请求不应扣余额，实际 %d", balance)
	}
	logs := e.waitLogs(1)
	if logs[0].StatusCode != 402 {
		t.Fatalf("应记录 402 日志: %+v", logs[0])
	}
}

func TestPrepaidRefundOnUpstreamFailure(t *testing.T) {
	e := newTestEnv(t)
	e.makeKeyPrepaid(t, 100_000)
	e.up.mu.Lock()
	e.up.failStatus = 500
	e.up.mu.Unlock()

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 500 {
		t.Fatalf("上游 500 应透传，实际 %d: %s", resp.StatusCode, raw)
	}
	// 上游失败不产生费用：预扣应全额退回
	waitFor(t, "预扣应全额退回", func() bool {
		bal, _ := e.st.GetAccountBalance(context.Background(), e.accountID)
		return bal == 100_000
	})
	entries, _, err := e.st.ListAccountLedger(context.Background(), e.accountID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Reason != store.LedgerReasonTopUp {
		t.Fatalf("释放未入账的预扣不应新增流水: %+v", entries)
	}
}

// 预付费账户下的 Key 同时配置了预算：两者都要满足
func TestPrepaidWithBudgetBothApply(t *testing.T) {
	e := newTestEnv(t)
	e.makeKeyPrepaid(t, 100_000)
	e.addBudget(domain.ScopeKey, e.keyID, domain.PeriodTotal, 1000) // 预算极小

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 402 {
		t.Fatalf("预算不足应返回 402，实际 %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "预算") {
		t.Fatalf("应提示预算不足: %s", raw)
	}
	// 预算拒绝时余额不能被扣（同一事务回滚）
	balance, _ := e.st.GetAccountBalance(context.Background(), e.accountID)
	if balance != 100_000 {
		t.Fatalf("预算拒绝后余额应不变，实际 %d", balance)
	}
}

func TestDistinctKeysShareAccountWallet(t *testing.T) {
	e := newTestEnv(t)
	const initial int64 = 3000 // 足够一份 1024 输出 token 预扣，不足两份。
	e.makeKeyPrepaid(t, initial)
	secret, prefix, last4, hash, err := apiKeyForTest(e.srv.cfg.Security.KeySecret)
	if err != nil {
		t.Fatal(err)
	}
	key := &domain.APIKey{AccountID: e.accountID, Name: "second key", KeyPrefix: prefix, KeyLast4: last4, KeyHash: hash, Enabled: true, AllowedAllBindings: true}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.st.CreateKey(ctx, key, nil); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	e.up.chatGate = gate
	request := func(secret string) (int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.httpServer.URL+"/v1/chat/completions", strings.NewReader(`{"model":"my-gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		return resp.StatusCode, nil
	}
	result := make(chan error, 1)
	go func() {
		status, err := request(e.keySecret)
		if err == nil && status != 200 {
			err = fmt.Errorf("first key returned %d", status)
		}
		result <- err
	}()
	waitFor(t, "first key has reached upstream", func() bool { return e.up.callCount.Load() == 1 })
	var held int64
	if err := e.st.DB().QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_micro),0) FROM quota_reservations WHERE scope=? AND scope_id=? AND state=0`, domain.ScopeBalance, e.accountID).Scan(&held); err != nil || held <= initial/2 || held >= initial {
		t.Fatalf("frozen=%d err=%v", held, err)
	}
	frozenBalance, err := e.st.GetAccountBalance(ctx, e.accountID)
	if err != nil || frozenBalance != initial-held {
		t.Fatalf("available=%d want=%d err=%v", frozenBalance, initial-held, err)
	}
	if status, err := request(secret); err != nil || status != 402 {
		t.Fatalf("second key while funds are held: status=%d err=%v", status, err)
	}
	release()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	e.waitLogs(2)
	want := expectedCost(100, 20, 40)
	balance, err := e.st.GetAccountBalance(ctx, e.accountID)
	if err != nil || balance != initial-want || e.up.callCount.Load() != 1 {
		t.Fatalf("balance=%d want=%d calls=%d err=%v", balance, initial-want, e.up.callCount.Load(), err)
	}
	rows, total, err := e.st.ListAccountLedger(ctx, e.accountID, 1, 20)
	if err != nil || total != 2 || len(rows) != 2 || rows[0].KeyID != e.keyID || rows[0].DeltaMicro != -want {
		t.Fatalf("ledger=%+v total=%d err=%v", rows, total, err)
	}
	// 同一把被拒绝的 Key 在释放多余预扣后可以成功，排除无效凭据。
	if status, err := request(secret); err != nil || status != 200 {
		t.Fatalf("second key after settlement: status=%d err=%v", status, err)
	}
	e.waitLogs(3)
	if err := e.st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM quota_reservations WHERE scope=? AND scope_id=? AND state=0`, domain.ScopeBalance, e.accountID).Scan(&held); err != nil || held != 0 {
		t.Fatalf("open holds=%d err=%v", held, err)
	}
	balance, err = e.st.GetAccountBalance(ctx, e.accountID)
	rows, total, ledgerErr := e.st.ListAccountLedger(ctx, e.accountID, 1, 20)
	if err != nil || ledgerErr != nil || balance != initial-2*want || total != 3 || len(rows) != 3 || rows[0].KeyID != key.ID {
		t.Fatalf("final balance=%d ledger=%+v errors=%v / %v", balance, rows, err, ledgerErr)
	}
}
