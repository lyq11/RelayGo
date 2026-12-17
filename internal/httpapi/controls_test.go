package httpapi

import (
	"context"
	"fmt"
	"modles/internal/auth"
	"modles/internal/domain"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestControlBoundaries(t *testing.T) {
	srv, st := testHTTPAPIEnv(t, nil)
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	ctx := context.Background()
	hash, err := auth.HashPassword("original-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = st.RegisterCustomer(ctx, "customer", "user@example.com", hash); err != nil {
		t.Fatal(err)
	}
	buyer := loginToken(t, ts.URL, "customer", "original-password")
	admin := loginToken(t, ts.URL, "admin", "password12345")
	check := func(token, method, path string, req any, want int) map[string]any {
		t.Helper()
		code, out := apiDo(t, method, ts.URL+"/api/v1/"+path, token, req)
		if code != want {
			t.Fatalf("%s %s want %d got %d", method, path, want, code)
		}
		return out
	}
	check(buyer, "POST", "keys", map[string]any{"name": "first", "rpm_limit": 5}, 403)
	data := check(buyer, "POST", "keys", map[string]any{"name": "first"}, 200)["data"].(map[string]any)
	key := fmt.Sprintf("keys/%d", jsonInt64(data, "id"))
	account := fmt.Sprintf("accounts/%d", jsonInt64(data, "account_id"))
	check(buyer, "PUT", account, map[string]any{"policy": domain.AccessPolicy{}}, 403)
	check(admin, "PUT", account, map[string]any{"policy": domain.AccessPolicy{Restricted: true, RPM: 3, TPM: 500}}, 200)
	check(admin, "PUT", key, map[string]any{"enabled": false, "rpm_limit": 2}, 200)
	for _, payload := range []map[string]any{{"enabled": true}, {"rpm_limit": 0}, {"tpm_limit": 0}, {"allowed_all_bindings": true}, {"binding_ids": []int{1}}, {"expires_at": "2030-01-01T00:00:00Z"}} {
		check(buyer, "PUT", key, payload, 403)
	}
	check(buyer, "POST", "keys", map[string]any{"name": "replacement"}, 403)
	check(buyer, "DELETE", key, nil, 403)
	check(buyer, "PUT", key, map[string]any{"name": "renamed"}, 200)
	k, err := st.GetKey(ctx, jsonInt64(data, "id"))
	if err != nil || k.Enabled || k.RPMLimit != 2 {
		t.Fatal(err)
	}
	check(buyer, "POST", "auth/password", map[string]string{"old_password": "original-password", "new_password": "changed-password"}, 200)
	check(buyer, "GET", "auth/me", nil, 401)
	buyer = loginToken(t, ts.URL, "customer", "changed-password")
	me := check(buyer, "GET", "auth/me", nil, 200)["user"].(map[string]any)
	check(admin, "PUT", fmt.Sprintf("users/%d", jsonInt64(me, "id")), map[string]string{"password": "reset-password"}, 200)
	check(buyer, "GET", "auth/me", nil, 401)
}
