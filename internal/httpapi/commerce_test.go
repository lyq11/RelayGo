package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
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
	t.Run("announcement acknowledgements are per user and revision", func(t *testing.T) {
		path := ts.URL + "/api/v1/announcement"
		set := func(token string, publish bool, want int) {
			t.Helper()
			code, out := apiDo(t, "PUT", path, token, map[string]any{"title": "通知", "body": "测试内容", "published": publish})
			if code != want {
				t.Fatalf("announcement %d %+v", code, out)
			}
		}
		set(user, true, 403)
		set(admin, true, 200)
		first := call(user, "announcement", nil)
		if first["read"] != false || first["body"] != "测试内容" {
			t.Fatal(first)
		}
		ack := map[string]any{"revision": first["revision"]}
		for range 2 {
			if call(user, "announcement/read", ack)["read"] != true {
				t.Fatal("ack failed")
			}
		}
		if call(admin, "announcement", nil)["read"] != false || call(user, "announcement", nil)["read"] != true {
			t.Fatal("wrong user")
		}
		set(admin, true, 200)
		next := call(user, "announcement/read", ack)
		if next["read"] != false || next["revision"] == first["revision"] {
			t.Fatal("stale ack", next)
		}
		ack["revision"] = next["revision"]
		if call(user, "announcement/read", ack)["read"] != true {
			t.Fatal("ack new revision")
		}
		set(admin, false, 200)
		if call(user, "announcement", nil)["body"] != "" {
			t.Fatal("withdrawn announcement leaked")
		}
	})
	g := call(admin, "pricing-groups", map[string]any{"name": fmt.Sprint("group", a.ID), "action": "group", "rate_bp": 12500})
	call(admin, fmt.Sprintf("pricing-groups?account_id=%d", a.ID), map[string]any{"action": "assign", "id": g["id"]})
	if jsonInt64(call(user, "catalog", nil), "rate_bp") != 12500 {
		t.Fatal("group pricing")
	}
	t.Run("reference prices do not change effective prices", func(t *testing.T) {
		b := &domain.Binding{PublicName: fmt.Sprintf("ref-%d", a.ID), Category: "编程", Enabled: true}
		if err := st.CreateBinding(ctx, b); err != nil {
			t.Fatal(err)
		}
		defer st.DeleteBinding(ctx, b.ID)
		site := &domain.Site{Name: b.PublicName, BaseURL: "https://example.org/v1", Enabled: true}
		if err := st.CreateSite(ctx, site); err != nil {
			t.Fatal(err)
		}
		defer st.DeleteSite(ctx, site.ID)
		m := &domain.SiteModel{SiteID: site.ID, UpstreamName: "private", Enabled: true, PriceInMicro: 80000, PriceOutMicro: 160000}
		if err := st.CreateSiteModel(ctx, m); err != nil {
			t.Fatal(err)
		}
		defer st.DeleteSiteModel(ctx, m.ID)
		target := &domain.BindingTarget{BindingID: b.ID, SiteModelID: m.ID, Enabled: true, Weight: 1}
		if err := st.CreateBindingTarget(ctx, target); err != nil {
			t.Fatal(err)
		}
		defer st.DeleteBindingTarget(ctx, b.ID, target.ID)
		row := store.ReferencePrice{ID: b.ID, Model: b.PublicName, Price: &pricing.Prices{In: 500000, Out: 1000000}}
		body := map[string]any{"items": []store.ReferencePrice{row}}
		path := ts.URL + "/api/v1/reference-prices"
		if code, _ := apiDo(t, "POST", path, user, body); code != 403 {
			t.Fatal("non-admin changed reference prices")
		}
		call(admin, "reference-prices", body)
		wrong := row
		wrong.ID++
		row.Price = &pricing.Prices{In: 1}
		if code, _ := apiDo(t, "POST", path, admin, map[string]any{"items": []store.ReferencePrice{row, wrong}}); code == 200 {
			t.Fatal("accepted stale model")
		}
		get := func() map[string]any {
			for _, item := range call(user, "catalog", nil)["items"].([]any) {
				v := item.(map[string]any)
				if v["model"] == b.PublicName {
					return v
				}
			}
			t.Fatal("model missing")
			return nil
		}
		item := get()
		if item["category"] != "编程" {
			t.Fatal(item)
		}
		bindURL := fmt.Sprintf("%s/api/v1/bindings/%d", ts.URL, b.ID)
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 64, 64))); err != nil {
			t.Fatal(err)
		}
		logo := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
		if status, _ := apiDo(t, "PUT", bindURL, admin, map[string]any{"logo": logo}); status != 200 || get()["logo"] != logo {
			t.Fatal("logo was not saved")
		}
		if status, _ := apiDo(t, "PUT", bindURL, admin, map[string]any{"logo": "https://example.com/logo"}); status != 400 {
			t.Fatal("accepted external resource")
		}
		for _, c := range []struct {
			body   map[string]any
			want   string
			status int
		}{
			{map[string]any{"category": "  推理 "}, "推理", 200},
			{map[string]any{"enabled": true}, "推理", 200},
			{map[string]any{"category": "全部"}, "推理", 400},
			{map[string]any{"category": ""}, "", 200},
		} {
			code, _ := apiDo(t, "PUT", bindURL, admin, c.body)
			got, _ := get()["category"].(string)
			if code != c.status || got != c.want {
				t.Fatalf("category %q HTTP %d", got, code)
			}
		}
		if jsonInt64(item["reference_price"].(map[string]any), "In") != 500000 || jsonInt64(item["price"].(map[string]any), "In") != 100000 || item["cost"] != nil {
			t.Fatalf("incorrect prices: %+v", item)
		}
		if get()["logo"] != logo {
			t.Fatal("category edit cleared logo")
		}
		if status, _ := apiDo(t, "PUT", bindURL, admin, map[string]any{"logo": ""}); status != 200 || get()["logo"] != nil {
			t.Fatal("logo was not cleared")
		}
		row.Price = &pricing.Prices{}
		call(admin, "reference-prices", map[string]any{"items": []store.ReferencePrice{row}})
		if get()["reference_price"] != nil {
			t.Fatal("reference not cleared")
		}
		winURL := fmt.Sprintf("%s/api/v1/bindings/%d/price-windows", ts.URL, b.ID)
		price := pricing.Prices{In: 40000, Out: 80000, CacheRead: 10000, CacheWrite: 50000}
		windows := []store.PriceWindow{{Start: "00:00", End: "12:00", Price: price}, {Start: "12:00", End: "00:00", Price: price}}
		put := func(token string, periods []store.PriceWindow, want int) {
			t.Helper()
			if code, out := apiDo(t, "PUT", winURL, token, map[string]any{"windows": periods}); code != want {
				t.Fatalf("windows: %d %+v", code, out)
			}
		}
		put(user, windows, 403)
		put(admin, windows, 200)
		put(admin, []store.PriceWindow{windows[0], windows[0]}, 400)
		item = get()
		if len(item["windows"].([]any)) != 2 || jsonInt64(item["price"].(map[string]any), "In") != 50000 || jsonInt64(item["regular_price"].(map[string]any), "In") != 100000 {
			t.Fatal(item)
		}
		put(admin, []store.PriceWindow{}, 200)
		if get()["windows"] != nil {
			t.Fatal("windows not removed")
		}
	})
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
