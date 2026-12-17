package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"modles/internal/domain"
)

const keyCols = `k.id, k.account_id, k.name, k.key_prefix, k.key_last4, k.key_hash, k.enabled,k.admin_disabled, k.expires_at,
	k.allowed_all_bindings, k.rpm_limit, k.tpm_limit, COALESCE(b.prepaid, 0),
	k.last_used_at, k.created_at, k.updated_at, COALESCE(a.name,'')`

const keyJoins = ` LEFT JOIN accounts a ON a.id = k.account_id LEFT JOIN account_wallets b ON b.account_id = k.account_id`

func scanKey(sc interface{ Scan(...any) error }) (*domain.APIKey, error) {
	var k domain.APIKey
	var exp, last sql.NullTime
	if err := sc.Scan(&k.ID, &k.AccountID, &k.Name, &k.KeyPrefix, &k.KeyLast4, &k.KeyHash, &k.Enabled, &k.AdminDisabled, &exp,
		&k.AllowedAllBindings, &k.RPMLimit, &k.TPMLimit, &k.AccountPrepaid,
		&last, &k.CreatedAt, &k.UpdatedAt, &k.AccountName); err != nil {
		return nil, err
	}
	if exp.Valid {
		t := exp.Time
		k.ExpiresAt = &t
	}
	if last.Valid {
		t := last.Time
		k.LastUsedAt = &t
	}
	return &k, nil
}

func (s *Store) CreateKey(ctx context.Context, k *domain.APIKey, bindingIDs []int64) error {
	return s.createKey(ctx, k, bindingIDs, false)
}

const CustomerKeyLimit = 20

var ErrKeyManaged = errors.New("账户已停用或存在管理员管控的密钥，请联系管理员")
var ErrKeyLimit = errors.New("已达到自助创建密钥数量上限")

