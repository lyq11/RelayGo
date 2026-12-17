package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"modles/internal/auth"
	"modles/internal/config"
	"modles/internal/domain"
	"modles/internal/store"
)

// testHTTPAPIEnv 准备一个连测试库的 httpapi Server。测试会清空用户/账户/审计等表，
// 因此要求 MODLES_TEST_DSN 指向测试库（见 F09）。
func testHTTPAPIEnv(t *testing.T, trusted []string) (*Server, *store.Store) {
	t.Helper()
	dsn := os.Getenv("MODLES_TEST_DSN")
	if dsn == "" {
		if os.Getenv("MODLES_TEST_REQUIRED") == "1" || os.Getenv("CI") != "" {
			t.Fatal("MODLES_TEST_REQUIRED/CI 已设置但未配置 MODLES_TEST_DSN：数据库集成测试不能跳过（F09）")
		}
		t.Skip("未设置 MODLES_TEST_DSN，跳过需要 MySQL 的集成测试")
	}
	ctx := context.Background()
	// F09：拒绝对非测试库清表
	if os.Getenv("MODLES_TEST_ALLOW_TRUNCATE") != "1" {
		name := ""
		if pc, perr := mysql.ParseDSN(dsn); perr == nil {
			name = pc.DBName
		}
		if !strings.Contains(strings.ToLower(name), "test") {
			t.Fatalf("拒绝对非测试库 %q 执行清表（请指向库名含 test 的独立库）", name)
		}
	}
	st, err := store.Open(ctx, dsn, 5, 2, time.Minute)
	if err != nil {
		t.Fatalf("连接测试数据库失败: %v", err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	for _, tb := range []string{"rate_buckets", "vouchers", "audit_logs", "console_users", "account_ledger", "account_wallets", "accounts"} {
		if _, err := st.DB().ExecContext(ctx, "DELETE FROM "+tb); err != nil {
			t.Fatalf("清空表 %s 失败: %v", tb, err)
		}
	}
	t.Cleanup(func() { st.Close() })

	cfg := &config.Config{
		Server: config.ServerConfig{Addr: ":0", Env: config.EnvDev, TrustedProxies: trusted},
		Security: config.SecurityConfig{
			JWTSecret:     "integration-test-jwt-secret-0123456789abcdef",
			KeySecret:     "integration-test-key-secret-0123456789abcdef",
			TokenTTLHours: 1,
		},
		Outbound: config.OutboundConfig{AllowPrivate: true},
	}
	srv := New(st, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))

	hash, err := auth.HashPassword("password12345")
	if err != nil {
		t.Fatalf("生成密码哈希失败: %v", err)
	}
	if err := st.CreateUser(ctx, &domain.ConsoleUser{
		Username: "admin", PasswordHash: hash, Role: domain.RoleAdmin, Status: 1,
	}); err != nil {
		t.Fatalf("创建测试用户失败: %v", err)
	}
	return srv, st
}

func loginStatus(t *testing.T, baseURL, username, xff string) int {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"username": username, "password": "wrong-password"})
	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/v1/auth/login", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("登录请求失败: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.ReadAll(resp.Body)
	return resp.StatusCode
}

// 伪造 X-Forwarded-For 不能绕过登录限流（对端未被配置为可信代理）
func TestLoginRateLimitIgnoresSpoofedXFF(t *testing.T) {
	srv, _ := testHTTPAPIEnv(t, nil)
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// 用不存在的用户名：避免 bcrypt 校验耗时让令牌桶在测试期间回补（限流逻辑与用户是否存在无关）
	for i := 0; i < 10; i++ {
		code := loginStatus(t, ts.URL, "ghost-user", "1.1.1."+string(rune('1'+i%9)))
		if code != http.StatusUnauthorized {
			t.Fatalf("第 %d 次登录尝试应返回 401，实际 %d", i+1, code)
		}
	}
	// 每次换一个伪造的 XFF，仍然应该被限流（因为按 TCP 对端 + 用户名计数）
	if code := loginStatus(t, ts.URL, "ghost-user", "9.9.9.9"); code != http.StatusTooManyRequests {
		t.Fatalf("伪造 XFF 不应绕过登录限流，应返回 429，实际 %d", code)
	}
}

// 配置可信代理后：不同真实客户端各自独立计数，同一客户端仍受限
func TestLoginRateLimitTrustedProxyPerClient(t *testing.T) {
	srv, _ := testHTTPAPIEnv(t, []string{"127.0.0.1/32", "::1"})
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// 15 个不同客户端（XFF）各发 3 次、用户名各不相同：不应被限流
	// （若忽略 XFF，会共享同一个对端 IP 的 30/分钟桶，第 31 次就会 429）
	attempts := 0
	for c := 1; c <= 15; c++ {
		xff := "203.0.113." + itoa(c)
		for i := 0; i < 3; i++ {
			attempts++
			user := "user-" + itoa(c) + "-" + itoa(i)
			if code := loginStatus(t, ts.URL, user, xff); code != http.StatusUnauthorized {
				t.Fatalf("可信代理下不同客户端不应被限流（第 %d 次请求，客户端 %s），实际 %d", attempts, xff, code)
			}
		}
	}

	// 同一个客户端连续 11 次（用户名相同）→ 限流
	xff := "198.51.100.77"
	for i := 0; i < 10; i++ {
		if code := loginStatus(t, ts.URL, "same-user", xff); code != http.StatusUnauthorized {
			t.Fatalf("前 10 次应放行（401），第 %d 次实际 %d", i+1, code)
		}
	}
	if code := loginStatus(t, ts.URL, "same-user", xff); code != http.StatusTooManyRequests {
		t.Fatalf("同一客户端+用户名第 11 次应被限流，实际 %d", code)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestPrivateAdminEntry(t *testing.T) {
	srv, _ := testHTTPAPIEnv(t, nil)
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	for _, entry := range []string{"", "invalid", auth.AdminEntry("different deployment")} {
		status, out := apiDo(t, "POST", ts.URL+"/api/v1/auth/login", "", map[string]string{"username": "admin", "password": "password12345", "entry": entry})
		if status != 401 || out["token"] != nil {
			t.Fatal("public login issued privileged session")
		}
	}
	entry := auth.AdminEntry(srv.cfg.Security.JWTSecret)
	if status, out := apiDo(t, "POST", ts.URL+"/api/v1/auth/entry", "", map[string]string{"entry": entry}); status != 200 || out["valid"] != true {
		t.Fatal("entry rejected")
	}
	loginToken(t, ts.URL, "admin", "password12345")
}
