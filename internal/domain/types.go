package domain

import "time"

// 预算维度
const (
	ScopeGlobal  = "global"
	ScopeAccount = "account"
	ScopeKey     = "key"
	ScopeBinding = "binding"
	ScopeSite    = "site"
	ScopeBalance = "wallet" // 账户钱包预授权（非预算维度）
)

// 预算周期
const (
	PeriodTotal = "total"
	PeriodDay   = "day"
	PeriodMonth = "month"
)

// 预算计量单位
const (
	BudgetUnitMicro  = "micro"  // 微美元（默认）
	BudgetUnitTokens = "tokens" // token 数（prompt + completion）
)

const (
	RoleAdmin   = "admin"
	RoleAccount = "account"
)

// 上游站点协议
const (
	ProtocolOpenAI    = "openai"    // OpenAI 兼容（chat/completions、responses、embeddings …）
	ProtocolAnthropic = "anthropic" // Anthropic Messages API 原生（/v1/messages）
)

type Account struct {
	Policy       AccessPolicy `json:"policy"`
	ID           int64        `json:"id"`
	Name         string       `json:"name"`
	Slug         string       `json:"slug"`
	Status       int          `json:"status"`
	Note         string       `json:"note"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
	Prepaid      bool         `json:"prepaid"`
	BalanceMicro int64        `json:"balance_micro"`
}

type ConsoleUser struct {
	SessionVersion int64      `json:"-"`
	Email          string     `json:"email,omitempty"`
	ID             int64      `json:"id"`
	Username       string     `json:"username"`
	PasswordHash   string     `json:"-"`
	Role           string     `json:"role"`
	AccountID      *int64     `json:"account_id"`
	Status         int        `json:"status"`
	LastLoginAt    *time.Time `json:"last_login_at"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	AccountName    string     `json:"account_name,omitempty"`
}

