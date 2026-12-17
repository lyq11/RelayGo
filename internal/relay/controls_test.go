package relay

import (
	"bytes"
	"context"
	"io"
	"modles/internal/domain"
	"modles/internal/store"
	"net/http"
	"testing"
	"time"
)

func TestAccountAndKeyIntersection(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	a, err := e.st.GetAccount(ctx, e.accountID)
	if err != nil {
		t.Fatal(err)
	}
	k, err := e.st.GetKey(ctx, e.keyID)
	if err != nil {
		t.Fatal(err)
	}
	k.AllowedAllBindings = false
	if err = e.st.UpdateKey(ctx, k, []int64{e.bindingID}, true); err != nil {
		t.Fatal(err)
	}
	try := func(want int) {
		t.Helper()
		resp, b := e.post("/v1/chat/completions", map[string]any{"model": "my-gpt-4o", "messages": []any{map[string]any{"role": "user", "content": "ok"}}})
		if resp.StatusCode != want {
			t.Fatalf("want %d got %d %s", want, resp.StatusCode, b)
		}
	}
	list := func(want bool) {
		t.Helper()
		req, _ := http.NewRequest("GET", e.httpServer.URL+"/v1/models", nil)
		req.Header.Set("Authorization", "Bearer "+e.keySecret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || bytes.Contains(data, []byte("my-gpt-4o")) != want {
			t.Fatal(string(data))
		}
	}
	try(200)
	list(true)
	a.Policy = domain.AccessPolicy{Restricted: true, RPM: 1}
	if err = e.st.UpdateAccount(ctx, a); err != nil {
		t.Fatal(err)
	}
	try(403)
	list(false)
	a.Policy.BindingIDs = []int64{e.bindingID}
	if err = e.st.UpdateAccount(ctx, a); err != nil {
		t.Fatal(err)
	}
	try(200)
	secret, prefix, last4, hash, err := apiKeyForTest(e.cfg.Security.KeySecret)
	if err != nil {
		t.Fatal(err)
	}
	if err = e.st.CreateKey(ctx, &domain.APIKey{AccountID: a.ID, Name: "second", KeyPrefix: prefix, KeyLast4: last4, KeyHash: hash, Enabled: true, AllowedAllBindings: true}, nil); err != nil {
		t.Fatal(err)
	}
	e.keySecret = secret
	try(429)
}
func TestSharedAdmission(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	other, err := store.Open(ctx, testDSN(t), 8, 2, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	b := []store.Bucket{{Name: "tpm:test", Scope: "account", Capacity: 100}}
	ch := make(chan bool, 24)
	for i := 0; i < 24; i++ {
		st := []*store.Store{other, e.st}[i%2]
		go func() {
			scope, err := st.ChargeLimits(ctx, b, 20, false)
			if err != nil {
				t.Error(err)
			}
			ch <- scope == ""
		}()
	}
	wins := 0
	for i := 0; i < 24; i++ {
		if <-ch {
			wins++
		}
	}
	if wins != 5 {
		t.Fatal("admitted", wins)
	}
	if _, err = other.ChargeLimits(ctx, b, -20, true); err != nil {
		t.Fatal(err)
	}
	if blocked, err := e.st.ChargeLimits(ctx, b, 20, false); err != nil || blocked != "" {
		t.Fatal(blocked, err)
	}
	if ok, err := other.AcquireSlot(ctx, e.siteID, 1, "one", time.Minute); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := e.st.AcquireSlot(ctx, e.siteID, 1, "two", time.Minute); err != nil || ok {
		t.Fatal(ok, err)
	}
	if _, err = other.DB().Exec("UPDATE site_slots SET expires=NOW()"); err != nil {
		t.Fatal(err)
	}
	if ok, err := e.st.AcquireSlot(ctx, e.siteID, 1, "two", time.Minute); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

func TestLimitArithmetic(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	for _, unit := range []string{domain.BudgetUnitMicro, domain.BudgetUnitTokens} {
		rule := store.BudgetRule{Scope: domain.ScopeAccount, ScopeID: e.accountID, Unit: unit, PeriodKey: "*", LimitMicro: 100, Amount: 1}
		if err := e.st.Reserve(ctx, "small-"+unit, []store.BudgetRule{rule}, nil); err != nil {
			t.Fatal(err)
		}
		rule.Amount = 1<<63 - 1
		if err := e.st.Reserve(ctx, "large-"+unit, []store.BudgetRule{rule}, nil); err == nil {
			t.Fatal("overflow bypass", unit)
		}
	}
	if _, _, err := e.st.TopUpAccount(ctx, e.accountID, 100, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Reserve(ctx, "hold", nil, &store.BalanceRule{AccountID: e.accountID, Amount: 100}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.TopUpAccount(ctx, e.accountID, 1<<63-1, "", "", ""); err == nil {
		t.Fatal("missing refund headroom")
	}
}
