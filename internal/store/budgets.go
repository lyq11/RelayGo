package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"modles/internal/domain"
)

// ============================ budgets ============================

func (s *Store) ListBudgets(ctx context.Context) ([]domain.Budget, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, scope, scope_id, period, unit, limit_micro, enabled, note, created_at, updated_at FROM budgets ORDER BY scope, scope_id, period`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Budget{}
	now := time.Now()
	for rows.Next() {
		var b domain.Budget
		if err := rows.Scan(&b.ID, &b.Scope, &b.ScopeID, &b.Period, &b.Unit, &b.LimitMicro, &b.Enabled, &b.Note, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, err
		}
		b.PeriodKey = PeriodKey(b.Period, now)
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		used, reserved, usedTok, reservedTok, err := s.CounterValuesAll(ctx, out[i].Scope, out[i].ScopeID, out[i].PeriodKey)
		if err != nil {
			return nil, err
		}
		out[i].UsedMicro = used
		out[i].ReservedMicro = reserved
		out[i].UsedTokens = usedTok
		out[i].ReservedTokens = reservedTok
	}
	return out, nil
}

func (s *Store) CreateBudget(ctx context.Context, b *domain.Budget) error {
	if b.Unit == "" {
		b.Unit = domain.BudgetUnitMicro
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO budgets (scope, scope_id, period, unit, limit_micro, enabled, note) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		b.Scope, b.ScopeID, b.Period, b.Unit, b.LimitMicro, b2i(b.Enabled), b.Note)
	if err != nil {
		return err
	}
	b.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) UpdateBudget(ctx context.Context, b *domain.Budget) error {
	if b.Unit == "" {
		b.Unit = domain.BudgetUnitMicro
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE budgets SET unit=?, limit_micro=?, enabled=?, note=? WHERE id=?`, b.Unit, b.LimitMicro, b2i(b.Enabled), b.Note, b.ID)
	return err
}

