package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"modles/internal/auth"
)

func TestSwitchCredential(t *testing.T) {
	e := newTestEnv(t)
	pepper := testConfig().Security.KeySecret
	hash := auth.HashAPIKey(pepper, e.keySecret)
	token, err := auth.SwitchCredential(pepper, hash)
	if err != nil {
		t.Fatal(err)
	}
	check := func(secret string, want int) {
		t.Helper()
		req, _ := http.NewRequest("GET", e.httpServer.URL+"/v1/models", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("got %d want %d", resp.StatusCode, want)
		}
	}
	check(token, 200)
	check(e.keySecret, 200)
	bad := []byte(token)
	bad[20] ^= 1
	check(string(bad), 401)
	if _, err = e.st.DB().Exec("UPDATE api_keys SET enabled=0 WHERE id=?", e.keyID); err != nil {
		t.Fatal(err)
	}
	check(token, 403)
	check(e.keySecret, 403)
}

func TestMyBalance(t *testing.T) {
	e := newTestEnv(t)
	if _, _, err := e.st.TopUpAccount(context.Background(), e.accountID, 1250000, "", "", ""); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/v1/balance", "/user/balance"} {
		req, _ := http.NewRequest("GET", e.httpServer.URL+p, nil)
		req.Header.Set("Authorization", "Bearer "+e.keySecret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		err = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || body["balance_micro"] != float64(1250000) {
			t.Fatal(err, resp.StatusCode, body)
		}
	}
}

func TestPausedBalanceRoute(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	check := func(n int) {
		t.Helper()
		r, err := e.st.LoadRoute(ctx, "my-gpt-4o")
		if err != nil || len(r.Targets) != n {
			t.Fatal(n, err)
		}
	}
	check(1)
	if _, err := e.st.DB().Exec("INSERT INTO site_balances(site_id,config,interval_min,paused) VALUES(?,JSON_OBJECT(),5,1)", e.siteID); err != nil {
		t.Fatal(err)
	}
	check(0)
	if _, err := e.st.DB().Exec("UPDATE site_balances SET paused=0 WHERE site_id=?", e.siteID); err != nil {
		t.Fatal(err)
	}
	check(1)
}
