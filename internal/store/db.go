package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"modles/migrations"
)

// Store 封装 MySQL 访问。所有 SQL 都写 MySQL 方言。
type Store struct {
	db *sql.DB
}

// Open 打开数据库连接并按需自动迁移。
func Open(ctx context.Context, dsn string, maxOpen, maxIdle int, connMaxLife time.Duration) (*Store, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("解析 dsn 失败: %w", err)
	}
	cfg.ParseTime = true
	cfg.Loc = time.Local
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	if _, ok := cfg.Params["charset"]; !ok {
		cfg.Params["charset"] = "utf8mb4"
	}
	cfg.MultiStatements = false

	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}
	if maxOpen <= 0 {
		maxOpen = 50
	}
	if maxIdle <= 0 {
		maxIdle = 10
	}
	if connMaxLife <= 0 {
		connMaxLife = 5 * time.Minute
	}
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(maxIdle)
	db.SetConnMaxLifetime(connMaxLife)

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("连接数据库失败: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) Close() error { return s.db.Close() }

// Migrate 按文件名顺序执行 migrations 目录下未执行的 SQL。
// 用 MySQL 咨询锁（GET_LOCK）串行化：多个实例同时启动时只有一个实例真正执行 DDL，
// 其余实例等待后看到已应用的版本直接跳过（F08）。
func (s *Store) Migrate(ctx context.Context) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("获取迁移连接失败: %w", err)
	}
	defer conn.Close()
	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK('modles_migrate', 60)`).Scan(&got); err != nil {
		return fmt.Errorf("获取迁移锁失败: %w", err)
	}
	if !got.Valid || got.Int64 != 1 {
		return fmt.Errorf("等待迁移锁超时（另一个实例正在迁移）")
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT RELEASE_LOCK('modles_migrate')`)
	}()

	// 使用持锁连接执行迁移，避免只有一个连接时从池中再次取连接而卡住。
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version VARCHAR(191) NOT NULL PRIMARY KEY,
		applied_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
		return fmt.Errorf("创建 schema_migrations 失败: %w", err)
	}

	entries, err := migrations.FS.ReadDir(".")
	if err != nil {
		return fmt.Errorf("读取迁移目录失败: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)

	for _, name := range names {
		var exists int
		err := conn.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, name).Scan(&exists)
		if err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		body, err := migrations.FS.ReadFile(name)
		if err != nil {
			return err
		}
		for _, stmt := range SplitStatements(string(body)) {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("执行迁移 %s 失败: %w\nSQL: %s", name, err, stmt)
			}
		}
		if name == accountWalletMigration {
			if err := migrateAccountWallet(ctx, conn); err != nil {
				return fmt.Errorf("执行迁移 %s: %w", name, err)
			}
			slog.Info("migration applied", "file", name)
			continue
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES (?)`, name); err != nil {
			return err
		}
		slog.Info("migration applied", "file", name)
	}
	return nil
}

// SplitStatements 按 ';' 拆分 SQL，忽略 '--' 行注释。
func SplitStatements(src string) []string {
	var out []string
	var sb strings.Builder
	inQuote := byte(0)
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inQuote != 0 {
			sb.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				sb.WriteByte(src[i])
				continue
			}
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		if c == '-' && i+1 < len(src) && src[i+1] == '-' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			sb.WriteByte('\n')
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			inQuote = c
			sb.WriteByte(c)
			continue
		}
		if c == ';' {
			if st := strings.TrimSpace(sb.String()); st != "" {
				out = append(out, st)
			}
			sb.Reset()
			continue
		}
		sb.WriteByte(c)
	}
	if st := strings.TrimSpace(sb.String()); st != "" {
		out = append(out, st)
	}
	return out
}

// tx 在事务中执行 fn，自动提交/回滚。
// 统一使用 READ COMMITTED：避免 InnoDB 间隙锁在预授权/结算并发时造成死锁。
func (s *Store) tx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// txRetry 在死锁/锁等待超时时自动重试事务。
func (s *Store) txRetry(ctx context.Context, fn func(tx *sql.Tx) error) error {
	const attempts = 5
	var err error
	for i := 0; i < attempts; i++ {
		err = s.tx(ctx, fn)
		if err == nil || !isRetryableTxErr(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(15*(i+1)) * time.Millisecond):
		}
	}
	return err
}

// isRetryableTxErr 判断是否为 MySQL 死锁(1213)/锁等待超时(1205)。
func isRetryableTxErr(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1213 || me.Number == 1205
	}
	return false
}

func nullInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullTime(p *time.Time) any {
	if p == nil {
		return nil
	}
	return *p
}

func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}

var ErrNotFound = sql.ErrNoRows
