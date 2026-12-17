package main

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"modles/internal/store"
	"modles/migrations"
)

// Requires a separate, empty disposable database. Never clears an existing schema.
func TestUpgradeLegacyWalletWithPendingSettlements(t *testing.T) {
	dsn := os.Getenv("MODLES_WALLET_MIGRATION_TEST_DSN")
	if dsn == "" {
		t.Skip("set MODLES_WALLET_MIGRATION_TEST_DSN to a separate empty test database")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || !strings.HasPrefix(cfg.DBName, "modles_test_") {
		t.Fatal("migration test requires a modles_test_ database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, err := store.Open(ctx, dsn, 2, 2, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, err := db.ExecContext(ctx, q, args...); must(err) }
	count := func(want int64, q string, args ...any) {
		t.Helper()
		var n int64
		must(db.QueryRowContext(ctx, q, args...).Scan(&n))
		if n != want {
			t.Fatalf("got %d want %d: %s", n, want, q)
		}
	}
	balance := func(want int64) {
		t.Helper()
		n, err := st.GetAccountBalance(ctx, 71)
		must(err)
		if n != want {
			t.Fatalf("balance=%d want %d", n, want)
		}
	}
	count(0, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()`)
	exec(`CREATE TABLE schema_migrations (version VARCHAR(191) NOT NULL PRIMARY KEY, applied_at DATETIME(3) DEFAULT CURRENT_TIMESTAMP(3)) ENGINE=InnoDB`)
	entries, err := migrations.FS.ReadDir(".")
	must(err)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".sql") || name > "0007_reservation_expiry.sql" {
			continue
		}
		body, err := migrations.FS.ReadFile(name)
		must(err)
		for _, stmt := range store.SplitStatements(string(body)) {
			exec(stmt)
		}
		exec(`INSERT INTO schema_migrations(version) VALUES (?)`, name)
	}
	exec(`INSERT INTO accounts(id,name,slug) VALUES (71,'old','old'),(72,'other','other')`)
	exec(`INSERT INTO api_keys(id,account_id,name,key_hash,prepaid) VALUES (81,71,'a',REPEAT('a',64),1),(82,71,'b',REPEAT('b',64),0),(83,72,'c',REPEAT('c',64),1)`)
	exec(`INSERT INTO key_balances(key_id,balance_micro) VALUES (81,700),(82,500),(83,55)`)
	exec(`INSERT INTO ledger(key_id,delta_micro,balance_after_micro,reason) VALUES (81,1000,1000,'topup'),(82,500,500,'topup')`)
	exec(`INSERT INTO quota_reservations(request_id,scope,scope_id,period_key,amount_micro,created_at) VALUES ('legacy-held','balance',81,'*',200,NOW()-INTERVAL 1 DAY),('legacy-orphan','balance',81,'*',100,NOW()-INTERVAL 1 DAY)`)
	// Exercise both generations of retry records: implicit prepaid with a hold,
	// and explicit prepaid without a hold (zero estimate).
	exec(`INSERT INTO settle_retries(request_id,payload) VALUES ('legacy-held','{"RequestID":"legacy-held","APIKeyID":81,"ChargedMicro":130}'),('legacy-zero','{"RequestID":"legacy-zero","APIKeyID":81,"ChargedMicro":40,"Prepaid":true}')`)
	must(st.Migrate(ctx))
	must(st.Migrate(ctx))
	balance(1200)
	count(1, `SELECT prepaid FROM account_wallets WHERE account_id=71`)
	count(55, `SELECT balance_micro FROM account_wallets WHERE account_id=72`)
	count(2, `SELECT COUNT(*) FROM account_ledger WHERE account_id=71 AND legacy_key_snapshot=1`)
	count(2, `SELECT COUNT(*) FROM quota_reservations WHERE scope='wallet' AND scope_id=71 AND state=0`)
	count(2, `SELECT COUNT(*) FROM settle_retries WHERE JSON_EXTRACT(payload,'$.AccountID')=71`)
	n, err := st.ReleaseStaleReservations(ctx, time.Now().Add(-time.Hour))
	must(err)
	if n != 1 {
		t.Fatalf("released %d holds, want 1", n)
	}
	balance(1300)
	processSettleRetries(ctx, st, slog.Default())
	processSettleRetries(ctx, st, slog.Default())
	balance(1330)
	count(0, `SELECT COUNT(*) FROM settle_retries`)
	count(0, `SELECT COUNT(*) FROM quota_reservations WHERE state=0`)
	count(2, `SELECT COUNT(*) FROM account_ledger WHERE account_id=71 AND key_id=81 AND reason='usage' AND legacy_key_snapshot=0`)
	count(-170, `SELECT SUM(delta_micro) FROM account_ledger WHERE account_id=71 AND reason='usage'`)
	count(55, `SELECT balance_micro FROM account_wallets WHERE account_id=72`)
}
