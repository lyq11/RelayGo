package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"modles/internal/domain"
)

// RegisterCustomer creates a separate prepaid wallet, with no initial credit.
func (s *Store) RegisterCustomer(ctx context.Context, username, email, hash string) error {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	return s.txRetry(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "INSERT INTO accounts(name,slug,status,note) VALUES(?,?,1,'')", username, "customer-"+hex.EncodeToString(nonce[:]))
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO account_wallets(account_id,prepaid) VALUES (?,1)", id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO console_users(username,email,password_hash,role,account_id,status) VALUES(?,?,?,?,?,1)", username, email, hash, domain.RoleAccount, id)
		return err
	})
}
