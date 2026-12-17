package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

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
