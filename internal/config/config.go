package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	EnvDev  = "dev"
	EnvProd = "prod"
)

type Config struct {
	CLIProxy CLIProxyConfig `yaml:"cliproxy"`
	Server   ServerConfig   `yaml:"server"`
	DB       DBConfig       `yaml:"db"`
	Security SecurityConfig `yaml:"security"`
	Relay    RelayConfig    `yaml:"relay"`
	Outbound OutboundConfig `yaml:"outbound"`
	Console  ConsoleConfig  `yaml:"console"`
}

type CLIProxyConfig struct {
	BaseURL       string `yaml:"base_url"`
	ManagementKey string `yaml:"management_key" json:"-"`
}

type ServerConfig struct {
	AllowRegistration bool     `yaml:"allow_registration"`
	Addr              string   `yaml:"addr"`
	AdminAddr         string   `yaml:"admin_addr"` // 可选：管理面单独端口，留空则与 relay 同端口
	LogLevel          string   `yaml:"log_level"`
	ShutdownTimeoutMs int      `yaml:"shutdown_timeout_ms"`
	Env               string   `yaml:"env"`           // dev | prod（默认 prod：启用全部安全护栏）
	TLSCertFile       string   `yaml:"tls_cert_file"` // 可选：网关自身终止 TLS
	TLSKeyFile        string   `yaml:"tls_key_file"`
	BehindTLSProxy    bool     `yaml:"behind_tls_proxy"`   // prod 下声明"由可信入口终止 TLS"
	AdminAllowPublic  bool     `yaml:"admin_allow_public"` // prod 下允许管理面监听在非私网地址
	TrustedProxies    []string `yaml:"trusted_proxies"`    // 可信反向代理 IP/CIDR：只有它们传来的 X-Forwarded-For 才被采信
}

type DBConfig struct {
	DSN           string `yaml:"dsn"`
	MaxOpenConns  int    `yaml:"max_open_conns"`
	MaxIdleConns  int    `yaml:"max_idle_conns"`
	ConnMaxLifeMs int64  `yaml:"conn_max_life_ms"`
	AutoMigrate   bool   `yaml:"auto_migrate"`
}

type SecurityConfig struct {
	JWTSecret     string `yaml:"jwt_secret"`
	KeySecret     string `yaml:"key_secret"` // 上游 api key 加密 + 下游 key 哈希 pepper
	AdminUsername string `yaml:"admin_username"`
	AdminPassword string `yaml:"admin_password"`
	TokenTTLHours int    `yaml:"token_ttl_hours"`
}

type RelayConfig struct {
	DefaultMaxOutputTokens int   `yaml:"default_max_output_tokens"`
	MaxBodyBytes           int64 `yaml:"max_body_bytes"`
	MaxResponseBytes       int64 `yaml:"max_response_bytes"`
	StreamLineMaxBytes     int   `yaml:"stream_line_max_bytes"`
	ConnectTimeoutMs       int   `yaml:"connect_timeout_ms"`
	DefaultTimeoutMs       int   `yaml:"default_timeout_ms"`
	MaxRetries             int   `yaml:"max_retries"`
	EstimateCharsPerToken  int   `yaml:"estimate_chars_per_token"`
	DefaultSiteConcurrency int   `yaml:"default_site_concurrency"`
	MaxTotalDurationMs     int   `yaml:"max_total_duration_ms"` // 单个下游请求的总耗时上限（含所有重试）
}

// OutboundConfig 是网关出站（访问上游站点）的安全策略，探测与中转共用。
type OutboundConfig struct {
	AllowPrivate   bool     `yaml:"allow_private"`   // 是否允许访问内网/回环地址（自建上游需要开启）
	AllowHosts     []string `yaml:"allow_hosts"`     // 白名单主机（精确、*.suffix 或 *），命中的主机可访问私有地址
	AllowRedirects bool     `yaml:"allow_redirects"` // 是否允许上游 3xx 重定向（默认拒绝）
}

type ConsoleConfig struct {
	PublicBaseURL string   `yaml:"public_base_url"`
	StaticDir     string   `yaml:"static_dir"`
	CORSOrigins   []string `yaml:"cors_origins"`
}

func defaults() Config {
	return Config{
		Server: ServerConfig{Addr: ":8080", LogLevel: "info", ShutdownTimeoutMs: 15000, Env: EnvProd},
		DB: DBConfig{
			MaxOpenConns: 50, MaxIdleConns: 10, ConnMaxLifeMs: 300000, AutoMigrate: true,
		},
		Security: SecurityConfig{TokenTTLHours: 24 * 7},
		Relay: RelayConfig{
			DefaultMaxOutputTokens: 4096,
			MaxBodyBytes:           8 << 20,
			MaxResponseBytes:       32 << 20,
			StreamLineMaxBytes:     4 << 20,
			ConnectTimeoutMs:       10000,
			DefaultTimeoutMs:       600000,
			MaxRetries:             1,
			EstimateCharsPerToken:  4,
			MaxTotalDurationMs:     600000,
		},
	}
}