func (s *Store) DeleteBudget(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM budgets WHERE id = ?`, id)
	return err
}

// BudgetRule 一条命中本请求的预算规则。
type BudgetRule struct {
	BudgetID   int64
	Scope      string
	ScopeID    int64
	PeriodKey  string
	Unit       string // micro（默认）| tokens
	LimitMicro int64
	Amount     int64 // 本次要预留的量（按 Unit 解释）
}

// BalanceRule 预付费余额的预授权（key 为预付费模式时使用）。
type BalanceRule struct {
	AccountID int64
	Amount    int64
}

// ApplicableBudgets 取出对本请求生效的所有启用预算（未分金额）。
func (s *Store) ApplicableBudgets(ctx context.Context, accountID, keyID, bindingID, siteID int64) ([]domain.Budget, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, scope, scope_id, period, unit, limit_micro, enabled, note FROM budgets
		 WHERE enabled = 1 AND (
		   (scope = 'global') OR
		   (scope = 'account' AND scope_id = ?) OR
		   (scope = 'key' AND scope_id = ?) OR
		   (scope = 'binding' AND scope_id = ?) OR
		   (scope = 'site' AND scope_id = ?)
		 )`, accountID, keyID, bindingID, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Budget{}
	for rows.Next() {
		var b domain.Budget
		if err := rows.Scan(&b.ID, &b.Scope, &b.ScopeID, &b.Period, &b.Unit, &b.LimitMicro, &b.Enabled, &b.Note); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// CounterValues 读取某计数器的 (已用, 预留)。
func (s *Store) CounterValues(ctx context.Context, scope string, scopeID int64, periodKey string) (int64, int64, error) {
	var used, reserved int64
	err := s.db.QueryRowContext(ctx,
		`SELECT used_micro, reserved_micro FROM counters WHERE scope = ? AND scope_id = ? AND period_key = ?`,
		scope, scopeID, periodKey).Scan(&used, &reserved)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	return used, reserved, err
}

// CounterValuesAll 读取某计数器的金额与 token 两种口径的 (已用, 预留)。
func (s *Store) CounterValuesAll(ctx context.Context, scope string, scopeID int64, periodKey string) (usedMicro, reservedMicro, usedTokens, reservedTokens int64, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT used_micro, reserved_micro, used_tokens, reserved_tokens FROM counters
		 WHERE scope = ? AND scope_id = ? AND period_key = ?`,
		scope, scopeID, periodKey).Scan(&usedMicro, &reservedMicro, &usedTokens, &reservedTokens)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, 0, 0, nil
	}
	return
}

// ============================ 预留 / 结算 ============================

// BudgetExceededError 表示预授权被预算拦截。
type BudgetExceededError struct {
	Scope   string
	ScopeID int64
	Limit   int64
	Used    int64
	Need    int64
	Unit    string
}

func (e *BudgetExceededError) Error() string {
	return "预算不足: scope=" + e.Scope + " 已用+预留+本次 > 上限"
}

// Reserve 原子地做预算预授权：逐条规则检查 used+reserved+amount <= limit 并累加 reserved；
// 同时可对 Key 预付费余额做预扣（bal != nil，扣减 balance 并记一条 balance 预授权）。
// 任意一条不满足则整体回滚并返回 *BudgetExceededError 或 *BalanceExceededError。
func (s *Store) Reserve(ctx context.Context, requestID string, rules []BudgetRule, bal *BalanceRule) error {
	var expiresAt any
	if deadline, ok := ctx.Deadline(); ok {
		// 给请求收尾、结算和入队留出时间。
		expiresAt = deadline.Add(time.Minute).UTC().Format("2006-01-02 15:04:05.000")
	}
	if len(rules) == 0 && (bal == nil || bal.Amount <= 0) {
		return nil
	}
	// 统一加锁顺序，避免并发死锁
	ordered := make([]BudgetRule, len(rules))
	copy(ordered, rules)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Scope != ordered[j].Scope {
			return ordered[i].Scope < ordered[j].Scope
		}
		if ordered[i].ScopeID != ordered[j].ScopeID {
			return ordered[i].ScopeID < ordered[j].ScopeID
		}
		return ordered[i].PeriodKey < ordered[j].PeriodKey
	})

	return s.txRetry(ctx, func(tx *sql.Tx) error {
		for _, r := range ordered {
			unit := r.Unit
			if unit == "" {
				unit = domain.BudgetUnitMicro
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO counters (scope, scope_id, period_key) VALUES (?, ?, ?)
				 ON DUPLICATE KEY UPDATE scope_id = scope_id`, r.Scope, r.ScopeID, r.PeriodKey); err != nil {
				return err
			}
			if unit == domain.BudgetUnitTokens {
				var used, reserved int64
				if err := tx.QueryRowContext(ctx,
					`SELECT used_tokens, reserved_tokens FROM counters WHERE scope = ? AND scope_id = ? AND period_key = ? FOR UPDATE`,
					r.Scope, r.ScopeID, r.PeriodKey).Scan(&used, &reserved); err != nil {
					return err
				}
				if used < 0 || reserved < 0 || r.Amount < 0 || used > r.LimitMicro || reserved > r.LimitMicro-used || r.Amount > r.LimitMicro-used-reserved {
					return &BudgetExceededError{Scope: r.Scope, ScopeID: r.ScopeID, Limit: r.LimitMicro,
						Used: used + reserved, Need: r.Amount, Unit: unit}
				}
				if _, err := tx.ExecContext(ctx,
					`UPDATE counters SET reserved_tokens = reserved_tokens + ? WHERE scope = ? AND scope_id = ? AND period_key = ?`,
					r.Amount, r.Scope, r.ScopeID, r.PeriodKey); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx,
					`INSERT INTO quota_reservations (request_id, scope, scope_id, period_key, unit, amount_micro, amount_tokens, expires_at) VALUES (?, ?, ?, ?, ?, 0, ?, ?)`,
					requestID, r.Scope, r.ScopeID, r.PeriodKey, unit, r.Amount, expiresAt); err != nil {
					return err
				}
				continue
			}
			var used, reserved int64
			if err := tx.QueryRowContext(ctx,
				`SELECT used_micro, reserved_micro FROM counters WHERE scope = ? AND scope_id = ? AND period_key = ? FOR UPDATE`,
				r.Scope, r.ScopeID, r.PeriodKey).Scan(&used, &reserved); err != nil {
				return err
			}
			if used < 0 || reserved < 0 || r.Amount < 0 || used > r.LimitMicro || reserved > r.LimitMicro-used || r.Amount > r.LimitMicro-used-reserved {
				return &BudgetExceededError{Scope: r.Scope, ScopeID: r.ScopeID, Limit: r.LimitMicro, Used: used + reserved, Need: r.Amount, Unit: unit}
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE counters SET reserved_micro = reserved_micro + ? WHERE scope = ? AND scope_id = ? AND period_key = ?`,
				r.Amount, r.Scope, r.ScopeID, r.PeriodKey); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO quota_reservations (request_id, scope, scope_id, period_key, amount_micro, expires_at) VALUES (?, ?, ?, ?, ?, ?)`,
				requestID, r.Scope, r.ScopeID, r.PeriodKey, r.Amount, expiresAt); err != nil {
				return err
			}
		}

		// 预付费余额预扣（与预算规则同一事务：任一失败整体回滚）
		if bal != nil && bal.Amount > 0 {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO account_wallets (account_id) VALUES (?) ON DUPLICATE KEY UPDATE account_id=account_id`, bal.AccountID); err != nil {
				return err
			}
			var balance int64
			if err := tx.QueryRowContext(ctx,
				`SELECT balance_micro FROM account_wallets WHERE account_id = ? FOR UPDATE`, bal.AccountID).Scan(&balance); err != nil {
				return err
			}
			if balance < bal.Amount {
				return &BalanceExceededError{AccountID: bal.AccountID, Balance: balance, Need: bal.Amount}
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE account_wallets SET balance_micro = balance_micro - ? WHERE account_id = ?`, bal.Amount, bal.AccountID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO quota_reservations (request_id, scope, scope_id, period_key, amount_micro, expires_at) VALUES (?, ?, ?, '*', ?, ?)`,
				requestID, domain.ScopeBalance, bal.AccountID, bal.Amount, expiresAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// SettleRequest 结算并落库的全部信息。
type SettleRequest struct {
	Snapshot  *PriceSnapshot `json:",omitempty"`
	RequestID string

	// 计费结果
	CostMicro        int64
	ChargedMicro     int64
	Prepaid          *bool `json:"Prepaid,omitempty"` // nil 表示旧补偿任务，沿用已有余额预扣
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	CachedTokens     int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	UsageEstimated   bool

	// 日志
	AccountID      int64
	APIKeyID       int64
	BindingID      int64
	SiteID         int64
	SiteModelID    int64
	Endpoint       string
	Stream         bool
	RequestedModel string
	UpstreamModel  string
	StatusCode     int
	UpstreamStatus int
	ErrorCode      string
	ErrorMessage   string
	LatencyMs      int
	TTFTMs         int
	ClientIP       string
	Now            time.Time
}

// Settle 结算：释放预授权、累加实际用量、写明细日志、更新日聚合。
// 以 request_id 为幂等键：重复调用（重试、并发、失败补偿）只会生效一次，
// 不会重复写明细，也不会重复累加计数器与日聚合（F03）。
func (s *Store) Settle(ctx context.Context, req *SettleRequest) error {
	if req.Now.IsZero() {
		req.Now = time.Now()
	}
	if req.TotalTokens == 0 {
		req.TotalTokens = req.PromptTokens + req.CompletionTokens
	}
	collected := req.ChargedMicro
	day := req.Now.Format("2006-01-02")

	err := s.txRetry(ctx, func(tx *sql.Tx) error {
		// 幂等：该 request_id 已写过明细则直接返回
		attempt := *req
		req := &attempt
		if qerr := tx.QueryRowContext(ctx,
			`SELECT charged_micro FROM usage_logs WHERE request_id = ? FOR UPDATE`, req.RequestID).Scan(&collected); qerr == nil {
			return nil
		} else if !errors.Is(qerr, sql.ErrNoRows) {
			return qerr
		}

		rows, err := tx.QueryContext(ctx,
			`SELECT id, scope, scope_id, period_key, amount_micro, unit, amount_tokens FROM quota_reservations
			 WHERE request_id = ? AND state = 0 ORDER BY (scope = 'wallet'),scope,scope_id,period_key FOR UPDATE`, req.RequestID)
		if err != nil {
			return err
		}
		type resv struct {
			id           int64
			scope        string
			scopeID      int64
			period       string
			amount       int64
			unit         string
			amountTokens int64
		}
		var list []resv
		for rows.Next() {
			var r resv
			if err := rows.Scan(&r.id, &r.scope, &r.scopeID, &r.period, &r.amount, &r.unit, &r.amountTokens); err != nil {
				rows.Close()
				return err
			}
			list = append(list, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		// 与 Reserve 保持一致的加锁顺序，避免和并发预授权互相死锁
		sort.Slice(list, func(i, j int) bool {
			if list[i].scope != list[j].scope {
				return list[i].scope < list[j].scope
			}
			if list[i].scopeID != list[j].scopeID {
				return list[i].scopeID < list[j].scopeID
			}
			return list[i].period < list[j].period
		})

		var balanceAccount, held int64
		for _, r := range list {
			if r.scope == domain.ScopeBalance {
				if balanceAccount != 0 && balanceAccount != r.scopeID {
					return fmt.Errorf("同一请求存在多个余额账户: %s", req.RequestID)
				}
				balanceAccount = r.scopeID
				held += r.amount
			}
		}
		actual := req.ChargedMicro
		if req.Prepaid != nil {
			if *req.Prepaid && actual > 0 {
				accountID := req.AccountID
				if accountID == 0 {
					accountID = balanceAccount
					if accountID == 0 && req.APIKeyID != 0 {
						if err := tx.QueryRowContext(ctx, `SELECT account_id FROM api_keys WHERE id=?`, req.APIKeyID).Scan(&accountID); err != nil {
							return err
						}
					}
				}
				if accountID == 0 || (balanceAccount != 0 && balanceAccount != accountID) {
					return fmt.Errorf("结算余额账户与请求不符: %s", req.RequestID)
				}
				balanceAccount = accountID
			} else {
				actual = 0
			}
		}

		// Only the current hold and unreserved funds can pay this request.
		// Copy per attempt so a rolled back transaction never changes retry data.
		if balanceAccount != 0 && actual > held {
			var available int64
			err := tx.QueryRowContext(ctx, "SELECT balance_micro FROM account_wallets WHERE account_id=? FOR UPDATE", balanceAccount).Scan(&available)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if extra := actual - held; extra > max(available, 0) {
				actual = held + max(available, 0)
				req.ErrorMessage = fmt.Sprintf("prepaid shortfall_micro=%d billed_micro=%d; %s", req.ChargedMicro-actual, req.ChargedMicro, req.ErrorMessage)
				if req.ErrorCode == "" {
					req.ErrorCode = "prepaid_shortfall"
				}
				req.ChargedMicro = actual
			}
		}
		for _, r := range list {
			if r.scope == domain.ScopeBalance {
				if _, err := tx.ExecContext(ctx,
					`UPDATE quota_reservations SET state = 1, closed_at = ? WHERE id = ?`, req.Now, r.id); err != nil {
					return err
				}
				continue
			}
			// 成本维度(global/site)按上游成本价，其余维度按对外售价
			actual := req.ChargedMicro
			if r.scope == domain.ScopeGlobal || r.scope == domain.ScopeSite {
				actual = req.CostMicro
			}
			if r.unit == domain.BudgetUnitTokens {
				// token 口径预算：按实际 total tokens 结算
				if _, err := tx.ExecContext(ctx,
					`UPDATE counters SET reserved_tokens = GREATEST(reserved_tokens - ?, 0), used_tokens = used_tokens + ?,
					 prompt_tokens = prompt_tokens + ?, completion_tokens = completion_tokens + ?,
					 cached_tokens = cached_tokens + ?, cache_write_tokens = cache_write_tokens + ?
					 WHERE scope = ? AND scope_id = ? AND period_key = ?`,
					r.amountTokens, req.TotalTokens, req.PromptTokens, req.CompletionTokens,
					req.CachedTokens, req.CacheWriteTokens, r.scope, r.scopeID, r.period); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx,
					`UPDATE quota_reservations SET state = 1, closed_at = ? WHERE id = ?`, req.Now, r.id); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE counters SET reserved_micro = reserved_micro - ?, used_micro = used_micro + ?,
				 prompt_tokens = prompt_tokens + ?, completion_tokens = completion_tokens + ?,
				 cached_tokens = cached_tokens + ?, cache_write_tokens = cache_write_tokens + ?
				 WHERE scope = ? AND scope_id = ? AND period_key = ?`,
				r.amount, actual, req.PromptTokens, req.CompletionTokens, req.CachedTokens, req.CacheWriteTokens,
				r.scope, r.scopeID, r.period); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE quota_reservations SET state = 1, closed_at = ? WHERE id = ?`, req.Now, r.id); err != nil {
				return err
			}
		}

		if balanceAccount != 0 && (held != 0 || actual > 0) {
			if err := settleBalanceReservation(ctx, tx, balanceAccount, held, actual, req.RequestID, req.APIKeyID); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx,
			`INSERT INTO usage_logs (request_id, account_id, api_key_id, binding_id, site_id, site_model_id,
			 endpoint, stream, requested_model, upstream_model, status_code, upstream_status, error_code, error_message,
			 prompt_tokens, completion_tokens, total_tokens, cached_tokens, cache_write_tokens, reasoning_tokens,
			 usage_estimated, cost_micro, charged_micro, latency_ms, ttft_ms, client_ip, created_at)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			req.RequestID, req.AccountID, req.APIKeyID, req.BindingID, req.SiteID, req.SiteModelID,
			req.Endpoint, b2i(req.Stream), truncate(req.RequestedModel, 191), truncate(req.UpstreamModel, 191), req.StatusCode, req.UpstreamStatus,
			truncate(req.ErrorCode, 64), truncate(req.ErrorMessage, 500),
			req.PromptTokens, req.CompletionTokens, req.TotalTokens, req.CachedTokens, req.CacheWriteTokens,
			req.ReasoningTokens, b2i(req.UsageEstimated), req.CostMicro, req.ChargedMicro, req.LatencyMs,
			req.TTFTMs, truncate(req.ClientIP, 64), req.Now); err != nil {
			return err
		}

		isErr := 0
		if req.StatusCode >= 400 || req.ErrorCode != "" {
			isErr = 1
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO usage_daily (day, account_id, api_key_id, binding_id, site_id, requests, errors,
			 prompt_tokens, completion_tokens, cached_tokens, cost_micro, charged_micro)
			 VALUES (?,?,?,?,?,1,?,?,?,?,?,?)
			 ON DUPLICATE KEY UPDATE
			   requests = requests + 1,
			   errors = errors + ?,
			   prompt_tokens = prompt_tokens + ?,
			   completion_tokens = completion_tokens + ?,
			   cached_tokens = cached_tokens + ?,
			   cost_micro = cost_micro + ?,
			   charged_micro = charged_micro + ?`,
			day, req.AccountID, req.APIKeyID, req.BindingID, req.SiteID, isErr,
			req.PromptTokens, req.CompletionTokens, req.CachedTokens, req.CostMicro, req.ChargedMicro,
			isErr, req.PromptTokens, req.CompletionTokens, req.CachedTokens, req.CostMicro, req.ChargedMicro); err != nil {
			return err
		}
		if req.Snapshot != nil {
			data, err := json.Marshal(req.Snapshot)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO billing_snapshots(request_id,price_data,cost_known) VALUES(?,?,?)", req.RequestID, string(data), req.Snapshot.KnownCost()); err != nil {
				return err
			}
		}
		if req.Stream {
			if _, err := tx.ExecContext(ctx, "DELETE FROM settle_retries WHERE request_id=?", req.RequestID); err != nil {
				return err
			}
		}
		collected = req.ChargedMicro
		return nil
	})
	if err != nil && IsDuplicate(err) {
		// A duplicate snapshot alone does not prove that the usage log committed.
		if e := s.db.QueryRowContext(ctx, "SELECT charged_micro FROM usage_logs WHERE request_id=?", req.RequestID).Scan(&collected); e == nil {
			err = nil
		}
	}
	if err == nil {
		req.ChargedMicro = collected
	}
	return err
}

// ReleaseReservations 释放某次请求所有尚未结算的预授权（不做结算、不写日志）。
// 用于“换下一个上游重试”或请求中途失败时把预授权还回去。
func (s *Store) ReleaseReservations(ctx context.Context, requestID string) error {
	_, err := s.releaseRequest(ctx, requestID, nil)
	return err
}

const staleReservation = `(expires_at <= UTC_TIMESTAMP(3) OR (expires_at IS NULL AND created_at < ?)) AND NOT EXISTS (SELECT 1 FROM settle_retries sr WHERE sr.request_id = quota_reservations.request_id)`

func (s *Store) releaseRequest(ctx context.Context, requestID string, olderThan *time.Time) (int64, error) {
	var total int64
	err := s.txRetry(ctx, func(tx *sql.Tx) error {
		total = 0
		query := "SELECT id, scope, scope_id, period_key, amount_micro, unit, amount_tokens FROM quota_reservations WHERE request_id=? AND state=0"
		args := []any{requestID}
		if olderThan != nil {
			query += " AND " + staleReservation
			args = append(args, *olderThan)
		}
		rows, err := tx.QueryContext(ctx, query+" ORDER BY (scope='wallet'),scope,scope_id,period_key FOR UPDATE", args...)
		if err != nil {
			return err
		}
		type resv struct {
			id           int64
			scope        string
			scopeID      int64
			period       string
			amount       int64
			unit         string
			amountTokens int64
		}
		var list []resv
		for rows.Next() {
			var r resv
			if err := rows.Scan(&r.id, &r.scope, &r.scopeID, &r.period, &r.amount, &r.unit, &r.amountTokens); err != nil {
				rows.Close()
				return err
			}
			list = append(list, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		total = int64(len(list))
		for _, r := range list {
			if r.scope == domain.ScopeBalance {
				if err := releaseBalanceReservation(ctx, tx, r.scopeID, r.amount, requestID); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx,
					`UPDATE quota_reservations SET state = 2, closed_at = NOW(3) WHERE id = ?`, r.id); err != nil {
					return err
				}
				continue
			}
			if r.unit == domain.BudgetUnitTokens {
				if _, err := tx.ExecContext(ctx,
					`UPDATE counters SET reserved_tokens = GREATEST(reserved_tokens - ?, 0)
					 WHERE scope = ? AND scope_id = ? AND period_key = ?`,
					r.amountTokens, r.scope, r.scopeID, r.period); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx,
					`UPDATE quota_reservations SET state = 2, closed_at = NOW(3) WHERE id = ?`, r.id); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE counters SET reserved_micro = GREATEST(reserved_micro - ?, 0)
				 WHERE scope = ? AND scope_id = ? AND period_key = ?`, r.amount, r.scope, r.scopeID, r.period); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE quota_reservations SET state = 2, closed_at = NOW(3) WHERE id = ?`, r.id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

// ReleaseStaleReservations finds candidates without locking the whole scan,
// then rechecks expiration and pending settlement inside each transaction.
func (s *Store) ReleaseStaleReservations(ctx context.Context, olderThan time.Time) (int64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT request_id FROM quota_reservations WHERE state=0 AND "+staleReservation+" LIMIT 100", olderThan)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var total int64
	for _, id := range ids {
		n, err := s.releaseRequest(ctx, id, &olderThan)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// settleBalanceReservation 结算预付费预授权：已预扣 amount，实际扣 actual，
// 差额（amount - actual）退回余额，并写一条 usage 账本（含余额快照）。
func settleBalanceReservation(ctx context.Context, tx *sql.Tx, accountID, amount, actual int64, requestID string, keyID int64) error {
	if actual <= 0 {
		return releaseBalanceReservation(ctx, tx, accountID, amount, requestID)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO account_wallets (account_id) VALUES (?) ON DUPLICATE KEY UPDATE account_id=account_id`, accountID); err != nil {
		return err
	}
	refund := amount - actual
	if _, err := tx.ExecContext(ctx,
		`UPDATE account_wallets SET balance_micro = balance_micro + ? WHERE account_id = ?`, refund, accountID); err != nil {
		return err
	}
	var balanceAfter int64
	if err := tx.QueryRowContext(ctx,
		`SELECT balance_micro FROM account_wallets WHERE account_id = ?`, accountID).Scan(&balanceAfter); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO account_ledger (account_id, key_id, delta_micro, balance_after_micro, reason, ref_request_id) VALUES (?,?,?,?,?,?)`,
		accountID, keyID, -actual, balanceAfter, LedgerReasonUsage, requestID)
	return err
}

// releaseBalanceReservation 退回冻结资金；预扣未入账，释放也不记收入流水。
func releaseBalanceReservation(ctx context.Context, tx *sql.Tx, accountID, amount int64, _ string) error {
	_, err := tx.ExecContext(ctx, `UPDATE account_wallets SET balance_micro = balance_micro + ? WHERE account_id = ?`, amount, accountID)
	return err
}

// PeriodKey total -> "*", day -> 2006-01-02, month -> 2006-01
func PeriodKey(period string, t time.Time) string {
	switch period {
	case domain.PeriodDay:
		return t.Format("2006-01-02")
	case domain.PeriodMonth:
		return t.Format("2006-01")
	default:
		return "*"
	}
}

func truncate(s string, n int) string {
	s = strings.ToValidUTF8(s, "�")
	for i := range s {
		if n <= 0 {
			return s[:i]
		}
		n--
	}
	return s
}
