package httpapi

import (
	"context"
	"fmt"
	"modles/internal/domain"
	"modles/internal/pricing"
	"modles/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeResults(t *testing.T) {
	for _, c := range []struct {
		path, body string
		stream, ok bool
	}{
		{"chat/completions", "data: {\"choices\":[{}]}\n\ndata: [DONE]\n", true, true},
		{"responses", "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\"}}\n", true, true},
		{"responses", "data: {\"type\":\"response.created\"}\n", true, false},
		{"messages", "data: {\"type\":\"message_start\"}\n\ndata: {\"type\":\"message_stop\"}\n", true, true},
		{"embeddings", `{"data":[{"embedding":[1]}]}`, false, true},
		{"responses", `{"error":{"message":"failed"}}`, false, false},
	} {
		if ok, _ := readProbe(strings.NewReader(c.body), c.path, c.stream); ok != c.ok {
			t.Errorf("probe %+v", c)
		}
	}
}
func TestCommerceAccountBill(t *testing.T) {
	srv, st := testHTTPAPIEnv(t, nil)
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	ctx := context.Background()
	admin := loginToken(t, ts.URL, "admin", "password12345")
	call := func(token, path string, body any) map[string]any {
		method := "GET"
		if body != nil {
			method = "POST"
		}
		status, out := apiDo(t, method, ts.URL+"/api/v1/"+path, token, body)
		if status != 200 {
			t.Fatalf("%s: %d %+v", path, status, out)
		}
		return out
	}
	a := &domain.Account{Name: "billing", Slug: "billing", Status: 1}
	if err := st.CreateAccount(ctx, a); err != nil {
		t.Fatal(err)
	}
	call(admin, "users", map[string]any{"username": "bill", "email": "bill@example.com", "password": "test-password", "role": "account", "account_id": a.ID})
	user := loginToken(t, ts.URL, "bill", "test-password")
	g := call(admin, "pricing-groups", map[string]any{"name": fmt.Sprint("group", a.ID), "action": "group", "rate_bp": 12500})
	call(admin, fmt.Sprintf("pricing-groups?account_id=%d", a.ID), map[string]any{"action": "assign", "id": g["id"]})
	if jsonInt64(call(user, "catalog", nil), "rate_bp") != 12500 {
		t.Fatal("group pricing")
	}
	id := fmt.Sprintf("billing-test-%d", a.ID)
	req := store.SettleRequest{RequestID: id, AccountID: a.ID, RequestedModel: "test", PromptTokens: 12, ChargedMicro: 15, CostMicro: 12, Snapshot: &store.PriceSnapshot{RateBP: 12500, Sale: pricing.Prices{In: 1250000}, Cost: pricing.Prices{In: 1000000, Out: 1000000}}}
	if err := st.Settle(ctx, &req); err != nil {
		t.Fatal(err)
	}
	var logID int64
	if err := st.DB().QueryRow("SELECT id FROM usage_logs WHERE request_id=?", id).Scan(&logID); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("bills/%d", logID)
	bill := call(user, path, nil)
	if bill["profit"] != nil || bill["cost"] != nil || jsonInt64(bill, "charged") != 15 || len(bill["parts"].([]any)) != 4 {
		t.Fatalf("%+v", bill)
	}
	if jsonInt64(call(admin, path, nil), "profit") != 3 {
		t.Fatal("profit")
	}
	if code, _ := apiDo(t, "GET", ts.URL+"/api/v1/profit", user, nil); code != 403 {
		t.Fatal("profit must be admin-only")
	}
}

func TestCatalogPrimaryBackup(t *testing.T) {
	primary := store.RouteTarget{SiteName: "primary", PriceInMicro: 100, PriceOutMicro: 200, ContextWindow: 32000}
	backup := primary
	backup.Backup = true
	backup.SiteName = "backup"
	backup.SupportsResponses = true
	backup.SupportsStream = true
	backup.ContextWindow = 16000
	r := &store.Route{BindingID: 7, PublicName: "gpt-6.2-sol", Targets: []store.RouteTarget{primary, backup, {Priority: -1, PriceInMicro: 1, PriceOutMicro: 1}}}
	rows := appendCatalogRoute(nil, r, 10000, false)
	if len(rows) != 1 || rows[0].Model != r.PublicName || rows[0].MaxPrice != nil || rows[0].Site != "" || rows[0].Cost != nil || rows[0].Context != 16000 || !rows[0].Stream || strings.Join(rows[0].Protocols, ",") != "Chat,Messages,Responses" {
		t.Fatalf("customer: %+v", rows)
	}
	if a := appendCatalogRoute(nil, r, 10000, true); len(a) != 2 || a[1].Cost == nil || !strings.Contains(a[1].Site, "backup") {
		t.Fatalf("management: %+v", a)
	}
	r.Targets[1].PriceInMicro = 150
	r.Targets[1].PriceOutMicro = 120
	r.Targets = append(r.Targets, store.RouteTarget{})
	r.BindingID = 8
	r.PublicName = "another"
	rows = appendCatalogRoute(rows, r, 20000, false)
	if len(rows) != 2 || rows[1].Price != (pricing.Prices{In: 200, Out: 240, CacheRead: 200, CacheWrite: 200}) || rows[1].MaxPrice == nil || *rows[1].MaxPrice != (pricing.Prices{In: 300, Out: 400, CacheRead: 300, CacheWrite: 300}) {
		t.Fatalf("range: %+v", rows)
	}
}
