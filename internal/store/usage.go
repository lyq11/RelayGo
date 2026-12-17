package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"modles/internal/domain"
)

// LogFilter 日志/统计查询过滤条件。
type LogFilter struct {
	From      *time.Time
	To        *time.Time
	AccountID int64
	APIKeyID  int64
	BindingID int64
	Customer  bool
	SiteID    int64
	Model     string
	Status    string // "" | "success" | "error"
	RequestID string
	Endpoint  string
	Page      int
	PageSize  int
}

func (f LogFilter) where(alias string) (string, []any) {
	p := alias + "."
	if alias != "" {
		// ok
	} else {
		p = ""
	}
	parts := []string{}
	args := []any{}
	if f.From != nil {
		parts = append(parts, p+"created_at >= ?")
		args = append(args, *f.From)
	}
	if f.To != nil {
		parts = append(parts, p+"created_at < ?")
		args = append(args, *f.To)
	}
	if f.AccountID > 0 {
		parts = append(parts, p+"account_id = ?")
		args = append(args, f.AccountID)
	}
	if f.APIKeyID > 0 {
		parts = append(parts, p+"api_key_id = ?")
		args = append(args, f.APIKeyID)
	}
	if f.BindingID > 0 {
		parts = append(parts, p+"binding_id = ?")
		args = append(args, f.BindingID)
	}
	if !f.Customer && f.SiteID > 0 {
		parts = append(parts, p+"site_id = ?")
		args = append(args, f.SiteID)
	}
	if f.Customer && f.Model != "" {
		parts = append(parts, p+"requested_model = ?")
		args = append(args, f.Model)
	} else if f.Model != "" {
		parts = append(parts, "("+p+"requested_model = ? OR "+p+"upstream_model = ?)")
		args = append(args, f.Model, f.Model)
	}
	if f.RequestID != "" {
		parts = append(parts, p+"request_id = ?")
		args = append(args, f.RequestID)
	}
	if f.Endpoint != "" {
		parts = append(parts, p+"endpoint = ?")
		args = append(args, f.Endpoint)
	}
	switch f.Status {
	case "success":
		parts = append(parts, p+"status_code < 400 AND "+p+"error_code = ''")
	case "error":
		parts = append(parts, "("+p+"status_code >= 400 OR "+p+"error_code <> '')")
	}
	if len(parts) == 0 {
		return "1 = 1", args
	}
	return strings.Join(parts, " AND "), args
}

