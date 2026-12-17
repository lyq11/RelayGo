package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Bucket struct {
	Name, Scope string
	Capacity    int
}

var exhausted = errors.New("rate bucket exhausted")

// Apply all dimensions atomically. Reconciliation may produce debt.
func (s *Store) ChargeLimits(ctx context.Context, buckets []Bucket, cost int64, reconcile bool) (string, error) {
	var blocked string
	if len(buckets) == 0 || cost == 0 {
		return "", nil
	}
	err := s.txRetry(ctx, func(tx *sql.Tx) error {
		for _, b := range buckets {
			if b.Capacity <= 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO rate_buckets(bucket,tokens,touched) VALUES(?,?,NOW(6)) ON DUPLICATE KEY UPDATE bucket=bucket`, b.Name, b.Capacity); err != nil {
				return err
			}
			var tokens float64
			var now time.Time
			err := tx.QueryRowContext(ctx, `SELECT LEAST(?,tokens+GREATEST(0,TIMESTAMPDIFF(MICROSECOND,touched,NOW(6)))*?/60000000.0),NOW(6) FROM rate_buckets WHERE bucket=? FOR UPDATE`, b.Capacity, float64(b.Capacity), b.Name).Scan(&tokens, &now)
			if err != nil {
				return err
			}
			if !reconcile && tokens < float64(cost) {
				blocked = b.Scope
				return exhausted
			}
			if _, err = tx.ExecContext(ctx, "UPDATE rate_buckets SET tokens=?, touched=? WHERE bucket=?", min(float64(b.Capacity), tokens-float64(cost)), now, b.Name); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, exhausted) {
		return blocked, nil
	}
	return "", err
}

// Serialize admissions on the site row. Crashed workers lose their slots after the request deadline.
func (s *Store) AcquireSlot(ctx context.Context, site int64, limit int, request string, ttl time.Duration) (bool, error) {
	if limit <= 0 {
		return true, nil
	}
	err := s.txRetry(ctx, func(tx *sql.Tx) error {
		var id int64
		if err := tx.QueryRowContext(ctx, "SELECT id FROM sites WHERE id=? FOR UPDATE", site).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM site_slots WHERE site_id=? AND expires<=NOW(6)", site); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_slots WHERE site_id=?", site).Scan(&n); err != nil {
			return err
		}
		if n >= limit {
			return exhausted
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO site_slots(site_id,request_id,expires) VALUES(?,?,DATE_ADD(NOW(6),INTERVAL ? MICROSECOND))", site, request, ttl.Microseconds())
		return err
	})
	if errors.Is(err, exhausted) {
		return false, nil
	}
	return err == nil, err
}
