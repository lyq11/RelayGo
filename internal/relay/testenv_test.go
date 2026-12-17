package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"modles/internal/auth"
	"modles/internal/config"
	"modles/internal/domain"
	"modles/internal/quota"
	"modles/internal/store"
)

// ============================ 测试环境 ============================

type testEnv struct {
	t          *testing.T
	st         *store.Store
	cfg        *config.Config
	srv        *Server
	up         *fakeUpstream
	httpServer *httptest.Server

	accountID    int64
	keyID        int64
	keySecret    string
	siteID       int64
	siteModelID  int64
	bindingID    int64
	upstreamName string
}

func testDSN(t *testing.T) string {
	dsn := os.Getenv("MODLES_TEST_DSN")
	if dsn == "" {
		if os.Getenv("MODLES_TEST_REQUIRED") == "1" || os.Getenv("CI") != "" {
			t.Fatal("MODLES_TEST_REQUIRED/CI 已设置但未配置 MODLES_TEST_DSN：数据库集成测试不能跳过（F09）")
		}
		t.Skip("未设置 MODLES_TEST_DSN，跳过需要 MySQL 的集成测试")
	}
	return dsn
}

func newTestStore(t *testing.T) *store.Store {
	ctx := context.Background()
	dsn := testDSN(t)
	assertTestDatabase(t, dsn)
	st, err := store.Open(ctx, dsn, 20, 5, time.Minute)
	if err != nil {
		t.Fatalf("连接测试数据库失败: %v", err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	// 每个测试前清空数据
	tables := []string{"rate_buckets", "site_slots",
		"billing_snapshots", "free_bindings", "account_pricing", "pricing_groups", "usage_logs", "usage_daily", "quota_reservations", "counters", "budgets",
		"settle_retries", "upstream_attempts", "ledger", "key_balances",
		"api_key_bindings", "api_keys", "binding_targets", "bindings",
		"site_models", "sites", "console_users", "account_ledger", "account_wallets", "accounts", "audit_logs",
	}
	for _, tb := range tables {
		if _, err := st.DB().ExecContext(ctx, "DELETE FROM "+tb); err != nil {
			t.Fatalf("清空表 %s 失败: %v", tb, err)
		}
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// assertTestDatabase 拒绝在库名不含 test 的数据库上清表（F09：测试会 TRUNCATE 多张表）。
func assertTestDatabase(t *testing.T, dsn string) {
	t.Helper()
	if os.Getenv("MODLES_TEST_ALLOW_TRUNCATE") == "1" {
		return
	}
	name := ""
	if cfg, err := mysql.ParseDSN(dsn); err == nil {
		name = cfg.DBName
	}
	if !strings.Contains(strings.ToLower(name), "test") {
		t.Fatalf("拒绝对非测试库 %q 执行清表：请把 MODLES_TEST_DSN 指向库名含 test 的独立数据库（或显式设置 MODLES_TEST_ALLOW_TRUNCATE=1）", name)
	}
}

func testConfig() *config.Config {
	cfg := &config.Config{
		Server:   config.ServerConfig{Addr: ":0", LogLevel: "error"},
		DB:       config.DBConfig{MaxOpenConns: 20, MaxIdleConns: 5, ConnMaxLifeMs: 60000},
		Security: config.SecurityConfig{JWTSecret: "test-jwt-secret", KeySecret: "test-key-secret", TokenTTLHours: 24},
		Relay: config.RelayConfig{
			DefaultMaxOutputTokens: 1024,
			MaxBodyBytes:           8 << 20,
			MaxResponseBytes:       8 << 20,
			StreamLineMaxBytes:     1 << 20,
			ConnectTimeoutMs:       2000,
			DefaultTimeoutMs:       30000,
			MaxRetries:             1,
			EstimateCharsPerToken:  4,
			MaxTotalDurationMs:     60000,
		},
		// 测试用假上游监听在 127.0.0.1，需要放行私有地址
		Outbound: config.OutboundConfig{AllowPrivate: true},
	}
	return cfg
}

// 价格：$1/Mtok 输入, $2/Mtok 输出, $0.1/Mtok 缓存读, $1.25/Mtok 缓存写
const (
	priceInMicro         int64 = 1_000_000
	priceOutMicro        int64 = 2_000_000
	priceCacheReadMicro  int64 = 100_000
	priceCacheWriteMicro int64 = 1_250_000
)

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	up := newFakeUpstream(t)
	e := newTestEnvBase(t, up.srv.URL+"/v1", "upstream-gpt-4o", domain.ProtocolOpenAI)
	e.up = up
	return e
}

// newAnthropicTestEnv 起一个 protocol=anthropic 的上游站点。
func newAnthropicTestEnv(t *testing.T) (*testEnv, *fakeAnthropicUpstream) {
	t.Helper()
	up := newFakeAnthropicUpstream(t)
	e := newTestEnvBase(t, up.srv.URL+"/v1", "claude-test-1", domain.ProtocolAnthropic)
	return e, up
}

func newTestEnvBase(t *testing.T, siteBaseURL, upstreamName, protocol string) *testEnv {
	t.Helper()
	ctx := context.Background()
	st := newTestStore(t)
	cfg := testConfig()

	e := &testEnv{t: t, st: st, cfg: cfg, upstreamName: upstreamName}

	acc := &domain.Account{Name: "测试账户", Slug: "test-acc", Status: 1}
	if err := st.CreateAccount(ctx, acc); err != nil {
		t.Fatalf("创建账户失败: %v", err)
	}
	e.accountID = acc.ID

	secret, prefix, last4, hash, err := apiKeyForTest(cfg.Security.KeySecret)
	if err != nil {
		t.Fatalf("生成 key 失败: %v", err)
	}
	k := &domain.APIKey{
		AccountID: acc.ID, Name: "测试 key", KeyPrefix: prefix, KeyLast4: last4, KeyHash: hash,
		Enabled: true, AllowedAllBindings: true,
	}
	if err := st.CreateKey(ctx, k, nil); err != nil {
		t.Fatalf("创建 key 失败: %v", err)
	}
	e.keyID, e.keySecret = k.ID, secret

	site := &domain.Site{
		Name: "测试站点", Protocol: protocol, BaseURL: siteBaseURL,
		Headers: map[string]string{}, TimeoutMs: 15000,
		InjectStreamUsage: protocol != domain.ProtocolAnthropic, Enabled: true,
	}
	if err := st.CreateSite(ctx, site); err != nil {
		t.Fatalf("创建站点失败: %v", err)
	}
	e.siteID = site.ID

	sm := &domain.SiteModel{
		SiteID: site.ID, UpstreamName: e.upstreamName, DisplayName: "上游 GPT-4o",
		ContextWindow: 128000,
		PriceInMicro:  priceInMicro, PriceOutMicro: priceOutMicro,
		PriceCacheReadMicro: priceCacheReadMicro, PriceCacheWriteMicro: priceCacheWriteMicro,
		SupportsStream: true, SupportsResponses: true, Enabled: true,
	}
	if err := st.CreateSiteModel(ctx, sm); err != nil {
		t.Fatalf("创建上游模型失败: %v", err)
	}
	e.siteModelID = sm.ID

	b := &domain.Binding{PublicName: "my-gpt-4o", Strategy: "priority", Enabled: true, MaxOutputTokensCap: 1024}
	if err := st.CreateBinding(ctx, b); err != nil {
		t.Fatalf("创建绑定失败: %v", err)
	}
	e.bindingID = b.ID
	if err := st.CreateBindingTarget(ctx, &domain.BindingTarget{
		BindingID: b.ID, SiteModelID: sm.ID, Priority: 0, Weight: 1, Enabled: true,
	}); err != nil {
		t.Fatalf("创建绑定目标失败: %v", err)
	}

	q := quota.New(st)
	// 调试时设置 MODLES_TEST_LOG=1 可把中继日志打到 stderr
	var logOut io.Writer = io.Discard
	if os.Getenv("MODLES_TEST_LOG") == "1" {
		logOut = os.Stderr
	}
	logger := slog.New(slog.NewTextHandler(logOut, nil))
	e.srv = New(st, cfg, q, logger)
	mux := http.NewServeMux()
	e.srv.Register(mux)
	e.httpServer = httptest.NewServer(mux)
	t.Cleanup(e.httpServer.Close)
	return e
}

func apiKeyForTest(pepper string) (secret, prefix, last4, hash string, err error) {
	buf := make([]byte, 24)
	if _, err = rand.Read(buf); err != nil {
		return
	}
	secret = "sk-ml-" + fmt.Sprintf("%x", buf)
	prefix = secret[:12]
	last4 = secret[len(secret)-4:]
	hash = auth.HashAPIKey(pepper, secret)
	return
}

func (e *testEnv) post(path string, body any) (*http.Response, []byte) {
	e.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		e.t.Fatalf("序列化请求失败: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, e.httpServer.URL+path, bytes.NewReader(b))
	if err != nil {
		e.t.Fatalf("构造请求失败: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.keySecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

func (e *testEnv) logs() []domain.UsageLog {
	e.t.Helper()
	items, _, err := e.st.ListUsageLogs(context.Background(), store.LogFilter{Page: 1, PageSize: 10})
	if err != nil {
		e.t.Fatalf("查询日志失败: %v", err)
	}
	return items
}

func (e *testEnv) countersFor(scope string, scopeID int64, periodKey string) (used, reserved int64) {
	e.t.Helper()
	used, reserved, err := e.st.CounterValues(context.Background(), scope, scopeID, periodKey)
	if err != nil {
		e.t.Fatalf("查询计数器失败: %v", err)
	}
	return
}

// addOpenAISite 给当前 binding 追加一个 OpenAI 兼容上游站点与目标（用于多候选/故障转移测试）。
func (e *testEnv) addOpenAISite(t *testing.T, up *fakeUpstream, priority int) (siteID, siteModelID int64) {
	t.Helper()
	ctx := context.Background()
	site := &domain.Site{
		Name: fmt.Sprintf("附加站点-%d-%s", priority, up.srv.URL), Protocol: domain.ProtocolOpenAI,
		BaseURL: up.srv.URL + "/v1", Headers: map[string]string{}, TimeoutMs: 15000,
		InjectStreamUsage: true, Enabled: true,
	}
	if err := e.st.CreateSite(ctx, site); err != nil {
		t.Fatalf("创建附加站点失败: %v", err)
	}
	sm := &domain.SiteModel{
		SiteID: site.ID, UpstreamName: e.upstreamName, DisplayName: "附加上游模型",
		ContextWindow: 128000,
		PriceInMicro:  priceInMicro, PriceOutMicro: priceOutMicro,
		PriceCacheReadMicro: priceCacheReadMicro, PriceCacheWriteMicro: priceCacheWriteMicro,
		SupportsStream: true, SupportsResponses: true, Enabled: true,
	}
	if err := e.st.CreateSiteModel(ctx, sm); err != nil {
		t.Fatalf("创建附加上游模型失败: %v", err)
	}
	if err := e.st.CreateBindingTarget(ctx, &domain.BindingTarget{
		BindingID: e.bindingID, SiteModelID: sm.ID, Priority: priority, Weight: 1, Enabled: true,
	}); err != nil {
		t.Fatalf("创建附加绑定目标失败: %v", err)
	}
	return site.ID, sm.ID
}

// setSiteTimeout 修改站点超时（毫秒）。
func (e *testEnv) setSiteTimeout(t *testing.T, siteID int64, ms int) {
	t.Helper()
	s, err := e.st.GetSite(context.Background(), siteID)
	if err != nil {
		t.Fatalf("读取站点失败: %v", err)
	}
	s.TimeoutMs = ms
	if err := e.st.UpdateSite(context.Background(), s, false); err != nil {
		t.Fatalf("更新站点超时失败: %v", err)
	}
}

// ============================ 假上游 ============================

type fakeUpstream struct {
	srv        *httptest.Server
	mu         sync.Mutex
	callCount  atomic.Int64
	lastModel  string
	lastStream bool
	lastInject bool // 是否收到 stream_options.include_usage
	lastBody   []byte

	// 行为控制
	failStatus   int             // 非 0 时所有请求返回该状态
	failContains bool            // failStatus=400 时返回内容里包含 stream_options（触发去注入重试）
	chatGate     <-chan struct{} // 可选：收到 chat 请求后暂停响应
	delayMs      int
	promptTok    int64
	compTok      int64
	cachedTok    int64
	noUsage      bool
	toolCall     bool // 返回工具调用（非流式 tool_calls / 流式 tool_calls 增量）
}

func newFakeUpstream(t *testing.T) *fakeUpstream {
	f := &fakeUpstream{promptTok: 100, compTok: 20, cachedTok: 40}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", f.handleChat)
	mux.HandleFunc("POST /v1/responses", f.handleResponses)
	mux.HandleFunc("POST /v1/embeddings", f.handleEmbeddings)
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"upstream-gpt-4o"},{"id":"upstream-gpt-4o-mini"}]}`))
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

type upReq struct {
	Model         string `json:"model"`
	Stream        bool   `json:"stream"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
}

func (f *fakeUpstream) record(r *http.Request) *upReq {
	var body upReq
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.lastModel = body.Model
	f.lastStream = body.Stream
	f.lastInject = body.StreamOptions != nil && body.StreamOptions.IncludeUsage
	f.lastBody = raw
	f.mu.Unlock()
	f.callCount.Add(1)
	return &body
}

func (f *fakeUpstream) maybeFail(w http.ResponseWriter) bool {
	f.mu.Lock()
	status := f.failStatus
	contains := f.failContains
	f.mu.Unlock()
	if status == 0 {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if contains {
		_, _ = w.Write([]byte(`{"error":{"message":"Unknown parameter: stream_options","type":"invalid_request_error","code":"unknown_parameter"}}`))
	} else {
		_, _ = w.Write([]byte(`{"error":{"message":"fake upstream failure","type":"server_error","code":"boom"}}`))
	}
	return true
}

func (f *fakeUpstream) handleChat(w http.ResponseWriter, r *http.Request) {
	body := f.record(r)
	if f.chatGate != nil {
		select {
		case <-f.chatGate:
		case <-r.Context().Done():
			return
		}
	}
	if f.maybeFail(w) {
		return
	}
	time.Sleep(time.Duration(f.delayMs) * time.Millisecond)
	f.mu.Lock()
	toolCall := f.toolCall
	f.mu.Unlock()
	if toolCall {
		f.handleChatToolCall(w, body.Stream)
		return
	}
	if body.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		chunks := []string{
			`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"up","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
			`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"up","choices":[{"index":0,"delta":{"content":"Hello"}}]}`,
			`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"up","choices":[{"index":0,"delta":{"content":" world"}}]}`,
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", c)
			if fl != nil {
				fl.Flush()
			}
		}
		if !f.noUsage {
			fmt.Fprintf(w, "data: %s\n\n", f.chatUsageJSON())
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if fl != nil {
			fl.Flush()
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if f.noUsage {
		fmt.Fprint(w, `{"id":"chatcmpl-1","object":"chat.completion","model":"up","choices":[{"index":0,"message":{"role":"assistant","content":"Hello world"},"finish_reason":"stop"}]}`)
		return
	}
	fmt.Fprintf(w, `{"id":"chatcmpl-1","object":"chat.completion","model":"up","choices":[{"index":0,"message":{"role":"assistant","content":"Hello world"},"finish_reason":"stop"}],"usage":%s}`,
		f.usageFieldsJSON())
}

func (f *fakeUpstream) chatUsageJSON() string {
	return fmt.Sprintf(`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"up","choices":[],"usage":%s}`, f.usageFieldsJSON())
}

// handleChatToolCall 返回一个 OpenAI 风格的工具调用响应（非流式 / 流式）。
func (f *fakeUpstream) handleChatToolCall(w http.ResponseWriter, stream bool) {
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		chunks := []string{
			`{"id":"chatcmpl-tc","object":"chat.completion.chunk","created":1,"model":"up","choices":[{"index":0,"delta":{"role":"assistant","content":null}}]}`,
			`{"id":"chatcmpl-tc","object":"chat.completion.chunk","created":1,"model":"up","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}]}}]}`,
			`{"id":"chatcmpl-tc","object":"chat.completion.chunk","created":1,"model":"up","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":"}}]}}]}`,
			`{"id":"chatcmpl-tc","object":"chat.completion.chunk","created":1,"model":"up","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Paris\"}"}}]}}]}`,
			`{"id":"chatcmpl-tc","object":"chat.completion.chunk","created":1,"model":"up","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", c)
			if fl != nil {
				fl.Flush()
			}
		}
		if !f.noUsage {
			fmt.Fprintf(w, "data: %s\n\n", f.chatUsageJSON())
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if fl != nil {
			fl.Flush()
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"id":"chatcmpl-tc","object":"chat.completion","model":"up","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}]},"finish_reason":"tool_calls"}],"usage":%s}`,
		f.usageFieldsJSON())
}

func (f *fakeUpstream) usageFieldsJSON() string {
	return fmt.Sprintf(`{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d,"prompt_tokens_details":{"cached_tokens":%d}}`,
		f.promptTok, f.compTok, f.promptTok+f.compTok, f.cachedTok)
}

func (f *fakeUpstream) respUsageFieldsJSON() string {
	return fmt.Sprintf(`{"input_tokens":%d,"output_tokens":%d,"total_tokens":%d,"input_tokens_details":{"cached_tokens":%d}}`,
		f.promptTok, f.compTok, f.promptTok+f.compTok, f.cachedTok)
}

func (f *fakeUpstream) handleResponses(w http.ResponseWriter, r *http.Request) {
	body := f.record(r)
	if f.maybeFail(w) {
		return
	}
	if body.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		fmt.Fprint(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\"}}\n\n")
		fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Hello\"}\n\n")
		fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"usage\":%s}}\n\n", f.respUsageFieldsJSON())
		if fl != nil {
			fl.Flush()
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"id":"resp_1","object":"response","status":"completed","output":[],"usage":%s}`, f.respUsageFieldsJSON())
}

func (f *fakeUpstream) handleEmbeddings(w http.ResponseWriter, r *http.Request) {
	f.record(r)
	if f.maybeFail(w) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"object":"list","data":[],"usage":{"prompt_tokens":%d,"total_tokens":%d}}`, f.promptTok, f.promptTok)
}
