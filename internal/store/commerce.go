package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"math/bits"
	"modles/internal/pricing"
)

const StandardRate = 10000

type PriceSnapshot struct {
	Period string `json:",omitempty"`
	RateBP int
	Sale   pricing.Prices
	Cost   pricing.Prices
	Free   bool
}

func (s PriceSnapshot) KnownCost() bool { return s.Cost.In > 0 && s.Cost.Out > 0 }
func (s PriceSnapshot) Ready() bool     { return s.Free || (s.Sale.In > 0 && s.Sale.Out > 0) }

func scaleUnit(n int64, bp int) int64 {
	if n <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(n), uint64(bp))
	if hi >= StandardRate {
		return math.MaxInt64
	}
	v, r := bits.Div64(hi, lo, StandardRate)
	if v >= math.MaxInt64 {
		return math.MaxInt64
	}
	if r != 0 {
		v++
	}
	return int64(v)
}

func (r *Route) Quote(t *RouteTarget, bp int) PriceSnapshot {
	if bp <= 0 {
		bp = StandardRate
	}
	cost := pricing.Prices{In: t.PriceInMicro, Out: t.PriceOutMicro, CacheRead: t.PriceCacheRead, CacheWrite: t.PriceCacheWrite}
	quote := PriceSnapshot{RateBP: bp, Cost: cost, Free: r.Free, Period: r.Period}
	if r.Free {
		return quote
	}
	unit := func(override *int64, base int64) int64 {
		if override != nil {
			base = *override
		}
		return scaleUnit(base, bp)
	}
	p := pricing.Prices{In: unit(r.PriceInMicro, cost.In), Out: unit(r.PriceOutMicro, cost.Out), CacheRead: unit(r.PriceCacheRead, cost.CacheRead), CacheWrite: unit(r.PriceCacheWrite, cost.CacheWrite)}
	if p.CacheRead == 0 {
		p.CacheRead = p.In
	}
	if p.CacheWrite == 0 {
		p.CacheWrite = p.In
	}
	quote.Sale = p
	return quote
}

type PriceGroup struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Rate int    `json:"rate_bp"`
}

func (s *Store) GroupFor(ctx context.Context, account int64) (PriceGroup, error) {
	var g PriceGroup
	err := s.db.QueryRowContext(ctx, "SELECT g.id,g.name,g.rate_bp FROM pricing_groups g JOIN account_pricing a ON a.group_id=g.id WHERE a.account_id=?", account).Scan(&g.ID, &g.Name, &g.Rate)
	if err == sql.ErrNoRows {
		return PriceGroup{Name: "标准", Rate: StandardRate}, nil
	}
	return g, err
}

func (s *Store) Snapshot(ctx context.Context, id string) (*PriceSnapshot, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT price_data FROM billing_snapshots WHERE request_id=?", id).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p PriceSnapshot
	err = json.Unmarshal(data, &p)
	return &p, err
}

type ProfitRow struct {
	Model    string `json:"model"`
	Requests int64  `json:"requests"`
	Revenue  int64  `json:"revenue"`
	Cost     int64  `json:"cost"`
	Unknown  int64  `json:"unknown"`
}

func (s *Store) Profit(ctx context.Context, f LogFilter) ([]ProfitRow, error) {
	where, args := f.where("l")
	rows, err := s.db.QueryContext(ctx, `SELECT l.requested_model,COUNT(*),SUM(l.charged_micro),SUM(l.cost_micro),
 SUM(CASE WHEN COALESCE(b.cost_known,l.cost_micro>0)=0 AND (l.total_tokens>0 OR l.charged_micro>0 OR (l.status_code BETWEEN 200 AND 299 AND l.upstream_status BETWEEN 200 AND 299)) THEN 1 ELSE 0 END)
 FROM usage_logs l LEFT JOIN billing_snapshots b ON b.request_id=l.request_id
 WHERE `+where+` GROUP BY l.requested_model ORDER BY SUM(l.charged_micro) DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProfitRow{}
	for rows.Next() {
		var r ProfitRow
		if err := rows.Scan(&r.Model, &r.Requests, &r.Revenue, &r.Cost, &r.Unknown); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
