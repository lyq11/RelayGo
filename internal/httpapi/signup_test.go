package httpapi

import (
	"context"
	"modles/internal/domain"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEmailRegistration(t *testing.T) {
	srv, st := testHTTPAPIEnv(t, nil)
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	req := map[string]string{"username": "newbuyer", "password": "signup-password"}
	signup := func(want int) {
		t.Helper()
		code, res := apiDo(t, "POST", ts.URL+"/api/v1/auth/register", "", req)
		if code != want {
			t.Fatalf("expected %d got %d %v", want, code, res)
		}
	}
	signup(403)
	srv.cfg.Server.AllowRegistration = true
	signup(400)
	req["email"] = "bad@example"
	signup(400)
	req["email"] = " Buyer@Example.com "
	signup(200)
	req["username"] = "another"
	req["email"] = "buyer@example.com"
	signup(409)
	ctx := context.Background()
	u, err := st.GetUserByUsername(ctx, "newbuyer")
	if err != nil || u.Email != "buyer@example.com" || u.Role != domain.RoleAccount || u.AccountID == nil {
		t.Fatal("user", err)
	}
	a, err := st.GetAccount(ctx, *u.AccountID)
	if err != nil || !a.Prepaid {
		t.Fatal("prepaid", err)
	}
	var count int
	if err = st.DB().QueryRow("SELECT COUNT(*) FROM accounts").Scan(&count); err != nil || count != 1 {
		t.Fatal("orphan account", count, err)
	}
	loginToken(t, ts.URL, "newbuyer", "signup-password")
	admin := loginToken(t, ts.URL, "admin", "password12345")
	if code, _ := apiDo(t, "POST", ts.URL+"/api/v1/users", admin, map[string]any{"username": "other", "password": "signup-password", "account_id": a.ID}); code != 400 {
		t.Fatal(code)
	}
}