func (s *Store) ListUsageLogs(ctx context.Context, f LogFilter) ([]domain.UsageLog, int64, error) {
	if f.Page <= 0 {
		f.Page = 1
	}
	if f.PageSize <= 0 || f.PageSize > 500 {
		f.PageSize = 50
	}
	where, args := f.where("l")
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM usage_logs l WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT l.id, l.request_id, l.account_id, l.api_key_id, l.binding_id, l.site_id, l.site_model_id,
	        l.endpoint, l.stream, l.requested_model, l.upstream_model, l.status_code, l.upstream_status,
	        l.error_code, l.error_message, l.prompt_tokens, l.completion_tokens, l.total_tokens,
	        l.cached_tokens, l.cache_write_tokens, l.reasoning_tokens, l.usage_estimated,
	        l.cost_micro, l.charged_micro, l.latency_ms, l.ttft_ms, l.client_ip, l.created_at,
	        COALESCE(a.name,''), COALESCE(k.name,''), COALESCE(b.public_name,''), COALESCE(st.name,'')
	      FROM usage_logs l
	      LEFT JOIN accounts a ON a.id = l.account_id
	      LEFT JOIN api_keys k ON k.id = l.api_key_id
	      LEFT JOIN bindings b ON b.id = l.binding_id
	      LEFT JOIN sites st ON st.id = l.site_id
	      WHERE ` + where + ` ORDER BY l.id DESC LIMIT ? OFFSET ?`
	args2 := append(append([]any{}, args...), f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := s.db.QueryContext(ctx, q, args2...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []domain.UsageLog{}
	for rows.Next() {
		var l domain.UsageLog
		if err := rows.Scan(&l.ID, &l.RequestID, &l.AccountID, &l.APIKeyID, &l.BindingID, &l.SiteID, &l.SiteModelID,
			&l.Endpoint, &l.Stream, &l.RequestedModel, &l.UpstreamModel, &l.StatusCode, &l.UpstreamStatus,
			&l.ErrorCode, &l.ErrorMessage, &l.PromptTokens, &l.CompletionTokens, &l.TotalTokens,
			&l.CachedTokens, &l.CacheWriteTokens, &l.ReasoningTokens, &l.UsageEstimated,
			&l.CostMicro, &l.ChargedMicro, &l.LatencyMs, &l.TTFTMs, &l.ClientIP, &l.CreatedAt,
			&l.AccountName, &l.KeyName, &l.BindingName, &l.SiteName); err != nil {
			return nil, 0, err
		}
		out = append(out, l)
	}
	return out, total, rows.Err()
}

func (s *Store) GetUsageLog(ctx context.Context, id int64) (*domain.UsageLog, error) {
	f := LogFilter{Page: 1, PageSize: 1}
	_ = f
	row := s.db.QueryRowContext(ctx, `SELECT l.id, l.request_id, l.account_id, l.api_key_id, l.binding_id, l.site_id, l.site_model_id,
	        l.endpoint, l.stream, l.requested_model, l.upstream_model, l.status_code, l.upstream_status,
	        l.error_code, l.error_message, l.prompt_tokens, l.completion_tokens, l.total_tokens,
	        l.cached_tokens, l.cache_write_tokens, l.reasoning_tokens, l.usage_estimated,
	        l.cost_micro, l.charged_micro, l.latency_ms, l.ttft_ms, l.client_ip, l.created_at,
	        COALESCE(a.name,''), COALESCE(k.name,''), COALESCE(b.public_name,''), COALESCE(st.name,'')
	      FROM usage_logs l
	      LEFT JOIN accounts a ON a.id = l.account_id
	      LEFT JOIN api_keys k ON k.id = l.api_key_id
	      LEFT JOIN bindings b ON b.id = l.binding_id
	      LEFT JOIN sites st ON st.id = l.site_id
	      WHERE l.id = ?`, id)
	var l domain.UsageLog
	if err := row.Scan(&l.ID, &l.RequestID, &l.AccountID, &l.APIKeyID, &l.BindingID, &l.SiteID, &l.SiteModelID,
		&l.Endpoint, &l.Stream, &l.RequestedModel, &l.UpstreamModel, &l.StatusCode, &l.UpstreamStatus,
		&l.ErrorCode, &l.ErrorMessage, &l.PromptTokens, &l.CompletionTokens, &l.TotalTokens,
		&l.CachedTokens, &l.CacheWriteTokens, &l.ReasoningTokens, &l.UsageEstimated,
		&l.CostMicro, &l.ChargedMicro, &l.LatencyMs, &l.TTFTMs, &l.ClientIP, &l.CreatedAt,
		&l.AccountName, &l.KeyName, &l.BindingName, &l.SiteName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &l, nil
}

func (s *Store) UsageTotals(ctx context.Context, f LogFilter) (*domain.UsageTotals, error) {
	where, args := f.where("")
	q := `SELECT COUNT(1),
	             COALESCE(SUM(CASE WHEN status_code >= 400 OR error_code <> '' THEN 1 ELSE 0 END), 0),
	             COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0), COALESCE(SUM(total_tokens),0),
	             COALESCE(SUM(cached_tokens),0), COALESCE(SUM(cache_write_tokens),0), COALESCE(SUM(reasoning_tokens),0),
	             COALESCE(SUM(cost_micro),0), COALESCE(SUM(charged_micro),0),
	             COALESCE(AVG(latency_ms),0), COALESCE(AVG(ttft_ms),0)
	      FROM usage_logs WHERE ` + where
	t := &domain.UsageTotals{}
	var avgLat, avgTTFT float64
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&t.Requests, &t.Errors,
		&t.PromptTokens, &t.CompletionTokens, &t.TotalTokens, &t.CachedTokens, &t.CacheWriteTokens,
		&t.ReasoningTokens, &t.CostMicro, &t.ChargedMicro, &avgLat, &avgTTFT); err != nil {
		return nil, err
	}
	t.AvgLatencyMs = int64(avgLat)
	t.AvgTTFTMs = int64(avgTTFT)
	if t.Requests > 0 {
		t.SuccessRate = float64(t.Requests-t.Errors) / float64(t.Requests)
	}
	return t, nil
}

// UsageTimeseries 时间序列，interval: hour | day
func (s *Store) UsageTimeseries(ctx context.Context, f LogFilter, interval string) ([]domain.UsageSeriesPoint, error) {
	where, args := f.where("")
	expr := "DATE_FORMAT(created_at, '%Y-%m-%d %H:00')"
	if interval != "hour" {
		expr = "DATE_FORMAT(created_at, '%Y-%m-%d')"
	}
	q := fmt.Sprintf(`SELECT %s AS bucket, COUNT(1) AS reqs,
	        COALESCE(SUM(CASE WHEN status_code >= 400 OR error_code <> '' THEN 1 ELSE 0 END),0) AS errs,
	        COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0), COALESCE(SUM(cached_tokens),0),
	        COALESCE(SUM(cost_micro),0), COALESCE(SUM(charged_micro),0), COALESCE(AVG(latency_ms),0)
	      FROM usage_logs WHERE %s GROUP BY bucket ORDER BY bucket ASC`, expr, where)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.UsageSeriesPoint{}
	for rows.Next() {
		var p domain.UsageSeriesPoint
		if err := rows.Scan(&p.Bucket, &p.Requests, &p.Errors, &p.PromptTokens, &p.CompletionTokens,
			&p.CachedTokens, &p.CostMicro, &p.ChargedMicro, &p.AvgLatencyMs); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UsageBreakdown 维度聚合，dimension: account | key | binding | site | endpoint
func (s *Store) UsageBreakdown(ctx context.Context, f LogFilter, dimension string) ([]domain.UsageBreakdownRow, error) {
	where, args := f.where("usage_logs")
	var groupCol, join, nameCol string
	switch dimension {
	case "account":
		groupCol, join, nameCol = "usage_logs.account_id", "LEFT JOIN accounts d ON d.id = usage_logs.account_id", "COALESCE(d.name,'')"
	case "key":
		groupCol, join, nameCol = "usage_logs.api_key_id", "LEFT JOIN api_keys d ON d.id = usage_logs.api_key_id", "COALESCE(d.name,'')"
	case "site":
		groupCol, join, nameCol = "usage_logs.site_id", "LEFT JOIN sites d ON d.id = usage_logs.site_id", "COALESCE(d.name,'')"
	case "endpoint":
		groupCol, join, nameCol = "0", "", "usage_logs.endpoint"
	default: // binding
		dimension = "binding"
		groupCol, join, nameCol = "usage_logs.binding_id", "LEFT JOIN bindings d ON d.id = usage_logs.binding_id", "COALESCE(d.public_name,'')"
	}
	q := fmt.Sprintf(`SELECT %s AS gid, %s AS gname, COUNT(1),
	        COALESCE(SUM(CASE WHEN usage_logs.status_code >= 400 OR usage_logs.error_code <> '' THEN 1 ELSE 0 END),0),
	        COALESCE(SUM(usage_logs.prompt_tokens),0), COALESCE(SUM(usage_logs.completion_tokens),0),
	        COALESCE(SUM(usage_logs.cached_tokens),0), COALESCE(SUM(usage_logs.cost_micro),0),
	        COALESCE(SUM(usage_logs.charged_micro),0), COALESCE(AVG(usage_logs.latency_ms),0)
	      FROM usage_logs %s WHERE %s GROUP BY gid, gname ORDER BY COUNT(1) DESC LIMIT 200`, groupCol, nameCol, join, where)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.UsageBreakdownRow{}
	for rows.Next() {
		var r domain.UsageBreakdownRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Requests, &r.Errors, &r.PromptTokens, &r.CompletionTokens,
			&r.CachedTokens, &r.CostMicro, &r.ChargedMicro, &r.AvgLatencyMs); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ============================ audit ============================

func (s *Store) InsertAudit(ctx context.Context, a *domain.AuditLog) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO audit_logs (actor_id, actor_name, action, target, target_id, detail, ip) VALUES (?,?,?,?,?,?,?)`,
		a.ActorID, a.ActorName, a.Action, a.Target, a.TargetID, truncate(a.Detail, 500), a.IP)
	return err
}

func (s *Store) ListAudit(ctx context.Context, page, pageSize int) ([]domain.AuditLog, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM audit_logs`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, actor_id, actor_name, action, target, target_id, detail, ip, created_at
		 FROM audit_logs ORDER BY id DESC LIMIT ? OFFSET ?`, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []domain.AuditLog{}
	for rows.Next() {
		var a domain.AuditLog
		if err := rows.Scan(&a.ID, &a.ActorID, &a.ActorName, &a.Action, &a.Target, &a.TargetID, &a.Detail, &a.IP, &a.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}
