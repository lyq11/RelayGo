package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"modles/internal/domain"
)

const bindingCols = `id, public_name, category, COALESCE(logo,''), description, strategy, price_in_micro, price_out_micro,
	price_cache_read_micro, price_cache_write_micro, rpm_limit, tpm_limit, max_output_tokens_cap,
	enabled, created_at, updated_at`

func scanBinding(sc interface{ Scan(...any) error }) (*domain.Binding, error) {
	var b domain.Binding
	var pi, po, pcr, pcw sql.NullInt64
	if err := sc.Scan(&b.ID, &b.PublicName, &b.Category, &b.Logo, &b.Description, &b.Strategy, &pi, &po, &pcr, &pcw,
		&b.RPMLimit, &b.TPMLimit, &b.MaxOutputTokensCap, &b.Enabled, &b.CreatedAt, &b.UpdatedAt); err != nil {
		return nil, err
	}
	if pi.Valid {
		v := pi.Int64
		b.PriceInMicro = &v
	}
	if po.Valid {
		v := po.Int64
		b.PriceOutMicro = &v
	}
	if pcr.Valid {
		v := pcr.Int64
		b.PriceCacheReadMicro = &v
	}
	if pcw.Valid {
		v := pcw.Int64
		b.PriceCacheWriteMicro = &v
	}
	return &b, nil
}

func (s *Store) CreateBinding(ctx context.Context, b *domain.Binding) error {
	if b.Strategy == "" {
		b.Strategy = "priority"
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO bindings (public_name, description, strategy, price_in_micro, price_out_micro,
		 price_cache_read_micro, price_cache_write_micro, rpm_limit, tpm_limit, max_output_tokens_cap, enabled, category, logo)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.PublicName, b.Description, b.Strategy, nullInt64(b.PriceInMicro), nullInt64(b.PriceOutMicro),
		nullInt64(b.PriceCacheReadMicro), nullInt64(b.PriceCacheWriteMicro), b.RPMLimit, b.TPMLimit,
		b.MaxOutputTokensCap, b2i(b.Enabled), b.Category, b.Logo)
	if err != nil {
		return err
	}
	b.ID, _ = res.LastInsertId()
	return s.db.QueryRowContext(ctx, `SELECT created_at, updated_at FROM bindings WHERE id = ?`, b.ID).Scan(&b.CreatedAt, &b.UpdatedAt)
}

func (s *Store) UpdateBinding(ctx context.Context, b *domain.Binding) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE bindings SET public_name=?, description=?, strategy=?, price_in_micro=?, price_out_micro=?,
		 price_cache_read_micro=?, price_cache_write_micro=?, rpm_limit=?, tpm_limit=?, max_output_tokens_cap=?, enabled=?, category=?,logo=?
		 WHERE id=?`,
		b.PublicName, b.Description, b.Strategy, nullInt64(b.PriceInMicro), nullInt64(b.PriceOutMicro),
		nullInt64(b.PriceCacheReadMicro), nullInt64(b.PriceCacheWriteMicro), b.RPMLimit, b.TPMLimit,
		b.MaxOutputTokensCap, b2i(b.Enabled), b.Category, b.Logo, b.ID)
	return err
}

func (s *Store) DeleteBinding(ctx context.Context, id int64) error {
	if err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM binding_targets WHERE binding_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM api_key_bindings WHERE binding_id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM bindings WHERE id = ?`, id)
		return err
	}); err != nil {
		return err
	}
	return nil
}

func (s *Store) GetBinding(ctx context.Context, id int64) (*domain.Binding, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+bindingCols+` FROM bindings WHERE id = ?`, id)
	b, err := scanBinding(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	targets, err := s.ListBindingTargets(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	b.Targets = targets
	return b, nil
}

func (s *Store) ListBindings(ctx context.Context) ([]domain.Binding, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+bindingCols+` FROM bindings ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	out := []domain.Binding{}
	for rows.Next() {
		b, err := scanBinding(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, *b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		targets, err := s.ListBindingTargets(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Targets = targets
	}
	return out, nil
}

// ============================ binding_targets ============================

const targetCols = `t.id, t.binding_id, t.site_model_id, t.priority, t.backup, t.weight, t.enabled,
	m.site_id, COALESCE(s.name,''), m.upstream_name, s.enabled, m.enabled,
	m.price_in_micro, m.price_out_micro, m.price_cache_read_micro, m.price_cache_write_micro, m.context_window`

func (s *Store) ListBindingTargets(ctx context.Context, bindingID int64) ([]domain.BindingTarget, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+targetCols+` FROM binding_targets t
		 JOIN site_models m ON m.id = t.site_model_id
		 JOIN sites s ON s.id = m.site_id
		 WHERE t.binding_id = ? ORDER BY t.backup ASC, t.priority ASC, t.id ASC`, bindingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.BindingTarget{}
	for rows.Next() {
		var t domain.BindingTarget
		if err := rows.Scan(&t.ID, &t.BindingID, &t.SiteModelID, &t.Priority, &t.Backup, &t.Weight, &t.Enabled,
			&t.SiteID, &t.SiteName, &t.UpstreamName, &t.SiteEnabled, &t.ModelEnabled,
			&t.PriceInMicro, &t.PriceOutMicro, &t.PriceCacheReadMicro, &t.PriceCacheWriteMicro, &t.ContextWindow); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) CreateBindingTarget(ctx context.Context, t *domain.BindingTarget) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO binding_targets (binding_id, site_model_id, priority, backup, weight, enabled) VALUES (?, ?, ?, ?, ?, ?)`,
		t.BindingID, t.SiteModelID, t.Priority, b2i(t.Backup), t.Weight, b2i(t.Enabled))
	if err != nil {
		return err
	}
	t.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) UpdateBindingTarget(ctx context.Context, t *domain.BindingTarget, backup *bool) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE binding_targets SET priority=?, backup=COALESCE(?, backup), weight=?, enabled=? WHERE id=? AND binding_id=?`,
		t.Priority, backup, t.Weight, b2i(t.Enabled), t.ID, t.BindingID)
	return err
}

func (s *Store) DeleteBindingTarget(ctx context.Context, bindingID, targetID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM binding_targets WHERE id=? AND binding_id=?`, targetID, bindingID)
	return err
}

