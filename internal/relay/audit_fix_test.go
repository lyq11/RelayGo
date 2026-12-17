package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"modles/internal/domain"
	"modles/internal/store"
)

// ============================ F01：输出上限同时约束上游请求 ============================

func TestOutputCapEnforcedOnUpstreamRequest(t *testing.T) {
	e := newTestEnv(t)

	// 绑定的 max_output_tokens_cap = 1024（newTestEnv 创建时设定）；客户端要 100000 → 必须被裁剪
	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":      "my-gpt-4o",
		"max_tokens": 100000,
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	e.up.mu.Lock()
	sent := upstreamBody(t, append([]byte(nil), e.up.lastBody...))
	e.up.mu.Unlock()
	if got := numFromAny(sent["max_tokens"]); got != 1024 {
		t.Fatalf("上游收到的 max_tokens 应被裁剪为绑定上限 1024，实际 %v", sent["max_tokens"])
	}

	// 小于上限时保持客户端的值
	resp2, raw2 := e.post("/v1/chat/completions", map[string]any{
		"model":      "my-gpt-4o",
		"max_tokens": 100,
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp2.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp2.StatusCode, raw2)
	}
	e.up.mu.Lock()
	sent2 := upstreamBody(t, append([]byte(nil), e.up.lastBody...))
	e.up.mu.Unlock()
	if got := numFromAny(sent2["max_tokens"]); got != 100 {
		t.Fatalf("小于上限时应保留客户端值 100，实际 %v", sent2["max_tokens"])
	}

	// 客户端没写 max_tokens：补上生效上限，避免上游按自己的默认值输出超出预授权
	resp3, raw3 := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp3.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp3.StatusCode, raw3)
	}
	e.up.mu.Lock()
	sent3 := upstreamBody(t, append([]byte(nil), e.up.lastBody...))
	e.up.mu.Unlock()
	if got := numFromAny(sent3["max_tokens"]); got != 1024 {
		t.Fatalf("缺省时应写入生效上限 1024，实际 %v", sent3["max_tokens"])
	}

	// Responses 端点用 max_output_tokens 字段
	resp4, raw4 := e.post("/v1/responses", map[string]any{"model": "my-gpt-4o", "input": "hi"})
	if resp4.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp4.StatusCode, raw4)
	}
	e.up.mu.Lock()
	sent4 := upstreamBody(t, append([]byte(nil), e.up.lastBody...))
	e.up.mu.Unlock()
	if got := numFromAny(sent4["max_output_tokens"]); got != 1024 {
		t.Fatalf("responses 端点应写入 max_output_tokens=1024，实际 %v", sent4["max_output_tokens"])
	}
}

func TestApplyOutputCap(t *testing.T) {
	// max_completion_tokens 风格保留原字段名
	p := map[string]any{"max_completion_tokens": json.Number("999999")}
	if got := applyOutputCap(p, endpointChat, 512); got != 512 {
		t.Fatalf("生效值应为 512，实际 %d", got)
	}
	if n := numFromAny(p["max_completion_tokens"]); n != 512 {
		t.Fatalf("应收紧 max_completion_tokens=512，实际 %v", p["max_completion_tokens"])
	}
	if _, ok := p["max_tokens"]; ok {
		t.Fatalf("不应凭空新增 max_tokens 字段: %v", p)
	}
	// 两个字段同时存在时都裁剪
	p2 := map[string]any{"max_tokens": json.Number("100"), "max_completion_tokens": json.Number("8000")}
	if got := applyOutputCap(p2, endpointChat, 1024); got != 100 {
		t.Fatalf("生效值应保持 100，实际 %d", got)
	}
	if n := numFromAny(p2["max_completion_tokens"]); n != 100 {
		t.Fatalf("另一个输出上限字段也应裁剪到 100，实际 %v", p2["max_completion_tokens"])
	}
	// responses 端点
	p3 := map[string]any{}
	if got := applyOutputCap(p3, endpointResponses, 2048); got != 2048 {
		t.Fatalf("responses 生效值应为 2048，实际 %d", got)
	}
	if n := numFromAny(p3["max_output_tokens"]); n != 2048 {
		t.Fatalf("应写入 max_output_tokens=2048，实际 %v", p3["max_output_tokens"])
	}
}

