package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"modles/internal/domain"
)

// ============================ 账户预付费余额与账本 ============================

// balanceColumns 余额相关常量。
const (
	LedgerReasonTopUp  = "topup"  // 充值
	LedgerReasonAdjust = "adjust" // 人工调整
	LedgerReasonUsage  = "usage"  // 用量扣费
	LedgerReasonRefund = "refund" // 历史预授权退款，保留读取兼容
)

// BalanceExceededError 表示预付费余额不足以覆盖本次预授权。
type BalanceExceededError struct {
	AccountID int64
	Balance   int64
	Need      int64
}

func (e *BalanceExceededError) Error() string {
	return "预付费余额不足"
}

// GetAccountBalance 读取账户 当前余额（无记录视为 0）。
func (s *Store) GetAccountBalance(ctx context.Context, accountID int64) (int64, error) {
	var balance int64
	err := s.db.QueryRowContext(ctx, `SELECT balance_micro FROM account_wallets WHERE account_id = ?`, accountID).Scan(&balance)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return balance, err
}

// TopUpAccount 给账户 充值/调整余额并写账本（同一事务）。
// deltaMicro 为正=入账，为负=扣减；扣减后余额不得为负。
func (s *Store) TopUpAccount(ctx context.Context, accountID, deltaMicro int64, reason, note, actor string) (*domain.LedgerEntry, int64, error) {
	if deltaMicro == 0 {
		return nil, 0, errors.New("金额不能为 0")
	}
	if reason == "" {
		if deltaMicro > 0 {
			reason = LedgerReasonTopUp
		} else {
			reason = LedgerReasonAdjust
		}
	}
	var entry *domain.LedgerEntry
	var balanceAfter int64
	err := s.txRetry(ctx, func(tx *sql.Tx) error {
		var err error
		entry, err = creditWalletTx(ctx, tx, accountID, deltaMicro, reason, note, actor)
		if err == nil {
			balanceAfter = entry.BalanceAfterMicro
		}
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return entry, balanceAfter, nil
}

func creditWalletTx(ctx context.Context, tx *sql.Tx, accountID, deltaMicro int64, reason, note, actor string) (*domain.LedgerEntry, error) {
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO account_wallets (account_id) VALUES (?) ON DUPLICATE KEY UPDATE account_id=account_id`, accountID); err != nil {
		return nil, err
	}
	var balance int64
	if err := tx.QueryRowContext(ctx,
		`SELECT balance_micro FROM account_wallets WHERE account_id = ? FOR UPDATE`, accountID).Scan(&balance); err != nil {
		return nil, err
	}
	// An outstanding hold may be refunded in full. Keep headroom for it.
	var held int64
	if deltaMicro > 0 {
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(amount_micro),0) FROM quota_reservations WHERE scope=? AND scope_id=? AND state=0", domain.ScopeBalance, accountID).Scan(&held); err != nil {
			return nil, err
		}
	}
	if deltaMicro > 0 && balance > math.MaxInt64-deltaMicro-held {
		return nil, errors.New("余额超出可表示范围")
	}
	newBalance := balance + deltaMicro
	if deltaMicro < 0 && (balance < 0 || newBalance < 0) {
		return nil, &BalanceExceededError{AccountID: accountID, Balance: balance, Need: deltaMicro}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE account_wallets SET balance_micro = ? WHERE account_id = ?`, newBalance, accountID); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO account_ledger (account_id, delta_micro, balance_after_micro, reason, note, actor) VALUES (?,?,?,?,?,?)`,
		accountID, deltaMicro, newBalance, reason, truncate(note, 250), truncate(actor, 60))
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()

	entry := &domain.LedgerEntry{
		ID: id, AccountID: accountID, DeltaMicro: deltaMicro, BalanceAfterMicro: newBalance,
		Reason: reason, Note: note, Actor: actor, CreatedAt: time.Now(),
	}
	return entry, nil
}

// ListAccountLedger 分页查询某个账户 的账本（按 id 倒序）。
func (s *Store) ListAccountLedger(ctx context.Context, accountID int64, page, pageSize int) ([]domain.LedgerEntry, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM account_ledger WHERE account_id = ?`, accountID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT l.id, l.account_id, l.key_id, l.legacy_key_snapshot, l.delta_micro, l.balance_after_micro, l.reason, l.ref_request_id, l.note, l.actor, l.created_at,
		        COALESCE(k.name, '')
		 FROM account_ledger l LEFT JOIN api_keys k ON k.id = l.key_id
		 WHERE l.account_id = ? ORDER BY l.id DESC LIMIT ? OFFSET ?`,
		accountID, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []domain.LedgerEntry{}
	for rows.Next() {
		var e domain.LedgerEntry
		if err := rows.Scan(&e.ID, &e.AccountID, &e.KeyID, &e.LegacyKeySnapshot, &e.DeltaMicro, &e.BalanceAfterMicro, &e.Reason,
			&e.RefRequestID, &e.Note, &e.Actor, &e.CreatedAt, &e.KeyName); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}
