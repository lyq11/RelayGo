package store

import (
	"context"
	"database/sql"
	"fmt"
)

const accountWalletMigration = "0008_account_wallet.sql"

// Run after the restartable DDL. Funds, holds and the version marker commit together.
// All legacy writers must be stopped before this migration runs.
func migrateAccountWallet(ctx context.Context, conn *sql.Conn) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, check := range []struct{ label, query string }{
		{"旧余额", `SELECT COUNT(*) FROM key_balances b LEFT JOIN api_keys k ON k.id=b.key_id LEFT JOIN accounts a ON a.id=k.account_id WHERE b.balance_micro<>0 AND a.id IS NULL`},
		{"旧冻结", `SELECT COUNT(*) FROM quota_reservations r LEFT JOIN api_keys k ON k.id=r.scope_id LEFT JOIN accounts a ON a.id=k.account_id WHERE r.scope='balance' AND r.state=0 AND a.id IS NULL`},
		{"旧补偿", `SELECT COUNT(*) FROM settle_retries q LEFT JOIN api_keys k ON k.id=JSON_EXTRACT(q.payload,'$.APIKeyID') LEFT JOIN accounts a ON a.id=COALESCE(NULLIF(JSON_EXTRACT(q.payload,'$.AccountID'),0),k.account_id) WHERE JSON_EXTRACT(q.payload,'$.Prepaid')=TRUE AND JSON_EXTRACT(q.payload,'$.ChargedMicro')>0 AND (a.id IS NULL OR (k.id IS NOT NULL AND k.account_id<>a.id))`},
	} {
		var n int64
		if err := tx.QueryRowContext(ctx, check.query).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("账户钱包迁移停止：%s有 %d 条归属不明，请先对账", check.label, n)
		}
	}
	for _, stmt := range []string{
		`INSERT INTO account_wallets(account_id,balance_micro,prepaid) SELECT a.id,COALESCE(SUM(b.balance_micro),0),MAX(k.prepaid) FROM accounts a JOIN api_keys k ON k.account_id=a.id LEFT JOIN key_balances b ON b.key_id=k.id GROUP BY a.id HAVING MAX(k.prepaid)<>0 OR COUNT(b.key_id)>0`,
		`INSERT INTO account_ledger(account_id,key_id,delta_micro,balance_after_micro,reason,ref_request_id,note,actor,created_at,legacy_key_snapshot) SELECT a.id,l.key_id,l.delta_micro,l.balance_after_micro,l.reason,l.ref_request_id,l.note,l.actor,l.created_at,1 FROM ledger l JOIN api_keys k ON k.id=l.key_id JOIN accounts a ON a.id=k.account_id ORDER BY l.id`,
		`UPDATE settle_retries q JOIN api_keys k ON k.id=JSON_EXTRACT(q.payload,'$.APIKeyID') JOIN accounts a ON a.id=k.account_id SET q.payload=JSON_SET(q.payload,'$.AccountID',a.id) WHERE COALESCE(JSON_EXTRACT(q.payload,'$.AccountID'),0)=0`,
		`UPDATE quota_reservations r JOIN api_keys k ON k.id=r.scope_id SET r.scope='wallet',r.scope_id=k.account_id WHERE r.scope='balance' AND r.state=0`,
		`INSERT INTO schema_migrations(version) VALUES ('0008_account_wallet.sql')`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}