// Serialize self-service changes per account. A managed key cannot be
// removed and replaced by an unrestricted key.
func guardCustomerKeys(ctx context.Context, tx *sql.Tx, accountID, deleteID int64) error {
	var status int
	if err := tx.QueryRowContext(ctx, "SELECT status FROM accounts WHERE id=? FOR UPDATE", accountID).Scan(&status); err != nil {
		return err
	}
	if status != 1 {
		return ErrKeyManaged
	}
	rows, err := tx.QueryContext(ctx, `SELECT k.id, (k.admin_disabled OR k.rpm_limit>0 OR k.tpm_limit>0 OR NOT k.allowed_all_bindings OR
 EXISTS (SELECT 1 FROM budgets b WHERE b.scope='key' AND b.scope_id=k.id AND b.enabled=1))
 FROM api_keys k WHERE k.account_id=? ORDER BY k.id FOR UPDATE`, accountID)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	found := false
	for rows.Next() {
		var id int64
		var managed bool
		if err := rows.Scan(&id, &managed); err != nil {
			return err
		}
		count++
		if id == deleteID {
			found = true
		}
		if managed && (deleteID == 0 || id == deleteID) {
			return ErrKeyManaged
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if deleteID != 0 && !found {
		return ErrNotFound
	}
	if deleteID == 0 && count >= CustomerKeyLimit {
		return ErrKeyLimit
	}
	return nil
}

func (s *Store) CreateCustomerKey(ctx context.Context, k *domain.APIKey) error {
	return s.createKey(ctx, k, nil, true)
}
func (s *Store) createKey(ctx context.Context, k *domain.APIKey, bindingIDs []int64, customer bool) error {
	err := s.txRetry(ctx, func(tx *sql.Tx) error {
		if customer {
			if err := guardCustomerKeys(ctx, tx, k.AccountID, 0); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO api_keys (account_id, name, key_prefix, key_last4, key_hash, enabled, expires_at,
			 allowed_all_bindings, rpm_limit, tpm_limit,admin_disabled) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?,?)`,
			k.AccountID, k.Name, k.KeyPrefix, k.KeyLast4, k.KeyHash, b2i(k.Enabled), nullTime(k.ExpiresAt),
			b2i(k.AllowedAllBindings), k.RPMLimit, k.TPMLimit, k.AdminDisabled)
		if err != nil {
			return err
		}
		k.ID, _ = res.LastInsertId()
		for _, bid := range bindingIDs {
			if _, err := tx.ExecContext(ctx, `INSERT IGNORE INTO api_key_bindings (api_key_id, binding_id) VALUES (?, ?)`, k.ID, bid); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.db.QueryRowContext(ctx, `SELECT created_at, updated_at FROM api_keys WHERE id = ?`, k.ID).Scan(&k.CreatedAt, &k.UpdatedAt)
}

func (s *Store) UpdateKey(ctx context.Context, k *domain.APIKey, bindingIDs []int64, replaceBindings bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`UPDATE api_keys SET name=?, enabled=?, expires_at=?, allowed_all_bindings=?, rpm_limit=?, tpm_limit=?,admin_disabled=? WHERE id=?`,
			k.Name, b2i(k.Enabled), nullTime(k.ExpiresAt), b2i(k.AllowedAllBindings), k.RPMLimit, k.TPMLimit, k.AdminDisabled, k.ID); err != nil {
			return err
		}
		if replaceBindings {
			if _, err := tx.ExecContext(ctx, `DELETE FROM api_key_bindings WHERE api_key_id = ?`, k.ID); err != nil {
				return err
			}
			for _, bid := range bindingIDs {
				if _, err := tx.ExecContext(ctx, `INSERT IGNORE INTO api_key_bindings (api_key_id, binding_id) VALUES (?, ?)`, k.ID, bid); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (s *Store) DeleteKey(ctx context.Context, id int64) error { return s.deleteKey(ctx, id, 0) }
func (s *Store) DeleteCustomerKey(ctx context.Context, id, accountID int64) error {
	if accountID <= 0 {
		return ErrKeyManaged
	}
	return s.deleteKey(ctx, id, accountID)
}
func (s *Store) deleteKey(ctx context.Context, id, accountID int64) error {
	return s.txRetry(ctx, func(tx *sql.Tx) error {
		if accountID != 0 {
			if err := guardCustomerKeys(ctx, tx, accountID, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM api_key_bindings WHERE api_key_id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ?`, id)
		return err
	})
}

func (s *Store) GetKey(ctx context.Context, id int64) (*domain.APIKey, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+keyCols+` FROM api_keys k`+keyJoins+` WHERE k.id = ?`, id)
	k, err := scanKey(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	ids, err := s.KeyBindingIDs(ctx, k.ID)
	if err != nil {
		return nil, err
	}
	k.BindingIDs = ids
	return k, nil
}

func (s *Store) KeyBindingIDs(ctx context.Context, keyID int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT binding_id FROM api_key_bindings WHERE api_key_id = ? ORDER BY binding_id`, keyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ListKeys 列出 Key，accountID>0 时只返回该账户的。
func (s *Store) ListKeys(ctx context.Context, accountID int64, keyword string) ([]domain.APIKey, error) {
	q := `SELECT ` + keyCols + ` FROM api_keys k` + keyJoins
	where := []string{}
	args := []any{}
	if accountID > 0 {
		where = append(where, `k.account_id = ?`)
		args = append(args, accountID)
	}
	if keyword != "" {
		where = append(where, `(k.name LIKE ? OR k.key_prefix LIKE ?)`)
		kw := "%" + keyword + "%"
		args = append(args, kw, kw)
	}
	if len(where) > 0 {
		q += ` WHERE ` + joinAnd(where)
	}
	q += ` ORDER BY k.id DESC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.APIKey{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		ids, err := s.KeyBindingIDs(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].BindingIDs = ids
	}
	return out, nil
}

// GetKeyByHash 供 relay 鉴权使用，同时返回账户状态。
func (s *Store) GetKeyByHash(ctx context.Context, hash string) (*domain.APIKey, int, error) {
	if hash == "" {
		return nil, 0, ErrNotFound
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT `+keyCols+`, COALESCE(a.status, 0),COALESCE(g.rate_bp,10000),a.access_policy FROM api_keys k`+keyJoins+` LEFT JOIN account_pricing ap ON ap.account_id=k.account_id LEFT JOIN pricing_groups g ON g.id=ap.group_id WHERE k.key_hash = ?`, hash)
	var k domain.APIKey
	var exp, last sql.NullTime
	var accountStatus int
	if err := row.Scan(&k.ID, &k.AccountID, &k.Name, &k.KeyPrefix, &k.KeyLast4, &k.KeyHash, &k.Enabled, &k.AdminDisabled, &exp,
		&k.AllowedAllBindings, &k.RPMLimit, &k.TPMLimit, &k.AccountPrepaid,
		&last, &k.CreatedAt, &k.UpdatedAt, &k.AccountName, &accountStatus, &k.RateBP, &k.Policy); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, ErrNotFound
		}
		return nil, 0, err
	}
	if exp.Valid {
		t := exp.Time
		k.ExpiresAt = &t
	}
	if last.Valid {
		t := last.Time
		k.LastUsedAt = &t
	}
	if !k.AllowedAllBindings {
		ids, err := s.KeyBindingIDs(ctx, k.ID)
		if err != nil {
			return nil, 0, err
		}
		k.BindingIDs = ids
	}
	return &k, accountStatus, nil
}

func (s *Store) TouchKeyUsed(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, at, id)
	return err
}

func joinAnd(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += " AND "
		}
		out += p
	}
	return out
}
