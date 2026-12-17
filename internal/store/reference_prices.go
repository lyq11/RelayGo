package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"

	"modles/internal/pricing"
)

// Reference prices are display-only and never enter Route.Quote.
type ReferencePrice struct {
	ID    int64           `json:"id"`
	Model string          `json:"model"`
	Price *pricing.Prices `json:"price"`
}

func (s *Store) ReferencePrices(ctx context.Context) (map[int64]*pricing.Prices, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT binding_id,input_micro,output_micro,read_micro,write_micro FROM binding_reference_prices")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]*pricing.Prices)
	for rows.Next() {
		var id int64
		var p pricing.Prices
		if err := rows.Scan(&id, &p.In, &p.Out, &p.CacheRead, &p.CacheWrite); err != nil {
			return nil, err
		}
		out[id] = &p
	}
	return out, rows.Err()
}

func (s *Store) SetReferencePrices(ctx context.Context, items []ReferencePrice) error {
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, item := range items {
			var name string
			err := tx.QueryRowContext(ctx, "SELECT public_name FROM bindings WHERE id=? FOR UPDATE", item.ID).Scan(&name)
			if errors.Is(err, sql.ErrNoRows) || err == nil && name != item.Model {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			p := item.Price
			if *p == (pricing.Prices{}) {
				_, err = tx.ExecContext(ctx, "DELETE FROM binding_reference_prices WHERE binding_id=?", item.ID)
			} else {
				_, err = tx.ExecContext(ctx, `INSERT INTO binding_reference_prices(binding_id,input_micro,output_micro,read_micro,write_micro)
				VALUES(?,?,?,?,?) ON DUPLICATE KEY UPDATE input_micro=?,output_micro=?,read_micro=?,write_micro=?`,
					item.ID, p.In, p.Out, p.CacheRead, p.CacheWrite, p.In, p.Out, p.CacheRead, p.CacheWrite)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}
