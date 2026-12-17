package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"modles/internal/domain"
)

// ============================ sites ============================

const siteCols = `id, name, protocol, base_url, api_key_enc, api_key_hint, headers, timeout_ms, max_concurrency, inject_stream_usage, enabled, note, created_at, updated_at`

func scanSite(sc interface{ Scan(...any) error }) (*domain.Site, error) {
	var st domain.Site
	var headers sql.NullString
	var enc []byte
	if err := sc.Scan(&st.ID, &st.Name, &st.Protocol, &st.BaseURL, &enc, &st.APIKeyHint, &headers, &st.TimeoutMs,
		&st.MaxConcurrency, &st.InjectStreamUsage, &st.Enabled, &st.Note, &st.CreatedAt, &st.UpdatedAt); err != nil {
		return nil, err
	}
	st.APIKeyEnc = enc
	st.Headers = map[string]string{}
	if headers.Valid && headers.String != "" {
		_ = json.Unmarshal([]byte(headers.String), &st.Headers)
	}
	return &st, nil
}

func (s *Store) CreateSite(ctx context.Context, st *domain.Site) error {
	hb, _ := json.Marshal(st.Headers)
	proto := st.Protocol
	if proto == "" {
		proto = domain.ProtocolOpenAI
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO sites (name, protocol, base_url, api_key_enc, api_key_hint, headers, timeout_ms, max_concurrency, inject_stream_usage, enabled, note)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		st.Name, proto, st.BaseURL, st.APIKeyEnc, st.APIKeyHint, string(hb), st.TimeoutMs, st.MaxConcurrency,
		b2i(st.InjectStreamUsage), b2i(st.Enabled), st.Note)
	if err != nil {
		return err
	}
	st.Protocol = proto
	st.ID, _ = res.LastInsertId()
	return s.db.QueryRowContext(ctx, `SELECT created_at, updated_at FROM sites WHERE id = ?`, st.ID).Scan(&st.CreatedAt, &st.UpdatedAt)
}

func (s *Store) UpdateSite(ctx context.Context, st *domain.Site, updateKey bool) error {
	hb, _ := json.Marshal(st.Headers)
	proto := st.Protocol
	if proto == "" {
		proto = domain.ProtocolOpenAI
	}
	var err error
	if updateKey {
		_, err = s.db.ExecContext(ctx,
			`UPDATE sites SET name=?, protocol=?, base_url=?, api_key_enc=?, api_key_hint=?, headers=?, timeout_ms=?,
			 max_concurrency=?, inject_stream_usage=?, enabled=?, note=? WHERE id=?`,
			st.Name, proto, st.BaseURL, st.APIKeyEnc, st.APIKeyHint, string(hb), st.TimeoutMs,
			st.MaxConcurrency, b2i(st.InjectStreamUsage), b2i(st.Enabled), st.Note, st.ID)
	} else {
		_, err = s.db.ExecContext(ctx,
			`UPDATE sites SET name=?, protocol=?, base_url=?, headers=?, timeout_ms=?,
			 max_concurrency=?, inject_stream_usage=?, enabled=?, note=? WHERE id=?`,
			st.Name, proto, st.BaseURL, string(hb), st.TimeoutMs,
			st.MaxConcurrency, b2i(st.InjectStreamUsage), b2i(st.Enabled), st.Note, st.ID)
	}
	st.Protocol = proto
	return err
}

func (s *Store) GetSite(ctx context.Context, id int64) (*domain.Site, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+siteCols+` FROM sites WHERE id = ?`, id)
	st, err := scanSite(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return st, nil
}

func (s *Store) ListSites(ctx context.Context) ([]domain.Site, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+siteCols+` FROM sites ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Site{}
	for rows.Next() {
		st, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSite(ctx context.Context, id int64) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM site_models WHERE site_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrInUse("该站点下还有上游模型，请先删除模型或改用停用")
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM sites WHERE id = ?`, id)
	return err
}

// ============================ site_models ============================

