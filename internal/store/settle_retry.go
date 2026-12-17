package store

import (
	"context"
	"database/sql"
	"time"
)

// ============================ 结算失败重试队列（F03） ============================

// PendingSettlement 一条待重试的结算任务。
type PendingSettlement struct {
	ID          int64
	RequestID   string
	Payload     []byte
	Attempts    int
	LastError   string
	NextRetryAt time.Time
}

// EnqueueSettleRetry 把结算失败的数据入队（同一 request_id 重复入队会刷新 payload 与重试时间）。
func (s *Store) EnqueueSettleRetry(ctx context.Context, requestID string, payload []byte, lastErr string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settle_retries (request_id, payload, attempts, last_error, next_retry_at)
		 VALUES (?, ?, 0, ?, NOW(3))
		 ON DUPLICATE KEY UPDATE payload = VALUES(payload), last_error = VALUES(last_error),
		   next_retry_at = NOW(3), attempts = 0`,
		requestID, string(payload), truncate(lastErr, 500))
	return err
}

// DueSettleRetries 取出到期的待重试结算任务。
func (s *Store) DueSettleRetries(ctx context.Context, now time.Time, limit int) ([]PendingSettlement, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, request_id, payload, attempts, last_error, next_retry_at
		 FROM settle_retries WHERE next_retry_at <= ? ORDER BY id ASC LIMIT ?`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PendingSettlement{}
	for rows.Next() {
		var p PendingSettlement
		var payload string
		if err := rows.Scan(&p.ID, &p.RequestID, &payload, &p.Attempts, &p.LastError, &p.NextRetryAt); err != nil {
			return nil, err
		}
		p.Payload = []byte(payload)
		out = append(out, p)
	}
	return out, rows.Err()
}

// BumpSettleRetry 记录一次重试失败：累加次数并设置下次重试时间（指数退避）。
func (s *Store) BumpSettleRetry(ctx context.Context, requestID string, lastErr string, attempts int, next time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE settle_retries SET attempts = ?, last_error = ?, next_retry_at = ? WHERE request_id = ?`,
		attempts, truncate(lastErr, 500), next, requestID)
	return err
}

// DeleteSettleRetry 重试成功后删除任务。
func (s *Store) DeleteSettleRetry(ctx context.Context, requestID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settle_retries WHERE request_id = ?`, requestID)
	return err
}

// CountSettleRetries 当前待补偿结算任务数（监控用）。
func (s *Store) CountSettleRetries(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM settle_retries WHERE last_error <> 'stream_checkpoint' OR next_retry_at <= ?`, time.Now()).Scan(&n)
	return n, err
}

// CountOpenReservations 当前仍未结算的预授权数（监控用）。
func (s *Store) CountOpenReservations(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM quota_reservations WHERE state = 0`).Scan(&n)
	return n, err
}

// ============================ 上游尝试记录（F07） ============================

// AttemptRecord 一次上游尝试的记录。
type AttemptRecord struct {
	RequestID    string
	AttemptNo    int
	SiteID       int64
	SiteModelID  int64
	Endpoint     string
	Stream       bool
	StatusCode   int
	ErrorCode    string
	ErrorMessage string
	LatencyMs    int
}

// InsertAttempts 批量写入上游尝试记录。
func (s *Store) InsertAttempts(ctx context.Context, list []AttemptRecord) error {
	if len(list) == 0 {
		return nil
	}
	return s.txRetry(ctx, func(tx *sql.Tx) error {
		for _, a := range list {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO upstream_attempts (request_id, attempt_no, site_id, site_model_id, endpoint, stream,
				 status_code, error_code, error_message, latency_ms)
				 VALUES (?,?,?,?,?,?,?,?,?,?)`,
				a.RequestID, a.AttemptNo, a.SiteID, a.SiteModelID, a.Endpoint, b2i(a.Stream),
				a.StatusCode, truncate(a.ErrorCode, 64), truncate(a.ErrorMessage, 500), a.LatencyMs); err != nil {
				return err
			}
		}
		return nil
	})
}

// ListAttempts 查询某次请求的上游尝试记录（排查/对账用）。
func (s *Store) ListAttempts(ctx context.Context, requestID string) ([]AttemptRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT request_id, attempt_no, site_id, site_model_id, endpoint, stream, status_code,
		        error_code, error_message, latency_ms
		 FROM upstream_attempts WHERE request_id = ? ORDER BY attempt_no ASC, id ASC`, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AttemptRecord{}
	for rows.Next() {
		var a AttemptRecord
		if err := rows.Scan(&a.RequestID, &a.AttemptNo, &a.SiteID, &a.SiteModelID, &a.Endpoint, &a.Stream,
			&a.StatusCode, &a.ErrorCode, &a.ErrorMessage, &a.LatencyMs); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SaveStreamCheckpoint schedules recovery after the maximum stream lifetime.
// A normal settlement deletes this row in its own transaction.
func (s *Store) SaveStreamCheckpoint(ctx context.Context, id string, payload []byte, due time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settle_retries (request_id,payload,attempts,last_error,next_retry_at)
 VALUES (?,?,0,'stream_checkpoint',?) ON DUPLICATE KEY UPDATE payload=VALUES(payload),next_retry_at=VALUES(next_retry_at)`, id, string(payload), due)
	return err
}
