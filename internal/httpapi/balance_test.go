package httpapi

import (
	"context"
	"fmt"
	"modles/internal/auth"
	"modles/internal/balance"
	"modles/internal/domain"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestUpstreamWallet(t *testing.T) {
	srv, st := testHTTPAPIEnv(t, nil)
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	var mode atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/wallet" || r.Header.Get("Authorization") != "Bearer dummy" {
			w.WriteHeader(401)
			return
		}
		switch mode.Load() {
		case 0:
			fmt.Fprint(w, `{"amount":0}`)
		case 1:
			w.WriteHeader(503)
		case 2:
			fmt.Fprint(w, `{"amount":500}`)
		case 3:
			http.Redirect(w, r, "/forbidden", 302)
		}
	}))
	defer up.Close()
	ctx := context.Background()
	enc, err := auth.Encrypt(srv.aesKey, []byte("dummy"))
	if err != nil {
		t.Fatal(err)
	}
	site := domain.Site{Name: "test-balance", BaseURL: up.URL + "/v1", Enabled: true, APIKeyEnc: enc}
	if err = st.CreateSite(ctx, &site); err != nil {
		t.Fatal(err)
	}
	defer st.DeleteSite(ctx, site.ID)
	admin := loginToken(t, ts.URL, "admin", "password12345")
	path := fmt.Sprintf("%s/api/v1/sites/%d/balance", ts.URL, site.ID)
	c := balance.Config{Mode: "lua", Minutes: 5, Pause: true, Method: "GET", Path: "/wallet", Currency: "USD", Auth: "bearer", Script: `return {balance=data.amount/100,currency="USD"}`}
	config := map[string]any{"config": c}
	if code, _ := apiDo(t, "PUT", path, "", config); code != 401 {
		t.Fatal(code)
	}
	if code, x := apiDo(t, "POST", path+"/test", admin, config); code != 200 || x["is_available"] != false {
		t.Fatal(code, x)
	}
	if code, x := apiDo(t, "PUT", path, admin, config); code != 200 {
		t.Fatal(code, x)
	}
	if err = srv.pollBalance(ctx, site.ID, true); err != nil {
		t.Fatal(err)
	}
	check := func(pause, failed bool) {
		t.Helper()
		code, x := apiDo(t, "GET", ts.URL+"/api/v1/site-balances", admin, nil)
		if code != 200 {
			t.Fatal(code)
		}
		for _, row := range x["items"].([]any) {
			v := row.(map[string]any)
			if jsonInt64(v, "site_id") == site.ID {
				if v["paused"] != pause || (v["failure"] != "") != failed || v["result"] == nil {
					t.Fatal(v)
				}
				return
			}
		}
		t.Fatal("missing")
	}
	check(true, false)
	for _, n := range []int32{1, 2, 3} {
		mode.Store(n)
		if code, x := apiDo(t, "POST", path+"/refresh", admin, nil); code != 200 {
			t.Fatal(code, x)
		}
		check(n == 1, n != 2)
	}
	if code, x := apiDo(t, "GET", path+"/history", admin, nil); code != 200 || len(x["items"].([]any)) != 2 {
		t.Fatal(code, x)
	}
	c.Path = "//other.invalid/balance"
	if code, _ := apiDo(t, "PUT", path, admin, map[string]any{"config": c}); code != 400 {
		t.Fatal(code)
	}
}