const siteModelCols = `m.id, m.site_id, m.upstream_name, m.display_name, m.context_window,
	m.price_in_micro, m.price_out_micro, m.price_cache_read_micro, m.price_cache_write_micro,
	m.supports_stream, m.supports_responses, m.enabled, COALESCE(s.name,''), m.created_at, m.updated_at`

func scanSiteModel(sc interface{ Scan(...any) error }) (*domain.SiteModel, error) {
	var m domain.SiteModel
	if err := sc.Scan(&m.ID, &m.SiteID, &m.UpstreamName, &m.DisplayName, &m.ContextWindow,
		&m.PriceInMicro, &m.PriceOutMicro, &m.PriceCacheReadMicro, &m.PriceCacheWriteMicro,
		&m.SupportsStream, &m.SupportsResponses, &m.Enabled, &m.SiteName, &m.CreatedAt, &m.UpdatedAt); err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Store) CreateSiteModel(ctx context.Context, m *domain.SiteModel) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO site_models (site_id, upstream_name, display_name, context_window, price_in_micro, price_out_micro,
		 price_cache_read_micro, price_cache_write_micro, supports_stream, supports_responses, enabled)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.SiteID, m.UpstreamName, m.DisplayName, m.ContextWindow, m.PriceInMicro, m.PriceOutMicro,
		m.PriceCacheReadMicro, m.PriceCacheWriteMicro, b2i(m.SupportsStream), b2i(m.SupportsResponses), b2i(m.Enabled))
	if err != nil {
		return err
	}
	m.ID, _ = res.LastInsertId()
	return s.db.QueryRowContext(ctx, `SELECT created_at, updated_at FROM site_models WHERE id = ?`, m.ID).Scan(&m.CreatedAt, &m.UpdatedAt)
}

func (s *Store) UpdateSiteModel(ctx context.Context, m *domain.SiteModel) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE site_models SET upstream_name=?, display_name=?, context_window=?, price_in_micro=?, price_out_micro=?,
		 price_cache_read_micro=?, price_cache_write_micro=?, supports_stream=?, supports_responses=?, enabled=? WHERE id=?`,
		m.UpstreamName, m.DisplayName, m.ContextWindow, m.PriceInMicro, m.PriceOutMicro,
		m.PriceCacheReadMicro, m.PriceCacheWriteMicro, b2i(m.SupportsStream), b2i(m.SupportsResponses), b2i(m.Enabled), m.ID)
	return err
}

func (s *Store) GetSiteModel(ctx context.Context, id int64) (*domain.SiteModel, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+siteModelCols+` FROM site_models m LEFT JOIN sites s ON s.id = m.site_id WHERE m.id = ?`, id)
	m, err := scanSiteModel(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return m, nil
}

func (s *Store) ListSiteModels(ctx context.Context, siteID int64) ([]domain.SiteModel, error) {
	q := `SELECT ` + siteModelCols + ` FROM site_models m LEFT JOIN sites s ON s.id = m.site_id`
	args := []any{}
	if siteID > 0 {
		q += ` WHERE m.site_id = ?`
		args = append(args, siteID)
	}
	q += ` ORDER BY m.site_id ASC, m.id ASC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.SiteModel{}
	for rows.Next() {
		m, err := scanSiteModel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSiteModel(ctx context.Context, id int64) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM binding_targets WHERE site_model_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrInUse("该上游模型已被绑定层引用，请先解除绑定")
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM site_models WHERE id = ?`, id)
	return err
}

// UpsertSiteModelByName 供“同步上游模型”使用：存在则只更新展示字段，不覆盖价格。
func (s *Store) UpsertSiteModelByName(ctx context.Context, m *domain.SiteModel) (bool, error) {
	var id int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM site_models WHERE site_id = ? AND upstream_name = ?`, m.SiteID, m.UpstreamName).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if err := s.CreateSiteModel(ctx, m); err != nil {
			return false, err
		}
		return true, nil
	}
	if err != nil {
		return false, err
	}
	m.ID = id
	_, err = s.db.ExecContext(ctx, `UPDATE site_models SET display_name = ? WHERE id = ?`, m.DisplayName, id)
	return false, err
}
