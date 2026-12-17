package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"modles/internal/domain"
)

// ============================ accounts ============================

func (s *Store) CreateAccount(ctx context.Context, a *domain.Account) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO accounts (name,slug,status,note,access_policy) VALUES (?,?,?,?,?)`, a.Name, a.Slug, a.Status, a.Note, a.Policy)
		if err != nil {
			return err
		}
		a.ID, _ = res.LastInsertId()
		if a.Prepaid {
			if _, err := tx.ExecContext(ctx, `INSERT INTO account_wallets(account_id,prepaid) VALUES (?,1)`, a.ID); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, `SELECT created_at,updated_at FROM accounts WHERE id=?`, a.ID).Scan(&a.CreatedAt, &a.UpdatedAt)
	})
}

func (s *Store) UpdateAccount(ctx context.Context, a *domain.Account) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET name=?,slug=?,status=?,note=?,access_policy=? WHERE id=?`, a.Name, a.Slug, a.Status, a.Note, a.Policy, a.ID); err != nil {
			return err
		}
		if !a.Prepaid {
			_, err := tx.ExecContext(ctx, `UPDATE account_wallets SET prepaid=0 WHERE account_id=?`, a.ID)
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO account_wallets(account_id,prepaid) VALUES (?,1) ON DUPLICATE KEY UPDATE prepaid=1`, a.ID)
		return err
	})
}

func (s *Store) DeleteAccount(ctx context.Context, id int64) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM api_keys WHERE account_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrInUse("该账户下还有 API Key，无法删除")
	}
	var u int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM console_users WHERE account_id = ?`, id).Scan(&u); err != nil {
		return err
	}
	if u > 0 {
		return ErrInUse("该账户下还有控制台用户，无法删除")
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM account_wallets WHERE account_id=?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrInUse("该账户已有钱包，请停用账户以保留结算和账本")
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, id)
	return err
}

func (s *Store) GetAccount(ctx context.Context, id int64) (*domain.Account, error) {
	var a domain.Account
	err := s.db.QueryRowContext(ctx,
		`SELECT a.id,a.access_policy,a.name,a.slug,a.status,a.note,a.created_at,a.updated_at,COALESCE(w.prepaid,0),COALESCE(w.balance_micro,0) FROM accounts a LEFT JOIN account_wallets w ON w.account_id=a.id WHERE a.id = ?`, id).
		Scan(&a.ID, &a.Policy, &a.Name, &a.Slug, &a.Status, &a.Note, &a.CreatedAt, &a.UpdatedAt, &a.Prepaid, &a.BalanceMicro)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &a, nil
}

func (s *Store) ListAccounts(ctx context.Context, keyword string) ([]domain.Account, error) {
	q := `SELECT a.id,a.access_policy,a.name,a.slug,a.status,a.note,a.created_at,a.updated_at,COALESCE(w.prepaid,0),COALESCE(w.balance_micro,0) FROM accounts a LEFT JOIN account_wallets w ON w.account_id=a.id`
	args := []any{}
	if keyword != "" {
		q += ` WHERE (name LIKE ? OR slug LIKE ?)`
		kw := "%" + keyword + "%"
		args = append(args, kw, kw)
	}
	q += ` ORDER BY a.id DESC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Account{}
	for rows.Next() {
		var a domain.Account
		if err := rows.Scan(&a.ID, &a.Policy, &a.Name, &a.Slug, &a.Status, &a.Note, &a.CreatedAt, &a.UpdatedAt, &a.Prepaid, &a.BalanceMicro); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ============================ console_users ============================

const userCols = `u.id,u.session_version, u.username, COALESCE(u.email,''), u.password_hash, u.role, u.account_id, u.status, u.last_login_at, u.created_at, u.updated_at, COALESCE(a.name, '')`

func scanUser(sc interface{ Scan(...any) error }) (*domain.ConsoleUser, error) {
	var u domain.ConsoleUser
	var accountID sql.NullInt64
	var lastLogin sql.NullTime
	if err := sc.Scan(&u.ID, &u.SessionVersion, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &accountID, &u.Status, &lastLogin, &u.CreatedAt, &u.UpdatedAt, &u.AccountName); err != nil {
		return nil, err
	}
	if accountID.Valid {
		v := accountID.Int64
		u.AccountID = &v
	}
	if lastLogin.Valid {
		t := lastLogin.Time
		u.LastLoginAt = &t
	}
	return &u, nil
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*domain.ConsoleUser, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+userCols+` FROM console_users u LEFT JOIN accounts a ON a.id = u.account_id WHERE u.username = ?`, username)
	u, err := scanUser(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return u, nil
}

func (s *Store) GetUser(ctx context.Context, id int64) (*domain.ConsoleUser, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+userCols+` FROM console_users u LEFT JOIN accounts a ON a.id = u.account_id WHERE u.id = ?`, id)
	u, err := scanUser(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return u, nil
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM console_users`).Scan(&n)
	return n, err
}

func (s *Store) ListUsers(ctx context.Context) ([]domain.ConsoleUser, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+userCols+` FROM console_users u LEFT JOIN accounts a ON a.id = u.account_id ORDER BY u.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ConsoleUser{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

func (s *Store) CreateUser(ctx context.Context, u *domain.ConsoleUser) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO console_users (username,email, password_hash, role, account_id, status) VALUES (?,NULLIF(?,''), ?, ?, ?, ?)`,
		u.Username, u.Email, u.PasswordHash, u.Role, nullInt64(u.AccountID), u.Status)
	if err != nil {
		return err
	}
	u.ID, _ = res.LastInsertId()
	return s.db.QueryRowContext(ctx, `SELECT created_at, updated_at FROM console_users WHERE id = ?`, u.ID).Scan(&u.CreatedAt, &u.UpdatedAt)
}

func (s *Store) UpdateUser(ctx context.Context, u *domain.ConsoleUser, newPasswordHash string) error {
	if newPasswordHash != "" {
		_, err := s.db.ExecContext(ctx,
			`UPDATE console_users SET session_version=session_version+1, username = ?, email=NULLIF(?,''), role = ?, account_id = ?, status = ?, password_hash = ? WHERE id = ?`,
			u.Username, u.Email, u.Role, nullInt64(u.AccountID), u.Status, newPasswordHash, u.ID)
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE console_users SET session_version=session_version+1, username = ?, email=NULLIF(?,''), role = ?, account_id = ?, status = ? WHERE id = ?`,
		u.Username, u.Email, u.Role, nullInt64(u.AccountID), u.Status, u.ID)
	return err
}

func (s *Store) UpdateUserPassword(ctx context.Context, id int64, hash string, version int64) error {
	result, err := s.db.ExecContext(ctx, `UPDATE console_users SET password_hash=?,session_version=session_version+1 WHERE id=? AND session_version=?`, hash, id, version)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) TouchUserLogin(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE console_users SET last_login_at = ? WHERE id = ?`, at, id)
	return err
}

func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM console_users WHERE id = ?`, id)
	return err
}

// ErrInUse 表示资源被占用，无法删除。
type ErrInUse string

func (e ErrInUse) Error() string { return string(e) }

func IsDuplicate(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate entry") || strings.Contains(msg, "duplicate key")
}
