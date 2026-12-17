package store

import (
	"modles/internal/pricing"
	"testing"
	"time"
)

func TestPriceWindowBoundary(t *testing.T) {
	p := pricing.Prices{In: 100, Out: 250, CacheRead: 30, CacheWrite: 110}
	r := Route{Windows: []PriceWindow{{Start: "23:00", End: "07:00", Price: p}}}
	target := &RouteTarget{PriceInMicro: 300, PriceOutMicro: 400}
	at := func(h, m int) *Route { return r.At(time.Date(2026, 12, 1, h, m, 0, 0, time.UTC)) }
	frozen := at(15, 0)
	if frozen.Quote(target, 12500).Sale != r.Windows[0].ForAccount(12500).Price || at(22, 59).Period == "" || at(23, 0).Period != "" || at(14, 59).Period != "" {
		t.Fatal("UTC+8 boundary mismatch")
	}
	if frozen.Quote(target, 10000).Sale != p || r.PriceInMicro != nil || r.Period != "" {
		t.Fatal("changed cached price")
	}
	r.Free = true
	if !at(16, 0).Quote(target, 10000).Free || at(16, 0).Period != "" {
		t.Fatal("free model repriced")
	}
	for _, w := range []PriceWindow{{"06:59", "08:00", p}, {"09:00", "09:00", p}, {"24:00", "10:00", p}, {"10:00", "11:00", pricing.Prices{}}} {
		if ValidateWindows(append(r.Windows, w)) == nil {
			t.Fatal(w)
		}
	}
	if err := ValidateWindows(append(r.Windows, PriceWindow{"07:00", "23:00", p})); err != nil {
		t.Fatal(err)
	}
}