// Load 读取 yaml 配置，环境变量可覆盖关键项。
func Load(path string) (*Config, error) {
	cfg := defaults()
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("读取配置失败: %w", err)
		}
		if err := yaml.Unmarshal(b, &cfg); err != nil {
			return nil, fmt.Errorf("解析配置失败: %w", err)
		}
	}
	applyEnv(&cfg)
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func applyEnv(c *Config) {
	if v := os.Getenv("MODLES_CLIPROXY_URL"); v != "" {
		c.CLIProxy.BaseURL = v
	}
	if v := os.Getenv("MODLES_CLIPROXY_KEY"); v != "" {
		c.CLIProxy.ManagementKey = v
	}
	if v := os.Getenv("MODLES_ADDR"); v != "" {
		c.Server.Addr = v
	}
	if v := os.Getenv("MODLES_ADMIN_ADDR"); v != "" {
		c.Server.AdminAddr = v
	}
	if v := os.Getenv("MODLES_DSN"); v != "" {
		c.DB.DSN = v
	}
	if v := os.Getenv("MODLES_JWT_SECRET"); v != "" {
		c.Security.JWTSecret = v
	}
	if v := os.Getenv("MODLES_KEY_SECRET"); v != "" {
		c.Security.KeySecret = v
	}
	if v := os.Getenv("MODLES_ADMIN_USER"); v != "" {
		c.Security.AdminUsername = v
	}
	if v := os.Getenv("MODLES_ADMIN_PASSWORD"); v != "" {
		c.Security.AdminPassword = v
	}
	if v := os.Getenv("MODLES_PUBLIC_BASE_URL"); v != "" {
		c.Console.PublicBaseURL = v
	}
	if v := os.Getenv("MODLES_STATIC_DIR"); v != "" {
		c.Console.StaticDir = v
	}
	if v := os.Getenv("MODLES_LOG_LEVEL"); v != "" {
		c.Server.LogLevel = v
	}
	if v := os.Getenv("MODLES_ALLOW_REGISTRATION"); v != "" {
		c.Server.AllowRegistration = v == "1" || v == "true"
	}
	if v := os.Getenv("MODLES_ENV"); v != "" {
		c.Server.Env = v
	}
	if v := os.Getenv("MODLES_BEHIND_TLS_PROXY"); v != "" {
		c.Server.BehindTLSProxy = isTrue(v)
	}
	if v := os.Getenv("MODLES_TRUSTED_PROXIES"); v != "" {
		c.Server.TrustedProxies = splitCSV(v)
	}
	if v := os.Getenv("MODLES_OUTBOUND_ALLOW_PRIVATE"); v != "" {
		c.Outbound.AllowPrivate = isTrue(v)
	}
	if v := os.Getenv("MODLES_OUTBOUND_ALLOW_HOSTS"); v != "" {
		c.Outbound.AllowHosts = splitCSV(v)
	}
	if v := os.Getenv("MODLES_DB_MAX_OPEN"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.DB.MaxOpenConns = n
		}
	}
}

func isTrue(v string) bool {
	v = strings.TrimSpace(strings.ToLower(v))
	return v == "1" || v == "true" || v == "yes"
}

func (c *Config) validate() error {
	c.CLIProxy.BaseURL = strings.TrimRight(strings.TrimSpace(c.CLIProxy.BaseURL), "/")
	if c.CLIProxy.BaseURL == "" {
		c.CLIProxy.BaseURL = "http://127.0.0.1:8317"
	}
	if c.CLIProxy.ManagementKey != "" {
		u, err := url.Parse(c.CLIProxy.BaseURL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("cliproxy.base_url 只填写服务根地址，例如 http://127.0.0.1:8317")
		}
	}
	c.Server.Env = strings.ToLower(strings.TrimSpace(c.Server.Env))
	if c.Server.Env == "" {
		c.Server.Env = EnvProd
	}
	if c.Server.Env != EnvDev && c.Server.Env != EnvProd {
		return fmt.Errorf("server.env 只能是 dev 或 prod")
	}
	if c.DB.DSN == "" {
		return fmt.Errorf("db.dsn 不能为空（或设置 MODLES_DSN）")
	}
	if c.Security.JWTSecret == "" {
		return fmt.Errorf("security.jwt_secret 不能为空（或设置 MODLES_JWT_SECRET）")
	}
	if c.Security.KeySecret == "" {
		return fmt.Errorf("security.key_secret 不能为空（或设置 MODLES_KEY_SECRET）")
	}
	if c.Security.TokenTTLHours <= 0 {
		c.Security.TokenTTLHours = 24 * 7
	}
	if c.Relay.DefaultMaxOutputTokens <= 0 {
		c.Relay.DefaultMaxOutputTokens = 4096
	}
	if c.Relay.MaxBodyBytes <= 0 {
		c.Relay.MaxBodyBytes = 8 << 20
	}
	if c.Relay.MaxResponseBytes <= 0 {
		c.Relay.MaxResponseBytes = 32 << 20
	}
	if c.Relay.StreamLineMaxBytes <= 0 {
		c.Relay.StreamLineMaxBytes = 4 << 20
	}
	if c.Relay.EstimateCharsPerToken <= 0 {
		c.Relay.EstimateCharsPerToken = 4
	}
	if c.Relay.DefaultTimeoutMs <= 0 {
		c.Relay.DefaultTimeoutMs = 600000
	}
	if c.Relay.ConnectTimeoutMs <= 0 {
		c.Relay.ConnectTimeoutMs = 10000
	}
	if c.Relay.MaxRetries < 0 {
		c.Relay.MaxRetries = 0
	}
	if c.Relay.MaxTotalDurationMs <= 0 {
		c.Relay.MaxTotalDurationMs = 600000
	}
	if c.Server.Env == EnvProd {
		if err := c.validateProd(); err != nil {
			return err
		}
	}
	return nil
}

