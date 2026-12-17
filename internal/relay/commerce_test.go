package relay

import (
	"context"
	"modles/internal/pricing"
	"modles/internal/store"
	"strings"
	"testing"
	"time"
)

func TestTimedSaleSnapshot(t *testing.T) {
	e := newTestEnv(t)
	e.makeKeyPrepaid(t, 100000)
	ctx := context.Background()
	p := pricing.Prices{In: 500000, Out: 1000000, CacheRead: 50000, CacheWrite: 625000}
	w := []store.PriceWindow{{Start: "23:00", End: "07:00", Price: p}, {Start: "07:00", End: "23:00", Price: p}}
	if err := e.st.SetPriceWindows(ctx, e.bindingID, w); err != nil {
		t.Fatal(err)
	}
	resp, raw := e.post("/v1/responses", map[string]any{"model": "my-gpt-4o", "input": "hello", "stream": true})
	if resp.StatusCode != 200 {
		t.Fatal(string(raw))
	}
	l := e.waitLogs(1)[0]
	if l.CostMicro != 104 || l.ChargedMicro != 52 {
		t.Fatal(l)
	}
	checkCharges(t, e, 100000, 1, 52)
	if err := e.st.SetPriceWindows(ctx, e.bindingID, nil); err != nil {
		t.Fatal(err)
	}
	snap, err := e.st.Snapshot(ctx, l.RequestID)
	if err != nil || snap == nil || snap.Sale != p || snap.Period == "" {
		t.Fatalf("%+v %v", snap, err)
	}
}

func TestCommercePriceGate(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	m, err := e.st.GetSiteModel(ctx, e.siteModelID)
	if err != nil {
		t.Fatal(err)
	}
	m.PriceInMicro = 0
	m.PriceOutMicro = 0
	if err = e.st.UpdateSiteModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{"model": "my-gpt-4o", "input": "hello"}
	resp, raw := e.post("/v1/responses", payload)
	if resp.StatusCode != 503 || !strings.Contains(string(raw), "price_not_configured") || e.up.callCount.Load() != 0 {
		t.Fatalf("unexpected admission %d %s", resp.StatusCode, raw)
	}
	if _, err = e.st.DB().Exec("INSERT INTO free_bindings VALUES(?)", e.bindingID); err != nil {
		t.Fatal(err)
	}
	e.srv.routes = newRouteCache(2 * time.Second)
	resp, raw = e.post("/v1/responses", payload)
	if resp.StatusCode != 200 || e.up.callCount.Load() != 1 {
		t.Fatalf("free %d %s", resp.StatusCode, raw)
	}
	logs := e.waitLogs(2)
	for _, l := range logs {
		if l.ChargedMicro != 0 {
			t.Fatal("unexpected charge")
		}
	}
}
func TestGroupQuoteSnapshotAndProfit(t *testing.T) {
	e := newTestEnv(t)
	e.makeKeyPrepaid(t, 100000)
	ctx := context.Background()
	db := e.st.DB()
	if _, err := db.Exec("INSERT INTO pricing_groups(id,name,rate_bp) VALUES(1,'VIP',15000)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO account_pricing VALUES(?,1)", e.accountID); err != nil {
		t.Fatal(err)
	}
	resp, raw := e.post("/v1/responses", map[string]any{"model": "my-gpt-4o", "input": "hello", "stream": true})
	if resp.StatusCode != 200 {
		t.Fatal(string(raw))
	}
	l := e.waitLogs(1)[0]
	if l.CostMicro != 104 || l.ChargedMicro != 156 {
		t.Fatalf("%+v", l)
	}
	checkCharges(t, e, 100000, 1, 156)
	if _, err := db.Exec("UPDATE pricing_groups SET rate_bp=9000 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	snap, err := e.st.Snapshot(ctx, l.RequestID)
	if err != nil || snap == nil || snap.RateBP != 15000 || snap.Sale.Out != 3000000 {
		t.Fatalf("snapshot %+v %v", snap, err)
	}
	rows, err := e.st.Profit(ctx, store.LogFilter{AccountID: e.accountID})
	if err != nil || len(rows) != 1 || rows[0].Revenue-rows[0].Cost != 52 || rows[0].Unknown != 0 {
		t.Fatalf("%+v %v", rows, err)
	}
}
