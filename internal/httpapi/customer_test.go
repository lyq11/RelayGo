package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"modles/internal/auth"
	"modles/internal/domain"
	"modles/internal/store"
)

func TestCustomerSelfService(t *testing.T) {
	srv, st := testHTTPAPIEnv(t, nil)
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	ctx := context.Background()
	hash, err := auth.HashPassword("portal-test-password")
	if err != nil {
		t.Fatal(err)
	}
	var ids, keys [2]int64
	var tokens [2]string
	for i, user := range []string{"customer-a", "customer-b"} {
		account := &domain.Account{Name: user, Slug: user, Status: 1}
		if err := st.CreateAccount(ctx, account); err != nil {
			t.Fatal(err)
		}
		ids[i] = account.ID
		if err := st.CreateUser(ctx, &domain.ConsoleUser{Username: user, PasswordHash: hash, Role: domain.RoleAccount, AccountID: &ids[i], Status: 1}); err != nil {
			t.Fatal(err)
		}
		tokens[i] = loginToken(t, ts.URL, user, "portal-test-password")
		code, res := apiDo(t, "POST", ts.URL+"/api/v1/keys", tokens[i], map[string]any{"name": user, "account_id": ids[i]})
		data, _ := res["data"].(map[string]any)
		keys[i] = jsonInt64(data, "id")
		if code != 200 || keys[i] <= 0 || jsonInt64(data, "account_id") != ids[i] || res["key"] == nil {
			t.Fatalf("create %s: %d", user, code)
		}
		for j := 0; j <= i; j++ {
			req := store.SettleRequest{AccountID: ids[i], APIKeyID: keys[i], RequestID: fmt.Sprintf("portal-%d-%d", ids[i], j), Endpoint: "chat.completions", UpstreamModel: "private-upstream", RequestedModel: strings.Repeat("测", 222), ClientIP: strings.Repeat("x", 100), ErrorMessage: strings.Repeat("错", 600) + "\xff", StatusCode: 200, PromptTokens: 10, CompletionTokens: 4, ChargedMicro: 22, Now: time.Now().Add(-time.Minute)}
			if err := st.Settle(ctx, &req); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := st.CreateBudget(ctx, &domain.Budget{Scope: domain.ScopeGlobal, Period: "total", Unit: "micro", Enabled: true, LimitMicro: 500, Note: "private"}); err != nil {
		t.Fatal(err)
	}
	for i, token := range tokens {
		for path, want := range map[string]int{"budgets": 0, "logs?site_id=999": i + 1, "logs?model=private-upstream": 0, "stats/breakdown?dimension=endpoint": 1} {
			code, res := apiDo(t, "GET", ts.URL+"/api/v1/"+path, token, nil)
			field := "items"
			if strings.HasPrefix(path, "stats") {
				field = "rows"
			}
			items, ok := res[field].([]any)
			if code != 200 || !ok || len(items) != want {
				t.Fatalf("%s got %d (%d rows)", path, code, len(items))
			}
		}
		for _, path := range []string{"keys", "logs", "stats/overview"} {
			url := fmt.Sprintf("%s/api/v1/%s?account_id=%d", ts.URL, path, ids[i])
			code, res := apiDo(t, "GET", url, token, nil)
			if code != 200 {
				t.Fatalf("%s: %d", path, code)
			}
			if path == "stats/overview" {
				totals := res["totals"].(map[string]any)
				if jsonInt64(totals, "requests") != int64(i+1) || jsonInt64(totals, "total_tokens") != int64(14*(i+1)) {
					t.Fatal("incorrect account totals")
				}
				continue
			}
			rows := res["items"].([]any)
			if (path == "keys" && len(rows) != 1) || (path == "logs" && len(rows) != i+1) {
				t.Fatalf("%s count %d", path, len(rows))
			}
			for _, row := range rows {
				r := row.(map[string]any)
				if jsonInt64(r, "account_id") != ids[i] || r["key"] != nil || r["key_hash"] != nil {
					t.Fatal("unexpected account or unmasked key")
				}
			}
		}
		url := fmt.Sprintf("%s/api/v1/keys/%d", ts.URL, keys[i])
		if code, _ := apiDo(t, "POST", url+"/cc-switch", tokens[1-i], nil); code != 403 {
			t.Fatalf("cross-account switch import: %d", code)
		}
		code, issued := apiDo(t, "POST", url+"/cc-switch", token, nil)
		credential, _ := issued["credential"].(string)
		k, _, err := st.GetKeyByHash(ctx, auth.LookupAPIKeyHash(srv.pepper, credential))
		if code != 200 || err != nil || k.ID != keys[i] || credential == "" {
			t.Fatalf("wrong switch import: %d %v", code, err)
		}
		if code, _ := apiDo(t, "PUT", url, token, map[string]string{"name": "  "}); code != 400 {
			t.Fatalf("blank name: %d", code)
		}
		if _, err := st.DB().ExecContext(ctx, "UPDATE api_keys SET rpm_limit=2 WHERE id=?", keys[i]); err != nil {
			t.Fatal(err)
		}
		if code, _ := apiDo(t, "POST", ts.URL+"/api/v1/keys", token, map[string]string{"name": "new"}); code != 403 {
			t.Fatalf("restricted create: %d", code)
		}
		if code, _ := apiDo(t, "DELETE", url, token, nil); code != 403 {
			t.Fatalf("restricted delete: %d", code)
		}
		if code, _ := apiDo(t, "PUT", url, token, map[string]bool{"enabled": false}); code != 200 {
			t.Fatalf("disable: %d", code)
		}
		if code, _ := apiDo(t, "POST", url+"/cc-switch", token, nil); code != 403 {
			t.Fatalf("disabled switch import: %d", code)
		}
	}
}

func TestCustomerKeyLimitConcurrent(t *testing.T) {
	_, st := testHTTPAPIEnv(t, nil)
	ctx := context.Background()
	a := &domain.Account{Status: 1, Slug: "concurrent", Name: "concurrent"}
	if err := st.CreateAccount(ctx, a); err != nil {
		t.Fatal(err)
	}
	const attempts = store.CustomerKeyLimit + 8
	done := make(chan error, attempts)
	for i := range attempts {
		go func() {
			done <- st.CreateCustomerKey(ctx, &domain.APIKey{AccountID: a.ID, Name: "k", KeyHash: fmt.Sprintf("%064d", i+1), Enabled: true, AllowedAllBindings: true})
		}()
	}
	accepted := 0
	for range attempts {
		if err := <-done; err == nil {
			accepted++
		} else if !errors.Is(err, store.ErrKeyLimit) {
			t.Error(err)
		}
	}
	if accepted != store.CustomerKeyLimit {
		t.Fatal(accepted)
	}
	if _, err := st.DB().ExecContext(ctx, "UPDATE accounts SET status=0 WHERE id=?", a.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateCustomerKey(ctx, &domain.APIKey{AccountID: a.ID}); !errors.Is(err, store.ErrKeyManaged) {
		t.Fatal(err)
	}
}
