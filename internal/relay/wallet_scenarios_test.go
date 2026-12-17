package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"modles/internal/domain"
	"modles/internal/store"
)

func checkCharges(t *testing.T, e *testEnv, initial int64, n int, want int64) {
	t.Helper()
	ctx := context.Background()
	var logs, sum, holds int64
	err := e.st.DB().QueryRow("SELECT COUNT(*),COALESCE(SUM(charged_micro),0),(SELECT COUNT(*) FROM quota_reservations WHERE state=0) FROM usage_logs").Scan(&logs, &sum, &holds)
	if err != nil {
		t.Fatal(err)
	}
	bal, err := e.st.GetAccountBalance(ctx, e.accountID)
	if err != nil {
		t.Fatal(err)
	}
	rows, total, err := e.st.ListAccountLedger(ctx, e.accountID, 1, 200)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("logs=%d charged=%d balance=%d ledger entries including topup=%d holds=%d", logs, sum, bal, total, holds)
	if logs != int64(n) || sum != want || bal != initial-want || holds != 0 || total != int64(len(rows)) {
		t.Fatal("accounting mismatch")
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if r.Reason == store.LedgerReasonUsage {
			if seen[r.RefRequestID] {
				t.Fatal("duplicate debit")
			}
			seen[r.RefRequestID] = true
			var charge int64
			if err := e.st.DB().QueryRow("SELECT charged_micro FROM usage_logs WHERE request_id=?", r.RefRequestID).Scan(&charge); err != nil || charge != -r.DeltaMicro {
				t.Fatalf("ledger mismatch %v", err)
			}
		}
		bal -= r.DeltaMicro
	}
	if bal != 0 {
		t.Fatal("ledger does not reconcile")
	}
}

func TestWalletBurst(t *testing.T) {
	for _, initial := range []int64{3000, 500000} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			e := newTestEnv(t)
			e.makeKeyPrepaid(t, initial)
			e.up.delayMs = 150
			const n = 100
			start := make(chan struct{})
			results := make(chan int, n)
			for i := 0; i < n; i++ {
				go func() {
					status := 0
					defer func() { results <- status }()
					<-start
					resp, _ := e.post("/v1/chat/completions", map[string]any{"model": "my-gpt-4o", "messages": []any{map[string]string{"role": "user", "content": "hi"}}})
					status = resp.StatusCode
				}()
			}
			close(start)
			codes := map[int]int{}
			for i := 0; i < n; i++ {
				codes[<-results]++
			}
			t.Log(codes)
			if codes[200]+codes[402] != n || codes[200] == 0 || int(e.up.callCount.Load()) != codes[200] || (initial == 3000 && codes[402] == 0) || (initial == 500000 && codes[200] != n) {
				t.Error("unexpected admissions")
			}
			want := int64(codes[200]) * 104
			if want > initial {
				t.Error("overspent")
			}
			checkCharges(t, e, initial, n, want)
		})
	}
}

func TestWalletFailover(t *testing.T) {
	e := newTestEnv(t)
	e.makeKeyPrepaid(t, 100000)
	up := newFakeUpstream(t)
	e.addOpenAISite(t, up, 1)
	e.up.failStatus = 500
	resp, _ := e.post("/v1/chat/completions", map[string]any{"model": "my-gpt-4o", "messages": []any{map[string]string{"role": "user", "content": "hi"}}})
	if resp.StatusCode != 200 || e.up.callCount.Load() != 1 || up.callCount.Load() != 1 {
		t.Fatal("expected two attempts")
	}
	e.waitLogs(1)
	checkCharges(t, e, 100000, 1, 104)
}