type Site struct {
	ID                int64             `json:"id"`
	Name              string            `json:"name"`
	Protocol          string            `json:"protocol"`
	BaseURL           string            `json:"base_url"`
	APIKeyEnc         []byte            `json:"-"`
	APIKeyHint        string            `json:"api_key_hint"`
	Headers           map[string]string `json:"headers"`
	TimeoutMs         int               `json:"timeout_ms"`
	MaxConcurrency    int               `json:"max_concurrency"`
	InjectStreamUsage bool              `json:"inject_stream_usage"`
	Enabled           bool              `json:"enabled"`
	Note              string            `json:"note"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
}

type SiteModel struct {
	ID                   int64     `json:"id"`
	SiteID               int64     `json:"site_id"`
	UpstreamName         string    `json:"upstream_name"`
	DisplayName          string    `json:"display_name"`
	ContextWindow        int       `json:"context_window"`
	PriceInMicro         int64     `json:"price_in_micro"`
	PriceOutMicro        int64     `json:"price_out_micro"`
	PriceCacheReadMicro  int64     `json:"price_cache_read_micro"`
	PriceCacheWriteMicro int64     `json:"price_cache_write_micro"`
	SupportsStream       bool      `json:"supports_stream"`
	SupportsResponses    bool      `json:"supports_responses"`
	Enabled              bool      `json:"enabled"`
	SiteName             string    `json:"site_name,omitempty"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

type Binding struct {
	Logo                 string          `json:"logo,omitempty"`
	Category             string          `json:"category"`
	ID                   int64           `json:"id"`
	PublicName           string          `json:"public_name"`
	Description          string          `json:"description"`
	Strategy             string          `json:"strategy"`
	PriceInMicro         *int64          `json:"price_in_micro"`
	PriceOutMicro        *int64          `json:"price_out_micro"`
	PriceCacheReadMicro  *int64          `json:"price_cache_read_micro"`
	PriceCacheWriteMicro *int64          `json:"price_cache_write_micro"`
	RPMLimit             int             `json:"rpm_limit"`
	TPMLimit             int             `json:"tpm_limit"`
	MaxOutputTokensCap   int             `json:"max_output_tokens_cap"`
	Enabled              bool            `json:"enabled"`
	CreatedAt            time.Time       `json:"created_at"`
	UpdatedAt            time.Time       `json:"updated_at"`
	Targets              []BindingTarget `json:"targets,omitempty"`
}

type BindingTarget struct {
	ID                   int64  `json:"id"`
	BindingID            int64  `json:"binding_id"`
	SiteModelID          int64  `json:"site_model_id"`
	Priority             int    `json:"priority"`
	Backup               bool   `json:"backup"`
	Weight               int    `json:"weight"`
	Enabled              bool   `json:"enabled"`
	SiteID               int64  `json:"site_id"`
	SiteName             string `json:"site_name"`
	UpstreamName         string `json:"upstream_name"`
	SiteEnabled          bool   `json:"site_enabled"`
	ModelEnabled         bool   `json:"model_enabled"`
	PriceInMicro         int64  `json:"price_in_micro"`
	PriceOutMicro        int64  `json:"price_out_micro"`
	PriceCacheReadMicro  int64  `json:"price_cache_read_micro"`
	PriceCacheWriteMicro int64  `json:"price_cache_write_micro"`
	ContextWindow        int    `json:"context_window"`
}

// UpstreamHealth 是最近一次有效的上游检查或真实请求观察。
type UpstreamHealth struct {
	Probe     *UpstreamHealth `json:"probe,omitempty"` // 独立的模型列表探测结果（有近期真实请求时附带）
	State     string          `json:"state"`
	Detail    string          `json:"detail"`
	CheckedAt time.Time       `json:"checked_at"`
	LatencyMS int64           `json:"latency_ms"`
}

type APIKey struct {
	Policy             AccessPolicy `json:"-"`
	AdminDisabled      bool         `json:"admin_disabled"`
	RateBP             int          `json:"-"`
	ID                 int64        `json:"id"`
	AccountID          int64        `json:"account_id"`
	Name               string       `json:"name"`
	KeyPrefix          string       `json:"key_prefix"`
	KeyLast4           string       `json:"key_last4"`
	KeyHash            string       `json:"-"`
	Enabled            bool         `json:"enabled"`
	ExpiresAt          *time.Time   `json:"expires_at"`
	AllowedAllBindings bool         `json:"allowed_all_bindings"`
	RPMLimit           int          `json:"rpm_limit"`
	TPMLimit           int          `json:"tpm_limit"`
	AccountPrepaid     bool         `json:"-"`
	LastUsedAt         *time.Time   `json:"last_used_at"`
	CreatedAt          time.Time    `json:"created_at"`
	UpdatedAt          time.Time    `json:"updated_at"`
	AccountName        string       `json:"account_name,omitempty"`
	BindingIDs         []int64      `json:"binding_ids,omitempty"`
}

// LedgerEntry 预付费账本条目（append-only，用于对账）。
type LedgerEntry struct {
	ID                int64     `json:"id"`
	KeyID             int64     `json:"key_id"`
	DeltaMicro        int64     `json:"delta_micro"`
	BalanceAfterMicro int64     `json:"balance_after_micro"`
	Reason            string    `json:"reason"`
	RefRequestID      string    `json:"ref_request_id"`
	Note              string    `json:"note"`
	Actor             string    `json:"actor"`
	CreatedAt         time.Time `json:"created_at"`
	KeyName           string    `json:"key_name,omitempty"`
	AccountID         int64     `json:"account_id"`
	LegacyKeySnapshot bool      `json:"legacy_key_snapshot,omitempty"`
}

type Budget struct {
	ID         int64     `json:"id"`
	Scope      string    `json:"scope"`
	ScopeID    int64     `json:"scope_id"`
	Period     string    `json:"period"`
	Unit       string    `json:"unit"`
	LimitMicro int64     `json:"limit_micro"`
	Enabled    bool      `json:"enabled"`
	Note       string    `json:"note"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	// 运行态（列表接口填充）
	UsedMicro      int64  `json:"used_micro"`
	ReservedMicro  int64  `json:"reserved_micro"`
	UsedTokens     int64  `json:"used_tokens"`
	ReservedTokens int64  `json:"reserved_tokens"`
	PeriodKey      string `json:"period_key,omitempty"`
	ScopeName      string `json:"scope_name,omitempty"`
}

type UsageLog struct {
	ID               int64     `json:"id"`
	RequestID        string    `json:"request_id"`
	AccountID        int64     `json:"account_id"`
	APIKeyID         int64     `json:"api_key_id"`
	BindingID        int64     `json:"binding_id"`
	SiteID           int64     `json:"site_id"`
	SiteModelID      int64     `json:"site_model_id"`
	Endpoint         string    `json:"endpoint"`
	Stream           bool      `json:"stream"`
	RequestedModel   string    `json:"requested_model"`
	UpstreamModel    string    `json:"upstream_model"`
	StatusCode       int       `json:"status_code"`
	UpstreamStatus   int       `json:"upstream_status"`
	ErrorCode        string    `json:"error_code"`
	ErrorMessage     string    `json:"error_message"`
	PromptTokens     int64     `json:"prompt_tokens"`
	CompletionTokens int64     `json:"completion_tokens"`
	TotalTokens      int64     `json:"total_tokens"`
	CachedTokens     int64     `json:"cached_tokens"`
	CacheWriteTokens int64     `json:"cache_write_tokens"`
	ReasoningTokens  int64     `json:"reasoning_tokens"`
	UsageEstimated   bool      `json:"usage_estimated"`
	CostMicro        int64     `json:"cost_micro"`
	ChargedMicro     int64     `json:"charged_micro"`
	LatencyMs        int       `json:"latency_ms"`
	TTFTMs           int       `json:"ttft_ms"`
	ClientIP         string    `json:"client_ip"`
	CreatedAt        time.Time `json:"created_at"`
	AccountName      string    `json:"account_name,omitempty"`
	KeyName          string    `json:"key_name,omitempty"`
	BindingName      string    `json:"binding_name,omitempty"`
	SiteName         string    `json:"site_name,omitempty"`
}

// UsageTotals 聚合结果
type UsageTotals struct {
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	TotalTokens      int64   `json:"total_tokens"`
	CachedTokens     int64   `json:"cached_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	ReasoningTokens  int64   `json:"reasoning_tokens"`
	CostMicro        int64   `json:"cost_micro"`
	ChargedMicro     int64   `json:"charged_micro"`
	AvgLatencyMs     int64   `json:"avg_latency_ms"`
	AvgTTFTMs        int64   `json:"avg_ttft_ms"`
	SuccessRate      float64 `json:"success_rate"`
}

type UsageSeriesPoint struct {
	Bucket           string  `json:"bucket"`
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CachedTokens     int64   `json:"cached_tokens"`
	CostMicro        int64   `json:"cost_micro"`
	ChargedMicro     int64   `json:"charged_micro"`
	AvgLatencyMs     float64 `json:"avg_latency_ms"`
}

type UsageBreakdownRow struct {
	ID               int64   `json:"id"`
	Name             string  `json:"name"`
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CachedTokens     int64   `json:"cached_tokens"`
	CostMicro        int64   `json:"cost_micro"`
	ChargedMicro     int64   `json:"charged_micro"`
	AvgLatencyMs     float64 `json:"avg_latency_ms"`
}

type AuditLog struct {
	ID        int64     `json:"id"`
	ActorID   int64     `json:"actor_id"`
	ActorName string    `json:"actor_name"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	TargetID  int64     `json:"target_id"`
	Detail    string    `json:"detail"`
	IP        string    `json:"ip"`
	CreatedAt time.Time `json:"created_at"`
}
