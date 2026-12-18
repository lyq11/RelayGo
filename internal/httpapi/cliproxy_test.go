package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"modles/internal/auth"
	"modles/internal/config"
	"modles/internal/domain"
)

func TestCPAAccountQuotaCompatibility(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v8/management/credentials" {
			t.Errorf("unexpected fallback: %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"files":[
			{"name":"codex.json","provider":"codex","auth_index":"private","quota":{"exceeded":true,"reason":"private"}},
			{"name":"disabled.json","provider":"codex","auth_index":"private","disabled":true,"quota":true},
			{"name":"memory.json","runtime_only":true,"quota":null,"mutable":true},
			{"name":"claude.json","provider":"claude","auth_index":"private"}
		]}`)
	}))
	defer upstream.Close()
	s := &Server{cfg: &config.Config{CLIProxy: config.CLIProxyConfig{BaseURL: upstream.URL, ManagementKey: "test"}}}
	w := httptest.NewRecorder()
	s.cliProxy(w, httptest.NewRequest("GET", "/api/v1/cliproxy/accounts", nil), &domain.ConsoleUser{})
	if w.Code != 200 || strings.Contains(w.Body.String(), "private") {
		t.Fatalf("account list status %d or private data exposed", w.Code)
	}
	var out struct{ Items []map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Items) != 4 {
		t.Fatal("invalid account list", err)
	}
	for i, want := range []bool{true, false, false, true} {
		if out.Items[i]["quota"] != want {
			t.Errorf("account %d: expected quota capability %t", i, want)
		}
	}
	if out.Items[2]["mutable"] != false {
		t.Error("runtime account must remain read-only")
	}
}

func TestCPAAdminManagement(t *testing.T) {
	srv, st := testHTTPAPIEnv(t, nil)
	ctx := context.Background()
	acc := &domain.Account{Name: "demo", Slug: "demo", Status: 1}
	if err := st.CreateAccount(ctx, acc); err != nil {
		t.Fatal(err)
	}
	hash, _ := auth.HashPassword("password12345")
	if err := st.CreateUser(ctx, &domain.ConsoleUser{Username: "customer", PasswordHash: hash, Status: 1, Role: domain.RoleAccount, AccountID: &acc.ID}); err != nil {
		t.Fatal(err)
	}
	var legacy, deny, redirect atomic.Bool
	var deleted, changed, callbacks, calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer demo-management" {
			t.Error("wrong management authorization")
		}
		if deny.Load() {
			http.Error(w, "demo-management", 403)
			return
		}
		if redirect.Load() {
			http.Redirect(w, r, "/never", 302)
			return
		}
		path := r.URL.Path
		if legacy.Load() && strings.HasPrefix(path, "/v8/") {
			w.WriteHeader(404)
			return
		}
		switch path {
		case "/v8/management/credentials", "/v0/management/auth-files":
			if r.Method == "DELETE" {
				if r.URL.Query().Get("name") != "a&all=true.json" || r.URL.Query().Has("all") {
					t.Error("unsafe delete query")
				}
				deleted.Add(1)
				break
			}
			fmt.Fprint(w, `{"files":[{"name":"a&all=true.json","source":"file","provider":"codex","auth_index":"hidden-index","id_token":{"chatgpt_account_id":"hidden-account"},"access_token":"hidden","path":"hidden"},{"name":"virtual.json","runtime_only":true}]}`)
			return
		case "/v8/management/requests/api-call", "/v0/management/api-call":
			var query map[string]any
			if json.NewDecoder(r.Body).Decode(&query) != nil || query["url"] != quotaURLs["codex"] || query["auth_index"] != "hidden-index" || qMap(query["header"])["Chatgpt-Account-Id"] != "hidden-account" || qMap(query["header"])["Authorization"] != "Bearer $TOKEN$" {
				t.Error("wrong quota request")
			}
			writeOK(w, map[string]any{"status_code": 200, "body": `{"hidden":"hidden","rate_limit":{"primary_window":{"used_percent":17,"limit_window_seconds":18000,"reset_after_seconds":60}}}`})
			return
		case "/v8/management/credentials/status", "/v0/management/auth-files/status":
			var in cpaInput
			if r.Method != "PATCH" || json.NewDecoder(r.Body).Decode(&in) != nil || in.Disabled == nil || !*in.Disabled || in.Name != "a&all=true.json" {
				t.Error("wrong disable")
			}
			changed.Add(1)
		case "/v8/management/oauth/auth-url", "/v0/management/anthropic-auth-url":
			if r.URL.Query().Get("is_webui") != "true" || (!legacy.Load() && r.URL.Query().Get("provider") != "claude") {
				t.Error("invalid OAuth query")
			}
			fmt.Fprint(w, `{"status":"ok","url":"https://example.invalid/login","state":"abc-123","other":"hidden"}`)
			return
		case "/v8/management/oauth/status", "/v0/management/get-auth-status":
			if r.URL.Query().Get("state") != "abc-123" {
				t.Error("state mismatch")
			}
			fmt.Fprint(w, `{"status":"wait"}`)
			return
		case "/v8/management/oauth/callback", "/v0/management/oauth-callback":
			var input map[string]string
			if json.NewDecoder(r.Body).Decode(&input) != nil || input["provider"] != "claude" || input["code"] != "test+code" || input["state"] != "abc-123" {
				t.Error("invalid callback")
			}
			callbacks.Add(1)
		case "/v8/management/oauth/session":
			if r.Method != "DELETE" {
				t.Error("wrong cancel method")
			}
			fmt.Fprint(w, `{"status":"ok","cancelled":true}`)
			return
		default:
			t.Errorf("unexpected path %s", path)
		}
		fmt.Fprint(w, `{"status":"ok"}`)
	}))
	defer mock.Close()
	srv.cfg.CLIProxy.BaseURL = mock.URL
	srv.cfg.CLIProxy.ManagementKey = "demo-management"
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	admin := loginToken(t, ts.URL, "admin", "password12345")
	customer := loginToken(t, ts.URL, "customer", "password12345")
	base := ts.URL + "/api/v1/cliproxy/"
	if code, _ := apiDo(t, "GET", base+"accounts", customer, nil); code != 403 {
		t.Fatal(code)
	}
	if code, _ := apiDo(t, "POST", base+"delete", customer, map[string]string{"name": "a&all=true.json"}); code != 403 || calls.Load() != 0 {
		t.Fatal(code)
	}
	do := func(action string, body any, want int) map[string]any {
		t.Helper()
		method := "POST"
		if action == "accounts" {
			method = "GET"
		}
		code, res := apiDo(t, method, base+action, admin, body)
		if code != want || strings.Contains(fmt.Sprint(res), "hidden") || strings.Contains(fmt.Sprint(res), "demo-management") {
			t.Fatalf("%s status %d or secret leaked", action, code)
		}
		return res
	}
	for _, version := range []string{"v8", "v0"} {
		legacy.Store(version == "v0")
		if do("accounts", nil, 200)["version"] != version {
			t.Fatal("wrong version")
		}
		do("delete", map[string]string{"name": "virtual.json"}, 400)
		quota := do("quota", map[string]string{"name": "a&all=true.json", "url": "https://example.invalid", "auth_index": "spoof"}, 200)
		if qMap(qList(quota["windows"])[0])["remaining"] != float64(83) {
			t.Fatal("wrong remaining quota")
		}
		do("quota", map[string]string{"name": "missing.json"}, 400)
		do("delete", map[string]string{"name": "../secret.json"}, 400)
		do("delete", map[string]string{"name": "a&all=true.json"}, 200)
		do("status", map[string]any{"name": "a&all=true.json", "disabled": true}, 200)
		do("start", map[string]string{"provider": "unsupported"}, 400)
		sess := do("start", map[string]string{"provider": "claude"}, 200)["session"].(string)
		do("poll", map[string]string{"session": "fake"}, 400)
		if do("poll", map[string]string{"session": sess}, 200)["status"] != "wait" {
			t.Fatal("not waiting")
		}
		do("callback", map[string]string{"session": sess, "callback": "http://localhost/?code=123&state=other"}, 400)
		do("callback", map[string]string{"session": sess, "callback": "http://localhost/?code=test%2Bcode&state=abc-123"}, 200)
		if !legacy.Load() {
			do("cancel", map[string]string{"session": sess}, 200)
		}
	}
	if deleted.Load() != 2 || changed.Load() != 2 || callbacks.Load() != 2 {
		t.Fatal("unexpected write count")
	}
	deny.Store(true)
	before := calls.Load()
	do("accounts", nil, 502)
	deny.Store(false)
	redirect.Store(true)
	do("accounts", nil, 502)
	if calls.Load() != before+2 {
		t.Fatal("unexpected redirect or retry")
	}
}

func TestCPAQuotaWindows(t *testing.T) {
	for _, tc := range []struct {
		provider, raw string
		want          float64
	}{
		{"codex", `{"rate_limit":{"secondary_window":{"used_percent":0}}}`, 100},
		{"claude", `{"five_hour":{"utilization":null},"seven_day":{"utilization":"100","resets_at":"2026-12-19T09:30:00Z"}}`, 0},
		{"antigravity", `{"groups":[{"buckets":[{"remainingFraction":0.25}]}]}`, 25},
		{"gemini-cli", `{"buckets":[{"remainingFraction":0.5}]}`, 50},
		{"kimi", `{"usage":{"used":"10","limit":"100"}}`, 90},
		{"xai", `{"config":{"creditUsagePercent":35}}`, 65},
	} {
		var m map[string]any
		if err := json.Unmarshal([]byte(tc.raw), &m); err != nil {
			t.Fatal(err)
		}
		q := parseCPAQuota(tc.provider, m, time.Now())
		if len(q.Windows) != 1 || q.Windows[0].Remaining != tc.want || (tc.provider == "claude" && q.Windows[0].Reset == 0) {
			t.Fatalf("%s: %+v", tc.provider, q)
		}
		if len(parseCPAQuota(tc.provider, nil, time.Now()).Windows) != 0 {
			t.Fatal("missing data treated as available")
		}
	}
}