// ============================ 路由视图（relay 热路径） ============================

// RouteTarget 是转发时需要的全部上游信息。
type RouteTarget struct {
	TargetID          int64
	Priority          int
	Backup            bool
	Weight            int
	SiteID            int64
	SiteName          string
	SiteProtocol      string
	BaseURL           string
	SiteAPIKeyEnc     []byte
	SiteHeaders       map[string]string
	SiteTimeoutMs     int
	SiteMaxConc       int
	InjectStreamUsage bool
	SiteModelID       int64
	UpstreamName      string
	ContextWindow     int
	PriceInMicro      int64
	PriceOutMicro     int64
	PriceCacheRead    int64
	PriceCacheWrite   int64
	SupportsStream    bool
	SupportsResponses bool
}

// Route 是某个对外模型（绑定）的路由视图。
type Route struct {
	Windows            []PriceWindow
	Period             string
	Free               bool
	BindingID          int64
	PublicName         string
	Strategy           string
	Enabled            bool
	PriceInMicro       *int64
	PriceOutMicro      *int64
	PriceCacheRead     *int64
	PriceCacheWrite    *int64
	RPMLimit           int
	TPMLimit           int
	MaxOutputTokensCap int
	Targets            []RouteTarget
}

// LoadRoute 按对外模型名加载路由（只含启用且站点/模型都启用的目标）。
func (s *Store) LoadRoute(ctx context.Context, publicName string) (*Route, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, public_name, strategy, enabled, price_in_micro, price_out_micro,
		 price_cache_read_micro, price_cache_write_micro, rpm_limit, tpm_limit, max_output_tokens_cap, EXISTS(SELECT 1 FROM free_bindings f WHERE f.binding_id=bindings.id),
		 (SELECT windows_json FROM binding_price_windows WHERE binding_id=bindings.id)
		 FROM bindings WHERE public_name = ?`, publicName)
	var r Route
	var windows []byte
	var pi, po, pcr, pcw sql.NullInt64
	if err := row.Scan(&r.BindingID, &r.PublicName, &r.Strategy, &r.Enabled, &pi, &po, &pcr, &pcw,
		&r.RPMLimit, &r.TPMLimit, &r.MaxOutputTokensCap, &r.Free, &windows); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if len(windows) > 0 {
		if err := json.Unmarshal(windows, &r.Windows); err != nil {
			return nil, err
		}
		if err := ValidateWindows(r.Windows); err != nil {
			return nil, err
		}
	}
	if pi.Valid {
		v := pi.Int64
		r.PriceInMicro = &v
	}
	if po.Valid {
		v := po.Int64
		r.PriceOutMicro = &v
	}
	if pcr.Valid {
		v := pcr.Int64
		r.PriceCacheRead = &v
	}
	if pcw.Valid {
		v := pcw.Int64
		r.PriceCacheWrite = &v
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT t.id, t.priority, t.backup, t.weight, s.id, s.name, s.protocol, s.base_url, s.api_key_enc, s.headers,
		        s.timeout_ms, s.max_concurrency, s.inject_stream_usage,
		        m.id, m.upstream_name, m.context_window,
		        m.price_in_micro, m.price_out_micro, m.price_cache_read_micro, m.price_cache_write_micro,
		        m.supports_stream, m.supports_responses
		 FROM binding_targets t
		 JOIN site_models m ON m.id = t.site_model_id
		 JOIN sites s ON s.id = m.site_id
		 WHERE t.binding_id = ? AND t.enabled = 1 AND m.enabled = 1 AND s.enabled = 1 AND NOT EXISTS (SELECT 1 FROM site_balances sb WHERE sb.site_id=s.id AND sb.paused=1)
		 ORDER BY t.priority ASC, t.id ASC`, r.BindingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t RouteTarget
		var headers sql.NullString
		var enc []byte
		if err := rows.Scan(&t.TargetID, &t.Priority, &t.Backup, &t.Weight, &t.SiteID, &t.SiteName, &t.SiteProtocol, &t.BaseURL, &enc, &headers,
			&t.SiteTimeoutMs, &t.SiteMaxConc, &t.InjectStreamUsage,
			&t.SiteModelID, &t.UpstreamName, &t.ContextWindow,
			&t.PriceInMicro, &t.PriceOutMicro, &t.PriceCacheRead, &t.PriceCacheWrite,
			&t.SupportsStream, &t.SupportsResponses); err != nil {
			return nil, err
		}
		t.SiteAPIKeyEnc = enc
		t.SiteHeaders = map[string]string{}
		if headers.Valid && headers.String != "" {
			_ = json.Unmarshal([]byte(headers.String), &t.SiteHeaders)
		}
		r.Targets = append(r.Targets, t)
	}
	return &r, rows.Err()
}