func interruptStream(t *testing.T, crash bool) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hello\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer up.Close()
	e := newTestEnvBase(t, up.URL+"/v1", "upstream-gpt-4o", domain.ProtocolOpenAI)
	e.makeKeyPrepaid(t, 100000)
	req, err := http.NewRequest("POST", e.httpServer.URL+"/v1/chat/completions", strings.NewReader(`{"model":"my-gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.keySecret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || !strings.Contains(line, "Hello") {
		t.Fatalf("%s %v", line, err)
	}
	if crash {
		os.Exit(71)
	}
	resp.Body.Close()
	log := e.waitLogs(1)[0]
	t.Logf("estimated=%v charge=%d", log.UsageEstimated, log.ChargedMicro)
	if log.ChargedMicro <= 0 {
		t.Error("delivered output was not charged")
	}
	checkCharges(t, e, 100000, 1, log.ChargedMicro)
}

func TestWalletDisconnect(t *testing.T) { interruptStream(t, false) }

func TestWalletCrashRecovery(t *testing.T) {
	dsn := testDSN(t)
	assertTestDatabase(t, dsn)
	if os.Getenv("RELAY_TEST_CRASH_CHILD") == "1" {
		interruptStream(t, true)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWalletCrashRecovery$")
	cmd.Env = append(os.Environ(), "RELAY_TEST_CRASH_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 71 {
		t.Fatalf("%v %s", err, out)
	}
	st, err := store.Open(ctx, dsn, 5, 2, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var id int64
	if err := st.DB().QueryRow("SELECT id FROM accounts").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec("UPDATE quota_reservations SET expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE state=0"); err != nil {
		t.Fatal(err)
	}
	released, err := st.ReleaseStaleReservations(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if released != 0 {
		t.Fatalf("released protected holds: %d", released)
	}
	if items, err := st.DueSettleRetries(ctx, time.Now(), 10); err != nil || len(items) != 0 {
		t.Fatalf("premature recovery: %v %v", items, err)
	}
	items, err := st.DueSettleRetries(ctx, time.Now().Add(time.Hour), 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("missing recovery: count=%d err=%v", len(items), err)
	}
	var req store.SettleRequest
	if err := json.Unmarshal(items[0].Payload, &req); err != nil {
		t.Fatal(err)
	}
	if req.CompletionTokens == 0 || !req.UsageEstimated || req.ChargedMicro <= 0 {
		t.Fatalf("missing partial usage: %+v", req)
	}
	for i := 0; i < 2; i++ {
		if err := st.Settle(ctx, &req); err != nil {
			t.Fatal(err)
		}
	}
	checkCharges(t, &testEnv{st: st, accountID: id}, 100000, 1, req.ChargedMicro)
	bal, err := st.GetAccountBalance(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var logs, retries, holds int
	if err := st.DB().QueryRow("SELECT COUNT(*),(SELECT COUNT(*) FROM settle_retries),(SELECT COUNT(*) FROM quota_reservations WHERE state=0) FROM usage_logs").Scan(&logs, &retries, &holds); err != nil {
		t.Fatal(err)
	}
	t.Logf("after first chunk and crash: released=%d logs=%d retries=%d available=%d holds=%d", released, logs, retries, bal, holds)
	if holds != 0 || logs != 1 || retries != 0 || bal != 100000-req.ChargedMicro {
		t.Fatal("incomplete recovery")
	}
}

func TestWalletUnderestimate(t *testing.T) {
	e := newTestEnv(t)
	e.makeKeyPrepaid(t, 100)
	resp, raw := e.post("/v1/chat/completions", map[string]any{"model": "my-gpt-4o", "max_tokens": 20, "messages": []any{map[string]string{"role": "user", "content": "hi"}}})
	if resp.StatusCode != 402 || e.up.callCount.Load() != 0 {
		t.Fatalf("%d %s", resp.StatusCode, raw)
	}
	log := e.waitLogs(1)[0]
	var held int64
	if err := e.st.DB().QueryRow("SELECT COALESCE(SUM(amount_micro),0) FROM quota_reservations WHERE scope=?", domain.ScopeBalance).Scan(&held); err != nil {
		t.Fatal(err)
	}
	t.Logf("status=%d initial=100 reserved=%d actual=%d", resp.StatusCode, held, log.ChargedMicro)
	checkCharges(t, e, 100, 1, log.ChargedMicro)
	if log.ChargedMicro > 100 {
		t.Error("actual charge exceeded prepaid balance")
	}
}

func TestWalletConcurrentUnderestimate(t *testing.T) {
	e := newTestEnv(t)
	e.makeKeyPrepaid(t, 184)
	gate := make(chan struct{})
	e.up.chatGate = gate
	results := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			status := 0
			defer func() { results <- status }()
			resp, _ := e.post("/v1/chat/completions", map[string]any{"model": "my-gpt-4o", "max_tokens": 20, "messages": []any{map[string]string{"role": "user", "content": "hi"}}})
			status = resp.StatusCode
		}()
	}
	deadline := time.Now().Add(2 * time.Second)
	for e.up.callCount.Load()+int64(len(results)) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	calls := e.up.callCount.Load()
	close(gate)
	codes := []int{<-results, <-results}
	t.Logf("concurrent upstream calls=%d statuses=%v", calls, codes)
	for _, code := range codes {
		if code != 200 && code != 402 {
			t.Fatal(codes)
		}
	}
	logs := e.waitLogs(2)
	sum := logs[0].ChargedMicro + logs[1].ChargedMicro
	checkCharges(t, e, 184, 2, sum)
	if calls != 1 || codes[0] == codes[1] || sum != 104 {
		t.Fatalf("expected one paid request and one rejection: %v", codes)
	}
	if sum > 184 {
		t.Error("concurrent charges exceeded prepaid balance")
	}
}

func TestWalletSettlementShortfall(t *testing.T) {
	e := newTestEnv(t)
	e.makeKeyPrepaid(t, 184)
	ctx := context.Background()
	for _, id := range []string{"a", "b"} {
		if err := e.st.Reserve(ctx, id, nil, &store.BalanceRule{AccountID: e.accountID, Amount: 92}); err != nil {
			t.Fatal(err)
		}
	}
	paid := true
	for _, id := range []string{"a", "b"} {
		req := store.SettleRequest{RequestID: id, AccountID: e.accountID, APIKeyID: e.keyID, Prepaid: &paid, ChargedMicro: 104, CostMicro: 104}
		if err := e.st.Settle(ctx, &req); err != nil {
			t.Fatal(err)
		}
		if req.ChargedMicro != 92 {
			t.Fatalf("charged %d", req.ChargedMicro)
		}
	}
	checkCharges(t, e, 184, 2, 184)
	for _, log := range e.waitLogs(2) {
		if log.CostMicro != 104 || log.ErrorCode != "prepaid_shortfall" || !strings.Contains(log.ErrorMessage, "shortfall_micro=12") {
			t.Fatalf("missing shortfall: %+v", log)
		}
	}
}

func TestWalletCompletedStream(t *testing.T) {
	e := newTestEnv(t)
	e.makeKeyPrepaid(t, 100000)
	resp, _ := e.post("/v1/chat/completions", map[string]any{"model": "my-gpt-4o", "stream": true, "messages": []any{map[string]string{"role": "user", "content": "hi"}}})
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	log := e.waitLogs(1)[0]
	if log.UsageEstimated || log.ChargedMicro != 104 {
		t.Fatalf("final usage lost: %+v", log)
	}
	checkCharges(t, e, 100000, 1, 104)
	items, err := e.st.DueSettleRetries(context.Background(), time.Now().Add(time.Hour), 10)
	if err != nil || len(items) != 0 {
		t.Fatalf("stale checkpoint: %v %v", items, err)
	}
}
