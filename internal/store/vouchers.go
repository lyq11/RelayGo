package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"modles/internal/domain"
	"strings"
	"time"
)

var ErrVoucherUnavailable = errors.New("兑换码无效、已使用、已过期或已作废")

type Voucher struct {
	ID                    int64
	Suffix, Issuer, State string
	AmountMicro           int64
	CreatedAt             time.Time
	ExpiresAt, RedeemedAt *time.Time
	AccountID, LedgerID   *int64
}

func (s *Store) IssueVouchers(ctx context.Context, amount int64, count, days int, actor string) ([]string, error) {
	if amount <= 0 || count < 1 || count > 100 || days < 0 || days > 3650 {
		return nil, errors.New("兑换码参数不合法")
	}
	codes := make([]string, count)
	for i := range codes {
		var buf [16]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return nil, err
		}
		codes[i] = "FY-" + strings.ToUpper(hex.EncodeToString(buf[:]))
	}
	err := s.txRetry(ctx, func(tx *sql.Tx) error {
		for _, code := range codes {
			hash := sha256.Sum256([]byte(code))
			if _, err := tx.ExecContext(ctx, "INSERT INTO vouchers(digest,suffix,amount_micro,issuer,expires_at) VALUES(?,?,?,?,IF(?=0,NULL,DATE_ADD(NOW(),INTERVAL ? DAY)))", hash[:], code[len(code)-6:], amount, actor, days, days); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

func (s *Store) RedeemVoucher(ctx context.Context, code string, account int64, actor string) (*domain.LedgerEntry, error) {
	hash := sha256.Sum256([]byte(strings.ToUpper(strings.TrimSpace(code))))
	var entry *domain.LedgerEntry
	err := s.txRetry(ctx, func(tx *sql.Tx) error {
		var id, amount int64
		err := tx.QueryRowContext(ctx, "SELECT id,amount_micro FROM vouchers WHERE digest=? FOR UPDATE", hash[:]).Scan(&id, &amount)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrVoucherUnavailable
		}
		if err != nil {
			return err
		}
		if amount <= 0 {
			return ErrVoucherUnavailable
		}
		var status int
		if err = tx.QueryRowContext(ctx, "SELECT status FROM accounts WHERE id=? FOR UPDATE", account).Scan(&status); err != nil {
			return err
		}
		if status != 1 {
			return ErrVoucherUnavailable
		}
		result, err := tx.ExecContext(ctx, "UPDATE vouchers SET redeemed_at=NOW(),account_id=? WHERE id=? AND redeemed_at IS NULL AND voided_at IS NULL AND (expires_at IS NULL OR expires_at>NOW())", account, id)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrVoucherUnavailable
		}
		entry, err = creditWalletTx(ctx, tx, account, amount, LedgerReasonTopUp, fmt.Sprintf("兑换码充值 #%d", id), actor)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE vouchers SET ledger_id=? WHERE id=?", entry.ID, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return entry, nil
}

func (s *Store) VoidVoucher(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, "UPDATE vouchers SET voided_at=NOW() WHERE id=? AND redeemed_at IS NULL AND voided_at IS NULL AND (expires_at IS NULL OR expires_at>NOW())", id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrVoucherUnavailable
	}
	return nil
}

func (s *Store) Vouchers(ctx context.Context, page int64) ([]Voucher, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,suffix,amount_micro,issuer,created_at,expires_at,redeemed_at,account_id,ledger_id,CASE WHEN redeemed_at IS NOT NULL THEN '已兑换' WHEN voided_at IS NOT NULL THEN '已作废' WHEN expires_at<=NOW() THEN '已过期' ELSE '未使用' END FROM vouchers ORDER BY id DESC LIMIT 21 OFFSET ?", (page-1)*20)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Voucher{}
	for rows.Next() {
		var v Voucher
		if err := rows.Scan(&v.ID, &v.Suffix, &v.AmountMicro, &v.Issuer, &v.CreatedAt, &v.ExpiresAt, &v.RedeemedAt, &v.AccountID, &v.LedgerID, &v.State); err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}