// ============================ F06：截断与超长行边界 ============================

func TestNonStreamResponseTooLarge(t *testing.T) {
	e := newTestEnv(t)
	e.cfg.Relay.MaxResponseBytes = 64 // 假上游响应约 300 字节

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 502 {
		t.Fatalf("响应超限应返回 502（不能伪装成成功返回残缺 JSON），实际 %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "upstream_response_too_large") {
		t.Fatalf("错误码应为 upstream_response_too_large: %s", raw)
	}
	logs := e.waitLogs(1)
	if logs[0].StatusCode != 502 || logs[0].ErrorCode != "upstream_response_too_large" {
		t.Fatalf("日志应记录 502 与该错误码: %+v", logs[0])
	}
}

func TestReadLineLimitedBounds(t *testing.T) {
	// 恰好等于上限（含换行）应允许
	line := strings.Repeat("a", 99) + "\n"
	r := bufio.NewReaderSize(strings.NewReader(line), 16)
	got, err := readLineLimited(r, 100)
	if err != nil {
		t.Fatalf("恰好等于上限应允许，实际 %v", err)
	}
	if len(got) != 100 {
		t.Fatalf("应返回完整 100 字节行，实际 %d", len(got))
	}

	// 超过上限：返回 errLineTooLong，且不返回残缺行
	r2 := bufio.NewReaderSize(strings.NewReader(strings.Repeat("b", 101)+"\n"), 16)
	got2, err2 := readLineLimited(r2, 100)
	if !errors.Is(err2, errLineTooLong) {
		t.Fatalf("超过上限应返回 errLineTooLong，实际 %v", err2)
	}
	if got2 != nil {
		t.Fatalf("超限时不应返回残缺行: %q", got2)
	}

	// 正常多行：逐行读出，最后一行无换行符也能返回
	r3 := bufio.NewReaderSize(strings.NewReader("data: a\ndata: b"), 8)
	l1, err := readLineLimited(r3, 100)
	if err != nil || string(l1) != "data: a\n" {
		t.Fatalf("第一行读取错误: %q %v", l1, err)
	}
	l2, err := readLineLimited(r3, 100)
	if !errors.Is(err, io.EOF) || string(l2) != "data: b" {
		t.Fatalf("第二行读取错误: %q %v", l2, err)
	}
}

// ============================ F07：尝试次数、尝试记录、结果未知不重试 ============================

func TestMaxAttemptsRespectsConfig(t *testing.T) {
	e := newTestEnv(t)
	up2 := newFakeUpstream(t)
	up3 := newFakeUpstream(t)
	e.addOpenAISite(t, up2, 1)
	e.addOpenAISite(t, up3, 2)

	e.up.mu.Lock()
	e.up.failStatus = 500
	e.up.mu.Unlock()
	up2.mu.Lock()
	up2.failStatus = 500
	up2.mu.Unlock()
	up3.mu.Lock()
	up3.failStatus = 500
	up3.mu.Unlock()

	// MaxRetries=1 → 最多 2 次上游尝试（即使有 3 个候选）
	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 500 {
		t.Fatalf("最终应透传上游 500，实际 %d: %s", resp.StatusCode, raw)
	}
	totalCalls := e.up.callCount.Load() + up2.callCount.Load() + up3.callCount.Load()
	if totalCalls != 2 {
		t.Fatalf("max_attempts=2 时最多调用 2 次上游，实际 %d", totalCalls)
	}
	logs := e.waitLogs(1)
	attempts, err := e.st.ListAttempts(context.Background(), logs[0].RequestID)
	if err != nil {
		t.Fatalf("查询尝试记录失败: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("应记录 2 次尝试，实际 %d: %+v", len(attempts), attempts)
	}
	for i, a := range attempts {
		if a.StatusCode != 500 || a.AttemptNo != i+1 {
			t.Fatalf("第 %d 次尝试记录不正确: %+v", i+1, a)
		}
	}
}

func TestAttemptsRecordedOnFailover(t *testing.T) {
	e := newTestEnv(t)
	up2 := newFakeUpstream(t)
	site2, _ := e.addOpenAISite(t, up2, 1)

	e.up.mu.Lock()
	e.up.failStatus = 500
	e.up.mu.Unlock()

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("故障转移后应成功，实际 %d: %s", resp.StatusCode, raw)
	}
	if up2.callCount.Load() != 1 {
		t.Fatalf("第二个上游应被调用 1 次，实际 %d", up2.callCount.Load())
	}
	logs := e.waitLogs(1)
	attempts, err := e.st.ListAttempts(context.Background(), logs[0].RequestID)
	if err != nil {
		t.Fatalf("查询尝试记录失败: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("应记录 2 次尝试，实际 %d: %+v", len(attempts), attempts)
	}
	if attempts[0].StatusCode != 500 || attempts[0].SiteID != e.siteID || attempts[0].ErrorCode == "" {
		t.Fatalf("第一次尝试应记录 500 与失败站点: %+v", attempts[0])
	}
	if attempts[1].StatusCode != 200 || attempts[1].SiteID != site2 || attempts[1].ErrorCode != "" {
		t.Fatalf("第二次尝试应记录 200 与成功站点: %+v", attempts[1])
	}
	// 结算只记一次、且归属成功站点
	if logs[0].SiteID != site2 || logs[0].PromptTokens != 100 {
		t.Fatalf("明细应归属最终成功的站点: %+v", logs[0])
	}
}

func TestUnknownOutcomeNotRetried(t *testing.T) {
	e := newTestEnv(t)
	up2 := newFakeUpstream(t)
	e.addOpenAISite(t, up2, 1)

	// 第一个上游很慢 → 站点超时；超时属于"结果未知"，不应换上游重试
	e.up.mu.Lock()
	e.up.delayMs = 600
	e.up.mu.Unlock()
	e.setSiteTimeout(t, e.siteID, 80)

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 502 {
		t.Fatalf("结果未知应返回 502，实际 %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "upstream_result_unknown") {
		t.Fatalf("错误码应为 upstream_result_unknown: %s", raw)
	}
	if up2.callCount.Load() != 0 {
		t.Fatalf("结果未知的失败不应换上游重试，第二个上游被调用 %d 次", up2.callCount.Load())
	}
	// 超出预授权未残留
	waitFor(t, "预授权应被释放", func() bool {
		_, reserved := e.countersFor(domain.ScopeSite, e.siteID, "*")
		return reserved == 0
	})
	logs := e.waitLogs(1)
	if logs[0].StatusCode != 502 || logs[0].ErrorCode != "upstream_result_unknown" {
		t.Fatalf("失败日志不正确: %+v", logs[0])
	}
	attempts, _ := e.st.ListAttempts(context.Background(), logs[0].RequestID)
	if len(attempts) != 1 || attempts[0].ErrorCode != "upstream_call_failed" {
		t.Fatalf("应记录 1 次失败的尝试: %+v", attempts)
	}
}

// ============================ F03：结算幂等与重试队列 ============================

func TestSettleIsIdempotent(t *testing.T) {
	e := newTestEnv(t)
	e.addBudget(domain.ScopeKey, e.keyID, domain.PeriodTotal, 1_000_000_000)

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	logs := e.waitLogs(1)
	l := logs[0]
	usedBefore, _ := e.countersFor(domain.ScopeKey, e.keyID, "*")

	// 用同一 request_id 再结算一次（模拟重试/补偿）
	err := e.st.Settle(context.Background(), &store.SettleRequest{
		RequestID: l.RequestID, CostMicro: 12345, ChargedMicro: 12345,
		PromptTokens: 999, CompletionTokens: 999, TotalTokens: 1998,
		AccountID: e.accountID, APIKeyID: e.keyID, Now: time.Now(),
	})
	if err != nil {
		t.Fatalf("重复结算应幂等成功（返回 nil），实际 %v", err)
	}
	_, total, err := e.st.ListUsageLogs(context.Background(), store.LogFilter{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("查询日志失败: %v", err)
	}
	if total != 1 {
		t.Fatalf("明细应仍只有 1 条，实际 %d", total)
	}
	usedAfter, reserved := e.countersFor(domain.ScopeKey, e.keyID, "*")
	if usedAfter != usedBefore || reserved != 0 {
		t.Fatalf("计数器不应被重复累加: before=%d after=%d reserved=%d", usedBefore, usedAfter, reserved)
	}
}

func TestSettleRetryQueue(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	reqID := "req_retry_test_1"

	// 伪造一次"已预授权、但结算没写成"的请求
	if err := e.st.Reserve(ctx, reqID, []store.BudgetRule{{
		BudgetID: 1, Scope: domain.ScopeKey, ScopeID: e.keyID,
		PeriodKey: "*", LimitMicro: 1_000_000, Amount: 5000,
	}}, nil); err != nil {
		t.Fatalf("预授权失败: %v", err)
	}
	payload, _ := json.Marshal(store.SettleRequest{
		RequestID: reqID, ChargedMicro: 100, CostMicro: 100,
		PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15,
		APIKeyID: e.keyID, AccountID: e.accountID, Now: time.Now(),
	})
	if err := e.st.EnqueueSettleRetry(ctx, reqID, payload, "db down"); err != nil {
		t.Fatalf("入队失败: %v", err)
	}

	// 有结算重试任务的预授权，不能被"过期释放"顺手清掉（否则用量永远补不回来）
	if n, err := e.st.ReleaseStaleReservations(ctx, time.Now().Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("有待重试结算的预授权不应被过期释放: n=%d err=%v", n, err)
	}
	if _, reserved := e.countersFor(domain.ScopeKey, e.keyID, "*"); reserved != 5000 {
		t.Fatalf("预授权应保留 5000，实际 %d", reserved)
	}

	// 后台任务消费队列：结算成功
	items, err := e.st.DueSettleRetries(ctx, time.Now(), 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("应取到 1 条待重试任务: len=%d err=%v", len(items), err)
	}
	var req store.SettleRequest
	if err := json.Unmarshal(items[0].Payload, &req); err != nil {
		t.Fatalf("payload 反序列化失败: %v", err)
	}
	if err := e.st.Settle(ctx, &req); err != nil {
		t.Fatalf("补偿结算失败: %v", err)
	}
	if err := e.st.DeleteSettleRetry(ctx, reqID); err != nil {
		t.Fatalf("删除任务失败: %v", err)
	}
	if items, _ := e.st.DueSettleRetries(ctx, time.Now(), 10); len(items) != 0 {
		t.Fatalf("补偿成功后队列应为空，实际 %d", len(items))
	}
	used, reserved := e.countersFor(domain.ScopeKey, e.keyID, "*")
	if used != 100 || reserved != 0 {
		t.Fatalf("补偿结算后应为 used=100 reserved=0，实际 used=%d reserved=%d", used, reserved)
	}

	// 没有待重试任务后，正常结算过的预授权本来就不会再被释放
	if n, err := e.st.ReleaseStaleReservations(ctx, time.Now().Add(2*time.Hour)); err != nil || n != 0 {
		t.Fatalf("已结算的预授权不应再被释放: n=%d err=%v", n, err)
	}
}

func TestPrepaidSettlementSnapshot(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, _, err := e.st.TopUpAccount(ctx, e.accountID, 1000, "", "", "")
	must(err)
	prepaid := true
	// Replay a new record even though the key is currently postpaid.
	req := store.SettleRequest{RequestID: "zero-hold", APIKeyID: e.keyID, Prepaid: &prepaid, ChargedMicro: 100}
	payload, err := json.Marshal(req)
	must(err)
	var replay store.SettleRequest
	must(json.Unmarshal(payload, &replay))
	must(e.st.Settle(ctx, &replay))
	must(e.st.Settle(ctx, &replay))
	balance, err := e.st.GetAccountBalance(ctx, e.accountID)
	must(err)
	if balance != 900 {
		t.Fatalf("zero hold/replay balance=%d, want 900", balance)
	}
	// Old payloads infer prepaid from the existing hold, even if there are duplicate holds.
	for i := 0; i < 2; i++ {
		must(e.st.Reserve(ctx, "legacy-holds", nil, &store.BalanceRule{AccountID: e.accountID, Amount: 70}))
	}
	var legacy store.SettleRequest
	must(json.Unmarshal([]byte(`{"RequestID":"legacy-holds","ChargedMicro":120}`), &legacy))
	must(e.st.Settle(ctx, &legacy))
	balance, err = e.st.GetAccountBalance(ctx, e.accountID)
	must(err)
	if balance != 780 {
		t.Fatalf("legacy replay balance=%d, want 780", balance)
	}
	postpaid := false
	_, err = e.st.DB().ExecContext(ctx, "UPDATE account_wallets SET prepaid=1 WHERE account_id=?", e.accountID)
	must(err)
	must(e.st.Settle(ctx, &store.SettleRequest{RequestID: "postpaid-snapshot", APIKeyID: e.keyID, Prepaid: &postpaid, ChargedMicro: 50}))
	balance, err = e.st.GetAccountBalance(ctx, e.accountID)
	must(err)
	if balance != 780 {
		t.Fatalf("postpaid snapshot balance=%d, want 780", balance)
	}
}

func TestReservationDeadlineAndCompensationCleanup(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, _, err := e.st.TopUpAccount(ctx, e.accountID, 1000, "", "", "")
	must(err)
	timed, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	for _, id := range []string{"active", "orphan", "queued"} {
		must(e.st.Reserve(timed, id, nil, &store.BalanceRule{AccountID: e.accountID, Amount: 100}))
	}
	_, err = e.st.DB().ExecContext(ctx, `UPDATE quota_reservations SET created_at=UTC_TIMESTAMP()-INTERVAL 30 MINUTE, expires_at=IF(request_id='active',expires_at,UTC_TIMESTAMP()-INTERVAL 1 SECOND)`)
	must(err)
	must(e.st.EnqueueSettleRetry(ctx, "queued", []byte(`{"RequestID":"queued","ChargedMicro":80}`), "test"))
	n, err := e.st.ReleaseStaleReservations(ctx, time.Now().Add(-10*time.Minute))
	must(err)
	if n != 1 {
		t.Fatalf("released %d holds, want 1", n)
	}
	must(e.st.Settle(ctx, &store.SettleRequest{RequestID: "active", ChargedMicro: 60}))
	must(e.st.Settle(ctx, &store.SettleRequest{RequestID: "queued", ChargedMicro: 80}))
	balance, err := e.st.GetAccountBalance(ctx, e.accountID)
	must(err)
	if balance != 860 {
		t.Fatalf("balance=%d, want 860", balance)
	}
	var entries int
	must(e.st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM account_ledger WHERE account_id=?`, e.accountID).Scan(&entries))
	if entries != 3 {
		t.Fatalf("ledger contains %d entries, want top-up and two charges", entries)
	}
}

func TestReleaseFailureStopsFallback(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, _, err := e.st.TopUpAccount(ctx, e.accountID, 1_000_000, "", "", "")
	must(err)
	_, err = e.st.DB().ExecContext(ctx, "UPDATE account_wallets SET prepaid=1 WHERE account_id=?", e.accountID)
	must(err)
	backup := newFakeUpstream(t)
	e.addOpenAISite(t, backup, 1)
	_, err = e.st.DB().ExecContext(ctx, `CREATE TRIGGER reject_test_release BEFORE UPDATE ON quota_reservations FOR EACH ROW BEGIN IF NEW.state=2 THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test release failure'; END IF; END`)
	must(err)
	t.Cleanup(func() { _, _ = e.st.DB().ExecContext(ctx, "DROP TRIGGER IF EXISTS reject_test_release") })
	e.up.mu.Lock()
	e.up.failStatus = 503
	e.up.mu.Unlock()
	resp, body := e.post("/v1/chat/completions", map[string]any{"model": "my-gpt-4o", "messages": []any{map[string]any{"role": "user", "content": "hello"}}})
	if resp.StatusCode != 500 || e.up.callCount.Load() != 1 || backup.callCount.Load() != 0 {
		t.Fatalf("status=%d primary=%d backup=%d body=%s", resp.StatusCode, e.up.callCount.Load(), backup.callCount.Load(), body)
	}
	e.waitLogs(1)
	balance, err := e.st.GetAccountBalance(ctx, e.accountID)
	must(err)
	if balance != 1_000_000 {
		t.Fatalf("failed request left balance=%d", balance)
	}
}