// validateProd 生产环境的安全护栏：强密钥、管理面隔离、TLS 声明。
func (c *Config) validateProd() error {
	var problems []string
	if err := CheckSecretStrength("security.jwt_secret", c.Security.JWTSecret); err != nil {
		problems = append(problems, err.Error())
	}
	if err := CheckSecretStrength("security.key_secret", c.Security.KeySecret); err != nil {
		problems = append(problems, err.Error())
	}
	if strings.TrimSpace(c.Server.AdminAddr) == "" {
		problems = append(problems, "必须用 server.admin_addr 为管理面单独监听端口（建议 127.0.0.1 或内网地址），不要与 relay 共用对外端口")
	} else if !c.Server.AdminAllowPublic {
		host, _, err := net.SplitHostPort(c.Server.AdminAddr)
		if err != nil {
			problems = append(problems, "server.admin_addr 格式应为 host:port")
		} else if host == "" || host == "0.0.0.0" || host == "::" {
			problems = append(problems, "server.admin_addr 不应监听所有网卡；请绑定 127.0.0.1/内网地址，或显式设置 server.admin_allow_public: true")
		} else if ip := net.ParseIP(host); ip == nil || !(ip.IsLoopback() || ip.IsPrivate()) {
			problems = append(problems, "server.admin_addr 应绑定回环或内网地址，或显式设置 server.admin_allow_public: true")
		}
	}
	tlsFiles := c.Server.TLSCertFile != "" || c.Server.TLSKeyFile != ""
	if tlsFiles && (c.Server.TLSCertFile == "" || c.Server.TLSKeyFile == "") {
		problems = append(problems, "server.tls_cert_file 与 server.tls_key_file 必须同时配置")
	}
	if !tlsFiles && !c.Server.BehindTLSProxy {
		problems = append(problems, "必须启用 TLS：配置 server.tls_cert_file/tls_key_file，或由可信入口终止 TLS 并显式设置 server.behind_tls_proxy: true")
	}
	if len(problems) > 0 {
		return fmt.Errorf("生产环境配置校验失败（server.env=prod；本地开发请显式设置 server.env: dev）:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return nil
}

// CheckSecretStrength 拒绝占位符与低强度密钥。
func CheckSecretStrength(name, v string) error {
	if len(v) < 32 {
		return fmt.Errorf("%s 长度不足 32 个字符（当前 %d）", name, len(v))
	}
	lower := strings.ToLower(v)
	for _, bad := range []string{"change", "example", "your-", "placeholder", "dev-secret", "dev-jwt", "dev-key", "test-secret", "test-jwt", "test-key", "secret-please"} {
		if strings.Contains(lower, bad) {
			return fmt.Errorf("%s 仍是示例/占位值（包含 %q），请用环境变量或密钥管理系统注入随机强密钥", name, bad)
		}
	}
	return nil
}

func splitCSV(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (c *Config) IsDev() bool { return c.Server.Env == EnvDev }

// TrustedProxyNets 解析可信代理列表（IP 或 CIDR）。
func (c *Config) TrustedProxyNets() []*net.IPNet {
	out := make([]*net.IPNet, 0, len(c.Server.TrustedProxies))
	for _, raw := range c.Server.TrustedProxies {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if ip := net.ParseIP(raw); ip != nil {
			bits := 128
			if v4 := ip.To4(); v4 != nil {
				bits = 32
				ip = v4
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		if _, n, err := net.ParseCIDR(raw); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// MaxAttempts 单个下游请求最多向上游发起的尝试次数（1 = 不重试）。
func (c *Config) MaxAttempts() int {
	n := 1 + c.Relay.MaxRetries
	if n < 1 {
		n = 1
	}
	if n > 10 {
		n = 10
	}
	return n
}

func (c *Config) MaxTotalDuration() time.Duration {
	return time.Duration(c.Relay.MaxTotalDurationMs) * time.Millisecond
}

func (c *Config) TokenTTL() time.Duration {
	return time.Duration(c.Security.TokenTTLHours) * time.Hour
}

func (c *Config) ShutdownTimeout() time.Duration {
	return time.Duration(c.Server.ShutdownTimeoutMs) * time.Millisecond
}

func (c *Config) DefaultTimeout() time.Duration {
	return time.Duration(c.Relay.DefaultTimeoutMs) * time.Millisecond
}

func (c *Config) ConnectTimeout() time.Duration {
	return time.Duration(c.Relay.ConnectTimeoutMs) * time.Millisecond
}
