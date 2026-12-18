package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"modles/internal/pricing"
)

type PriceWindow struct {
	Start string         `json:"start"`
	End   string         `json:"end"`
	Price pricing.Prices `json:"price"`
}

var beijing = time.FixedZone("UTC+8", 8*60*60)

func (w PriceWindow) ForAccount(bp int) PriceWindow {
	if bp <= 0 {
		bp = StandardRate
	}
	p := w.Price
	w.Price = pricing.Prices{In: scaleUnit(p.In, bp), Out: scaleUnit(p.Out, bp), CacheRead: scaleUnit(p.CacheRead, bp), CacheWrite: scaleUnit(p.CacheWrite, bp)}
	return w
}

func (w PriceWindow) Contains(hm string) bool {
	if w.Start < w.End {
		return hm >= w.Start && hm < w.End
	}
	return hm >= w.Start || hm < w.End
}

func ValidateWindows(windows []PriceWindow) error {
	if len(windows) > 1440 {
		return fmt.Errorf("每天最多设置 1440 个时段")
	}
	var used [1440]bool
	for i, w := range windows {
		a, errA := time.Parse("15:04", w.Start)
		b, errB := time.Parse("15:04", w.End)
		if errA != nil || errB != nil || len(w.Start) != 5 || len(w.End) != 5 || w.Start == w.End {
			return fmt.Errorf("第 %d 段请填写不同的起止时间，格式为 HH:mm", i+1)
		}
		p := w.Price
		if min(p.In, p.Out, p.CacheRead, p.CacheWrite) <= 0 || max(p.In, p.Out, p.CacheRead, p.CacheWrite) > 9007199254740991 {
			return fmt.Errorf("第 %d 段须填写四个有效的正数售价", i+1)
		}
		for m := a.Hour()*60 + a.Minute(); m != b.Hour()*60+b.Minute(); m = (m + 1) % 1440 {
			if used[m] {
				return fmt.Errorf("第 %d 段与其他时段重叠", i+1)
			}
			used[m] = true
		}
	}
	return nil
}

func (s *Store) SetPriceWindows(ctx context.Context, id int64, windows []PriceWindow) error {
	if err := ValidateWindows(windows); err != nil {
		return err
	}
	if len(windows) == 0 {
		_, err := s.db.ExecContext(ctx, "DELETE FROM binding_price_windows WHERE binding_id=?", id)
		return err
	}
	data, err := json.Marshal(windows)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO binding_price_windows(binding_id,windows_json) VALUES(?,?) ON DUPLICATE KEY UPDATE windows_json=?`, id, data, data)
	return err
}

// Cached routes are shared. Freeze only the request's private copy at admission.
func (r *Route) At(at time.Time) *Route {
	if r.Free || len(r.Windows) == 0 {
		return r
	}
	hm := at.In(beijing).Format("15:04")
	for _, w := range r.Windows {
		if w.Contains(hm) {
			active := *r
			active.PriceInMicro, active.PriceOutMicro = &w.Price.In, &w.Price.Out
			active.PriceCacheRead, active.PriceCacheWrite = &w.Price.CacheRead, &w.Price.CacheWrite
			active.Period = w.Start + "–" + w.End
			return &active
		}
	}
	return r
}
