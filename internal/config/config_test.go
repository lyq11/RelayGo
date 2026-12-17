package config

import (
	"strings"
	"testing"
)

func validProdConfig() Config {
	c := defaults()
	c.DB.DSN = "user:pass@tcp(127.0.0.1:3306)/modles"
	c.Security.JWTSecret = "q8Zr2mN4vT7wX1yB5cF9hJ3kL6pQ0sU2" // 随机强密钥
	c.Security.KeySecret = "aB3dE6gH9jK2mN5pQ8sT1vW4xY7zA0cD"
	c.Server.AdminAddr = "127.0.0.1:8081"
	c.Server.BehindTLSProxy = true
	return c
}

func TestProdValidationAcceptsGoodConfig(t *testing.T) {
	c := validProdConfig()
	if err := c.validate(); err != nil {
		t.Fatalf("合规的生产配置应通过校验，实际: %v", err)
	}
}

func TestProdValidationRejectsWeakConfig(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(c *Config)
		want   string
	}{
		{"短密钥", func(c *Config) { c.Security.JWTSecret = "short" }, "jwt_secret 长度不足"},
		{"占位符密钥", func(c *Config) { c.Security.JWTSecret = "please-change-me-to-a-long-random-string" }, "占位值"},
		{"示例密钥", func(c *Config) { c.Security.KeySecret = strings.Repeat("example", 5) }, "占位值"},
		{"未分离管理面", func(c *Config) { c.Server.AdminAddr = "" }, "admin_addr"},
		{"管理面监听所有网卡", func(c *Config) { c.Server.AdminAddr = "0.0.0.0:8081" }, "不应监听所有网卡"},
		{"管理面公网地址", func(c *Config) { c.Server.AdminAddr = "203.0.113.5:8081" }, "回环或内网地址"},
		{"未声明 TLS", func(c *Config) { c.Server.BehindTLSProxy = false }, "必须启用 TLS"},
		{"只配了一半 TLS", func(c *Config) { c.Server.BehindTLSProxy = false; c.Server.TLSCertFile = "/x.pem" }, "必须同时配置"},
	}
	for _, tc := range cases {
		c := validProdConfig()
		tc.mutate(&c)
		err := c.validate()
		if err == nil {
			t.Errorf("%s：应校验失败但通过了", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s：错误信息应包含 %q，实际 %v", tc.name, tc.want, err)
		}
	}
}

func TestProdValidationAllowsExplicitPublicAdmin(t *testing.T) {
	c := validProdConfig()
	c.Server.AdminAddr = "0.0.0.0:8081"
	c.Server.AdminAllowPublic = true
	if err := c.validate(); err != nil {
		t.Fatalf("显式 admin_allow_public 后应通过: %v", err)
	}
}

func TestDevSkipsProdGuardrails(t *testing.T) {
	c := defaults()
	c.Server.Env = EnvDev
	c.DB.DSN = "user:pass@tcp(127.0.0.1:3306)/modles"
	c.Security.JWTSecret = "dev-jwt-secret-please-change-in-prod"
	c.Security.KeySecret = "dev-key-secret-please-change-in-prod"
	if err := c.validate(); err != nil {
		t.Fatalf("dev 模式应跳过生产护栏: %v", err)
	}
	if !c.IsDev() {
		t.Fatalf("IsDev 应为 true")
	}
}

func TestEnvMustBeValid(t *testing.T) {
	c := defaults()
	c.Server.Env = "staging"
	c.DB.DSN = "x"
	c.Security.JWTSecret = "a"
	c.Security.KeySecret = "b"
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "server.env") {
		t.Fatalf("非法 env 应报错，实际 %v", err)
	}
}

func TestMaxAttemptsAndTrustedProxies(t *testing.T) {
	c := defaults()
	c.Relay.MaxRetries = 0
	if got := c.MaxAttempts(); got != 1 {
		t.Fatalf("MaxRetries=0 时 MaxAttempts 应为 1，实际 %d", got)
	}
	c.Relay.MaxRetries = 2
	if got := c.MaxAttempts(); got != 3 {
		t.Fatalf("MaxRetries=2 时 MaxAttempts 应为 3，实际 %d", got)
	}
	c.Relay.MaxRetries = 100
	if got := c.MaxAttempts(); got != 10 {
		t.Fatalf("MaxAttempts 应有上限 10，实际 %d", got)
	}

	c.Server.TrustedProxies = []string{"10.0.0.0/8", "192.168.1.5", "", "2001:db8::/32"}
	nets := c.TrustedProxyNets()
	if len(nets) != 3 {
		t.Fatalf("应解析出 3 个可信代理网段，实际 %d", len(nets))
	}
}

func TestCheckSecretStrength(t *testing.T) {
	if err := CheckSecretStrength("k", strings.Repeat("x", 32)); err != nil {
		t.Fatalf("32 位随机密钥应通过: %v", err)
	}
	if err := CheckSecretStrength("k", strings.Repeat("x", 31)); err == nil {
		t.Fatalf("31 位应被拒")
	}
	if err := CheckSecretStrength("k", "my-very-long-but-placeholder-key-123456"); err == nil {
		t.Fatalf("含 placeholder 的密钥应被拒")
	}
}
