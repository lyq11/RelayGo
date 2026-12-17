package relay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"modles/internal/clientip"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"modles/internal/auth"
	"modles/internal/config"
	"modles/internal/domain"
	"modles/internal/metrics"
	"modles/internal/outbound"
	"modles/internal/pricing"
	"modles/internal/quota"

	"modles/internal/store"
)

const (
	endpointChat        = "chat.completions"
	endpointCompletions = "completions"
	endpointEmbeddings  = "embeddings"
	endpointResponses   = "responses"
	endpointMessages    = "messages" // 下游用 Anthropic 协议接入，内部转换成 chat.completions 转发
)

// Server 是 OpenAI 兼容的中转入口。
type Server struct {
	st      *store.Store
	trusted []*net.IPNet
	cfg     *config.Config
	quota   *quota.Service

	aesKey []byte
	pepper string
	client *http.Client
	routes *routeCache

	log      *slog.Logger
	metrics  *metrics.Registry
	health   modelHealth
	sessions sessionRoutes
}

func New(st *store.Store, cfg *config.Config, q *quota.Service, logger *slog.Logger) *Server {
	return &Server{
		st:  st,
		cfg: cfg, trusted: cfg.TrustedProxyNets(),
		quota: q,

		aesKey: auth.DeriveKey(cfg.Security.KeySecret),
		pepper: cfg.Security.KeySecret,
		client: outbound.NewHTTPClient(outboundPolicy(cfg), cfg.ConnectTimeout()),
		routes: newRouteCache(2 * time.Second),

		log:     logger,
		metrics: metrics.New(),
	}
}

// Metrics 暴露进程内指标注册表（由 main 挂到 /metrics，并注册数据库侧 gauge）。
func (s *Server) Metrics() *metrics.Registry { return s.metrics }

func outboundPolicy(cfg *config.Config) outbound.Policy {
	return outbound.Policy{
		AllowPrivate:   cfg.Outbound.AllowPrivate,
		AllowHosts:     cfg.Outbound.AllowHosts,
		AllowRedirects: cfg.Outbound.AllowRedirects,
	}
}

// Register 注册下游 OpenAI 兼容路由。
func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/balance", s.handleBalance)
	mux.HandleFunc("GET /user/balance", s.handleBalance)
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		s.handleProxy(w, r, endpointChat)
	})
	mux.HandleFunc("POST /v1/completions", func(w http.ResponseWriter, r *http.Request) {
		s.handleProxy(w, r, endpointCompletions)
	})
	mux.HandleFunc("POST /v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		s.handleProxy(w, r, endpointEmbeddings)
	})
	for _, path := range []string{"/v1/responses", "/v1/responses/{$}", "/responses", "/responses/{$}"} {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			s.handleProxy(w, r, endpointResponses)
		})
	}
	mux.HandleFunc("POST /v1/messages", func(w http.ResponseWriter, r *http.Request) {
		s.handleProxy(w, r, endpointMessages)
	})
	mux.HandleFunc("POST /v1/messages/count_tokens", s.handleCountTokens)
	mux.HandleFunc("GET /v1/models", s.handleModels)
}

// ============================ 单次请求的追踪与结算 ============================

type ctxTracker struct {
	s        *Server
	reqID    string
	start    time.Time
	key      *domain.APIKey
	route    *store.Route
	target   *store.RouteTarget
	endpoint string
	stream   bool

	requestedModel string
	clientIP       string
	ttftMs         int

	usage          UsageInfo
	statusCode     int
	upstreamStatus int
	errorCode      string
	errorMessage   string

	estPrompt int64 // 请求体估算的 prompt tokens（无 usage 时兜底）
	anthropic bool  // 下游是否用 Anthropic 协议（/v1/messages），响应需要转回 Anthropic 格式

	attempts []store.AttemptRecord // 上游尝试记录（成功/失败都记）

	// TPM 预扣与结算调整
	tpmEst     int64
	tpmBuckets []store.Bucket
	settled    bool
	recoverAt  time.Time
	lastSaved  time.Time
	savedUsage UsageInfo
}

// recordAttempt 记录一次上游尝试（用于排查与对账）。
func (t *ctxTracker) recordAttempt(cand *store.RouteTarget, status int, errCode, errMsg string, started time.Time) {
	if cand == nil {
		return
	}
	t.attempts = append(t.attempts, store.AttemptRecord{
		RequestID:    t.reqID,
		AttemptNo:    len(t.attempts) + 1,
		SiteID:       cand.SiteID,
		SiteModelID:  cand.SiteModelID,
		Endpoint:     t.endpoint,
		Stream:       t.stream,
		StatusCode:   status,
		ErrorCode:    errCode,
		ErrorMessage: truncateString(errMsg, 300),
		LatencyMs:    int(time.Since(started).Milliseconds()),
	})

	// 指标：上游尝试结果
	result := "ok"
	switch {
	case errCode == "upstream_error":
		result = "retry"
	case errCode != "" || status >= 400:
		result = "failed"
	}
	t.s.metrics.IncCounter("modles_upstream_attempts_total", "上游尝试次数（按结果）",
		map[string]string{"endpoint": t.endpoint, "result": result}, 1)
}

// fail 记录错误并写回 OpenAI 风格错误响应。
func (t *ctxTracker) fail(w http.ResponseWriter, status int, code, message string) {
	t.statusCode = status
	t.errorCode = code
	t.errorMessage = message
	if t.anthropic {
		writeAnthropicError(w, status, code, message)
		return
	}
	writeOpenAIError(w, status, code, message)
}

func (t *ctxTracker) settlement(ui UsageInfo) *store.SettleRequest {
	actualTotal := ui.Total
	if actualTotal == 0 {
		actualTotal = ui.Prompt + ui.Completion
	}
	var cost, charged int64
	var snapshot *store.PriceSnapshot
	if t.target != nil && (ui.Found || ui.Estimated) {
		quote := t.route.Quote(t.target, t.key.RateBP)
		snapshot = &quote
		cost = pricing.Cost(quote.Cost, ui.toPricing())
		charged = pricing.Cost(quote.Sale, ui.toPricing())
	}

	req := &store.SettleRequest{Snapshot: snapshot,
		RequestID:        t.reqID,
		CostMicro:        cost,
		ChargedMicro:     charged,
		PromptTokens:     ui.Prompt,
		CompletionTokens: ui.Completion,
		TotalTokens:      actualTotal,
		CachedTokens:     ui.Cached,
		CacheWriteTokens: ui.CacheWrite,
		ReasoningTokens:  ui.Reasoning,
		UsageEstimated:   ui.Estimated,
		Endpoint:         t.endpoint,
		Stream:           t.stream,
		RequestedModel:   t.requestedModel,
		StatusCode:       t.statusCode,
		UpstreamStatus:   t.upstreamStatus,
		ErrorCode:        t.errorCode,
		ErrorMessage:     t.errorMessage,
		LatencyMs:        int(time.Since(t.start).Milliseconds()),
		TTFTMs:           t.ttftMs,
		ClientIP:         t.clientIP,
		Now:              time.Now(),
	}
	if t.key != nil {
		req.APIKeyID = t.key.ID
		req.Prepaid = &t.key.AccountPrepaid
		req.AccountID = t.key.AccountID
	}
	if t.route != nil {
		req.BindingID = t.route.BindingID
	}
	if t.target != nil {
		req.SiteID = t.target.SiteID
		req.SiteModelID = t.target.SiteModelID
		req.UpstreamModel = t.target.UpstreamName
	}

	return req
}

// finish 统一结算：释放预授权、累加实际用量、写明细日志；同时回补多预扣的 TPM。
func (t *ctxTracker) finish() {
	if t.settled {
		return
	}
	t.settled = true

	actualTotal := t.usage.Total
	if actualTotal == 0 {
		actualTotal = t.usage.Prompt + t.usage.Completion
	}
	if len(t.tpmBuckets) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if _, err := t.s.st.ChargeLimits(ctx, t.tpmBuckets, actualTotal-t.tpmEst, true); err != nil {
			t.s.log.Error("TPM adjustment failed", "request", t.reqID, "err", err)
		}
		cancel()
	}

	req := t.settlement(t.usage)
	cost := req.CostMicro
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	// ============================ Prometheus 指标 ============================
	result := "ok"
	if t.statusCode >= 400 || t.errorCode != "" {
		result = "error"
	}
	streamLabel := "false"
	if t.stream {
		streamLabel = "true"
	}
	t.s.metrics.IncCounter("modles_relay_requests_total", "中继请求总数",
		map[string]string{"endpoint": t.endpoint, "stream": streamLabel, "result": result}, 1)
	if t.errorCode != "" {
		t.s.metrics.IncCounter("modles_relay_errors_total", "中继错误数（按错误码）",
			map[string]string{"code": t.errorCode}, 1)
	}
	for kind, v := range map[string]int64{
		"prompt": t.usage.Prompt, "completion": t.usage.Completion, "cached": t.usage.Cached,
		"cache_write": t.usage.CacheWrite, "reasoning": t.usage.Reasoning,
	} {
		if v > 0 {
			t.s.metrics.IncCounter("modles_relay_tokens_total", "中继 token 总数（按种类）",
				map[string]string{"kind": kind}, float64(v))
		}
	}
	if cost > 0 {
		t.s.metrics.IncCounter("modles_relay_cost_micro_total", "上游成本（微美元）", nil, float64(cost))
	}

	// 上游尝试记录（best-effort）
	if len(t.attempts) > 0 {
		if err := t.s.st.InsertAttempts(ctx, t.attempts); err != nil {
			t.s.log.Error("写入上游尝试记录失败", "err", err, "request_id", t.reqID)
		}
	}

	if err := t.s.st.Settle(ctx, req); err != nil {
		// 结算终态失败：入重试队列由后台任务补偿，绝不静默丢账
		t.s.log.Error("结算失败，进入重试队列", "err", err, "request_id", t.reqID)
		payload, perr := json.Marshal(req)
		if perr != nil {
			t.s.log.Error("序列化待结算数据失败，需人工对账", "err", perr, "request_id", t.reqID)
			return
		}
		retryCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if qerr := t.s.st.EnqueueSettleRetry(retryCtx, t.reqID, payload, err.Error()); qerr != nil {
			t.s.log.Error("结算重试入队失败，需人工对账", "err", qerr, "request_id", t.reqID)
		}
		return
	}
	charged := req.ChargedMicro
	if charged > 0 {
		t.s.metrics.IncCounter("modles_relay_charged_micro_total", "对外扣费（微美元）", nil, float64(charged))
	}
}

// ============================ 主流程 ============================

func (s *Server) handleProxy(w http.ResponseWriter, r *http.Request, endpoint string) {
	start := time.Now()
	reqID := newRequestID()
	w.Header().Set("X-Request-Id", reqID)

	t := &ctxTracker{
		s:         s,
		reqID:     reqID,
		start:     start,
		endpoint:  endpoint,
		clientIP:  clientip.FromRequest(r, s.trusted),
		anthropic: endpoint == endpointMessages,
	}
	defer t.finish()
	s.metrics.AddGauge("modles_relay_inflight", "当前处理中的中继请求数", nil, 1)
	defer s.metrics.AddGauge("modles_relay_inflight", "当前处理中的中继请求数", nil, -1)

	ctx := r.Context()
	// 单个下游请求的总耗时上限（含所有重试）；只约束上游访问，DB 操作仍用原始 ctx
	upCtx, cancelUp := context.WithTimeout(ctx, s.cfg.MaxTotalDuration())
	defer cancelUp()

	// ① 鉴权
	secret := extractAPIKey(r)
	if secret == "" {
		t.fail(w, http.StatusUnauthorized, "invalid_api_key", "缺少 API Key（请用 Authorization: Bearer sk-...）")
		return
	}
	key, accountStatus, err := s.st.GetKeyByHash(ctx, auth.LookupAPIKeyHash(s.pepper, secret))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			t.fail(w, http.StatusUnauthorized, "invalid_api_key", "API Key 无效")
			return
		}
		s.internalError(t, w, err)
		return
	}
	t.key = key
	if !key.Enabled {
		t.fail(w, http.StatusForbidden, "key_disabled", "该 API Key 已被禁用")
		return
	}
	if key.ExpiresAt != nil && time.Now().After(*key.ExpiresAt) {
		t.fail(w, http.StatusForbidden, "key_expired", "该 API Key 已过期")
		return
	}
	if accountStatus != 1 {
		t.fail(w, http.StatusForbidden, "account_disabled", "所属账户已被停用")
		return
	}
	_ = s.st.TouchKeyUsed(ctx, key.ID, start)

	// ② 读取请求体
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.cfg.Relay.MaxBodyBytes))
	if err != nil {
		t.fail(w, http.StatusRequestEntityTooLarge, "payload_too_large", "请求体过大或读取失败")
		return
	}
	if len(body) == 0 {
		t.fail(w, http.StatusBadRequest, "invalid_request", "请求体为空")
		return
	}

	// ③ 解析请求
	var payload map[string]any
	dec := json.NewDecoder(bytesReader(body))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		t.fail(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}
	model, _ := payload["model"].(string)
	if strings.TrimSpace(model) == "" {
		t.fail(w, http.StatusBadRequest, "invalid_request", "缺少 model 字段")
		return
	}
	if t.anthropic {
		// Anthropic /v1/messages → OpenAI chat/completions
		converted, cerr := anthropicToOpenAI(payload)
		if cerr != nil {
			t.fail(w, http.StatusBadRequest, "invalid_request", cerr.Error())
			return
		}
		payload = converted
	}
	t.requestedModel = model
	stream, _ := payload["stream"].(bool)
	t.stream = stream

	// ④ 解析绑定层路由
	route, err := s.routes.get(ctx, s.st, model)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			t.fail(w, http.StatusNotFound, "model_not_found", fmt.Sprintf("模型 %s 不存在或未发布", model))
			return
		}
		s.internalError(t, w, err)
		return
	}
	if !route.Enabled {
		t.fail(w, http.StatusNotFound, "model_not_found", fmt.Sprintf("模型 %s 已下线", model))
		return
	}
	if !key.Policy.Allows(route.BindingID) || !key.AllowedAllBindings && !containsInt64(key.BindingIDs, route.BindingID) {
		t.fail(w, http.StatusForbidden, "model_not_allowed", fmt.Sprintf("该 API Key 未被授权使用模型 %s", model))
		return
	}
	route = route.At(start)
	t.route = route

	// ⑤ RPM 限流
	now := start
	if !t.takeLimits(ctx, w, "rpm", 1, key.Policy.RPM, key.RPMLimit, route.RPMLimit) {
		return
	}
	// ⑥ 候选上游
	targets := orderTargets(route, stream, endpoint, s.health.down)
	if len(targets) == 0 {
		msg := "该模型暂无可用上游"
		if stream {
			msg = "该模型暂无支持流式的上游"
		}
		t.fail(w, http.StatusServiceUnavailable, "no_available_target", msg)
		return
	}

	priced := targets[:0]
	for _, candidate := range targets {
		if route.Quote(candidate, key.RateBP).Ready() {
			priced = append(priced, candidate)
		}
	}
	if len(priced) == 0 {
		t.fail(w, http.StatusServiceUnavailable, "price_not_configured", "该模型尚未配置完整售价，请联系管理员")
		return
	}
	targets = priced

	// ⑦ 预估用量（用于预授权与 TPM）
	charsPerToken := s.cfg.Relay.EstimateCharsPerToken
	estPrompt := pricing.EstimatePrompt(len(body), charsPerToken)
	t.estPrompt = estPrompt
	capOut := route.MaxOutputTokensCap
	if capOut <= 0 {
		capOut = s.cfg.Relay.DefaultMaxOutputTokens
	}
	// 生效的输出上限同时写回上游请求体：上游请求、预授权、TPM 用同一个值（F01）
	estOutput, valid := estimateOutput(payload, endpoint, int64(capOut))
	if !valid || estOutput > math.MaxInt64-estPrompt {
		t.fail(w, 400, "invalid_request", "输出上限必须是正整数，n 和 best_of 须为 1 到 128 的整数")
		return
	}
	tpmEst := estPrompt + estOutput

	if !t.takeLimits(ctx, w, "tpm", tpmEst, key.Policy.TPM, key.TPMLimit, route.TPMLimit) {
		return
	}
	// ⑧ 选目标并转发
	var (
		resp    *http.Response
		lastErr error

		lastCode int
		triedAny bool
	)

	maxAttempts := s.cfg.MaxAttempts()
	attemptNo := 0
	session, sticky := routingSession(r.Header, payload, endpoint, key.AccountID, key.ID, route.BindingID)
	for len(targets) > 0 {
		if upCtx.Err() != nil {
			lastErr = upCtx.Err()
			break
		}
		if attemptNo >= maxAttempts {
			lastErr = fmt.Errorf("已达到最大上游尝试次数 %d", maxAttempts)
			break
		}
		cand := targets[0]
		var pin *sessionPin
		if sticky {
			pin, cand = s.sessions.choose(session, route, targets)
			if cand == nil {
				t.fail(w, http.StatusServiceUnavailable, "session_target_unavailable", "当前会话的线路不支持此请求或暂不可用")
				return
			}
			i := slices.Index(targets, cand)
			targets = slices.Delete(targets, i, i+1)
		} else {
			targets = targets[1:]
		}
		if s.quota.SiteOverBudget(ctx, cand.SiteID, now) {
			lastErr = fmt.Errorf("上游站点 %s 预算已用尽", cand.SiteName)
			if sticky {
				break
			}
			continue
		}
		admitted, slotErr := s.st.AcquireSlot(upCtx, cand.SiteID, cand.SiteMaxConc, reqID, s.cfg.MaxTotalDuration()+time.Minute)
		if slotErr != nil {
			s.internalError(t, w, slotErr)
			return
		}
		if !admitted {
			lastErr = fmt.Errorf("上游站点 %s 并发已满", cand.SiteName)
			if sticky {
				t.fail(w, http.StatusTooManyRequests, "session_target_busy", "当前会话线路繁忙，请稍后重试")
				return
			}
			continue
		}
		quote := route.Quote(cand, key.RateBP)
		reserveCost := pricing.Cost(quote.Cost, pricing.Usage{Prompt: estPrompt, Completion: estOutput})
		reserveCharged := pricing.Cost(quote.Sale, pricing.Usage{Prompt: estPrompt, Completion: estOutput})
		var walletHold int64
		if key.AccountPrepaid {
			// Allow one input token per byte plus framing. Actual usage still wins.
			walletHold = pricing.Cost(quote.Sale, pricing.Usage{Prompt: pricing.EstimatePrompt(len(body), 1), Completion: estOutput})
		}
		if err := s.quota.Reserve(upCtx, quota.ReserveInput{
			RequestID:      reqID,
			AccountID:      key.AccountID,
			KeyID:          key.ID,
			BindingID:      route.BindingID,
			SiteID:         cand.SiteID,
			ReserveCost:    reserveCost,
			ReserveCharged: reserveCharged,
			WalletHold:     walletHold,
			ReserveTokens:  tpmEst,
			Prepaid:        key.AccountPrepaid,
			Now:            now,
		}); err != nil {
			s.releaseSlot(cand, reqID)
			var be *store.BudgetExceededError
			if errors.As(err, &be) {
				s.metrics.IncCounter("modles_budget_rejected_total", "被预算拦截的请求数",
					map[string]string{"scope": be.Scope}, 1)
				if be.Scope == domain.ScopeSite {
					lastErr = fmt.Errorf("上游站点 %s 预算不足", cand.SiteName)
					if sticky {
						break
					}
					continue
				}
				t.fail(w, http.StatusPaymentRequired, "insufficient_quota", budgetMessage(be))
				return
			}
			var bale *store.BalanceExceededError
			if errors.As(err, &bale) {
				s.metrics.IncCounter("modles_budget_rejected_total", "被预算拦截的请求数",
					map[string]string{"scope": "balance"}, 1)
				t.fail(w, http.StatusPaymentRequired, "insufficient_quota",
					fmt.Sprintf("该账户预付费余额不足（余额 %s，本次需要 %s，请充值后重试）",
						pricing.FormatUSD(bale.Balance), pricing.FormatUSD(bale.Need)))
				return
			}
			s.internalError(t, w, err)
			return
		}

		triedAny = true
		attemptNo++
		startedAt := time.Now()
		var beforeRetry func()
		if attemptNo < maxAttempts {
			beforeRetry = func() {
				t.recordAttempt(cand, http.StatusBadRequest, "upstream_error", "上游不接受注入的 stream_options", startedAt)
				attemptNo++
				startedAt = time.Now()
			}
		}
		r2, err := s.attemptTarget(upCtx, cand, endpoint, payload, stream, beforeRetry)
		if err != nil || r2 == nil {
			s.releaseSlot(cand, reqID)
			releaseErr := s.releaseReservations(reqID)
			lastErr = err
			if lastErr == nil {
				lastErr = errors.New("上游无响应")
			}
			t.recordAttempt(cand, 0, "upstream_call_failed", lastErr.Error(), startedAt)
			if err != nil && upCtx.Err() == nil {
				s.health.put(cand.SiteModelID, startedAt, "down", "真实请求连接失败或中断", false)
			}
			var dnsErr *net.DNSError
			if err != nil && !isSafeRetryError(err) && !(sticky && errors.As(err, &dnsErr)) {
				if releaseErr != nil {
					s.log.Error("上游结果未知且预授权释放失败", "err", releaseErr, "request_id", reqID)
				}
				// 结果未知的失败（超时、连接中断等）：不自动换上游重试，避免上游已处理却重复扣费
				t.fail(w, http.StatusBadGateway, "upstream_result_unknown",
					"上游调用中断，结果未知")
				return
			}
			if releaseErr != nil {
				s.internalError(t, w, releaseErr)
				return
			}
			if sticky {
				if err == nil || upCtx.Err() != nil {
					break
				}
				s.sessions.disconnected(pin)
			}
			continue
		}
		if r2.StatusCode == 401 || r2.StatusCode == 403 || r2.StatusCode >= 500 || r2.StatusCode == 429 || r2.StatusCode == 408 {
			s.health.put(cand.SiteModelID, startedAt, "down", fmt.Sprintf("真实请求返回 HTTP %d", r2.StatusCode), false)
		} else if r2.StatusCode >= 200 && r2.StatusCode < 300 {
			s.health.put(cand.SiteModelID, startedAt, "ok", "真实请求已收到成功响应", false)
		}

		// 5xx / 429 / 408 且还有别的候选与尝试额度 → 换下一个上游重试
		if (r2.StatusCode >= 500 || r2.StatusCode == 429 || r2.StatusCode == 408 || r2.StatusCode == 401 || r2.StatusCode == 403) &&
			!sticky && len(targets) > 0 && attemptNo < maxAttempts {

			r2.Body.Close()
			lastCode = r2.StatusCode
			s.releaseSlot(cand, reqID)
			releaseErr := s.releaseReservations(reqID)
			lastErr = fmt.Errorf("上游 %s 返回 %d", cand.SiteName, r2.StatusCode)
			t.recordAttempt(cand, r2.StatusCode, "upstream_error", lastErr.Error(), startedAt)
			if releaseErr != nil {
				s.internalError(t, w, releaseErr)
				return
			}
			continue
		}

		resp = r2
		t.target = cand
		t.recordAttempt(cand, r2.StatusCode, "", "", startedAt)
		break
	}

	// 所有候选都失败
	if resp == nil {
		if lastCode > 0 {
			t.statusCode = lastCode
			t.upstreamStatus = lastCode
			t.fail(w, lastCode, "upstream_error", "上游请求失败")
			return
		}
		code := "upstream_unavailable"
		msg := "上游调用失败"
		status := http.StatusBadGateway
		if !triedAny && lastErr != nil && strings.Contains(lastErr.Error(), "预算") {
			code = "insufficient_quota"
			status = http.StatusPaymentRequired
		}
		t.fail(w, status, code, msg)
		return
	}
	defer func() {
		resp.Body.Close()
		if t.target != nil {
			s.releaseSlot(t.target, reqID)
		}
	}()

	t.upstreamStatus = resp.StatusCode

	// 上游错误正文可能包含站点地址或凭证，只对外返回状态。
	if resp.StatusCode >= 400 {
		msg := "上游请求失败"
		if stream && resp.StatusCode == 400 {
			if b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192)); bytesContains(b, "stream_options") {
				msg = "上游拒绝了 stream_options 参数"
			}
		}
		t.fail(w, resp.StatusCode, "upstream_error", msg)
		return
	}

	if stream && isEventStream(resp) {
		deadline, _ := upCtx.Deadline()
		t.recoverAt = deadline.Add(time.Minute)
		if t.anthropic {
			s.pipeAnthropicStream(w, r, t, resp)
			return
		}
		s.pipeStream(w, r, t, resp)
		return
	}

	// 非流式：缓冲整个响应，解析 usage 后原样返回
	b, err := readAllLimited(resp.Body, s.cfg.Relay.MaxResponseBytes)
	if err != nil {
		if errors.Is(err, errResponseTooLarge) {
			t.fail(w, http.StatusBadGateway, "upstream_response_too_large",
				fmt.Sprintf("上游响应超过大小上限 %d 字节，已中止返回（可调大 relay.max_response_bytes）", s.cfg.Relay.MaxResponseBytes))
			return
		}
		t.fail(w, http.StatusBadGateway, "upstream_read_error", "读取上游响应失败")
		return
	}
	if ui, ok := ExtractUsageFromJSON(b); ok {
		t.usage = ui
	} else {
		// 上游没返回 usage：用请求体与响应文本兜底估算，绝不静默按 0 计费
		ui := UsageInfo{
			Prompt:     t.estPrompt,
			Completion: pricing.EstimateText(ExtractResponseText(b), charsPerToken),
			Estimated:  true,
		}
		if endpoint == endpointEmbeddings {
			ui.Completion = 0
		}
		ui.Total = ui.Prompt + ui.Completion
		t.usage = ui
	}
	t.statusCode = resp.StatusCode
	if t.anthropic {
		out, ok := openAIToAnthropic(b, t.requestedModel)
		if !ok {
			t.fail(w, http.StatusBadGateway, "upstream_bad_response", "上游响应无法转换为 Anthropic 格式")
			return
		}
		t.finish()
		writeRawJSON(w, resp.StatusCode, out)
		return
	}
	t.finish()
	writeRawJSON(w, resp.StatusCode, b)
}

// internalError 处理内部错误。
func (s *Server) internalError(t *ctxTracker, w http.ResponseWriter, err error) {
	s.log.Error("中继内部错误", "err", err, "request_id", t.reqID)
	t.fail(w, http.StatusInternalServerError, "internal_error", "服务内部错误")
}

// releaseReservations 释放某次请求尚未结算的预授权（切换上游重试时用）。
func (s *Server) releaseReservations(reqID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.st.ReleaseReservations(ctx, reqID); err != nil {
		return fmt.Errorf("释放请求 %s 的预授权失败: %w", reqID, err)
	}
	return nil
}

// ============================ 上游请求 ============================

// beforeRetry 为 nil 时禁止兼容重试，否则在发送前计入全局尝试预算。
func (s *Server) attemptTarget(ctx context.Context, cand *store.RouteTarget, endpoint string, payload map[string]any, stream bool, beforeRetry func()) (*http.Response, error) {
	// Anthropic 原生上游：请求体转换成 /v1/messages 格式，响应再转回 OpenAI 形状
	if isAnthropicUpstream(cand.SiteProtocol) {
		if !anthropicUpstreamSupportsEndpoint(endpoint) {
			return nil, fmt.Errorf("站点 %s 是 Anthropic 协议，不支持 %s 端点", cand.SiteName, endpoint)
		}
		out, cerr := openAIToAnthropicRequest(payload, cand.UpstreamName)
		if cerr != nil {
			return nil, cerr
		}
		resp, err := s.sendUpstream(ctx, cand, endpoint, out)
		if err != nil {
			return nil, err
		}
		return s.adaptAnthropicUpstreamResponse(resp, stream, cand)
	}

	injected := false
	out := shallowCopy(payload)
	out["model"] = cand.UpstreamName
	if stream && endpoint == endpointChat && cand.InjectStreamUsage {
		injected = ensureIncludeUsage(out)
	}
	resp, err := s.sendUpstream(ctx, cand, endpoint, out)
	if err != nil {
		return nil, err
	}
	// 某些兼容层不认 stream_options：去掉注入重试一次
	if beforeRetry != nil && injected && resp.StatusCode == http.StatusBadRequest {
		b, readErr := io.ReadAll(io.LimitReader(resp.Body, 8192))
		if readErr != nil {
			resp.Body.Close()
			return nil, readErr
		}
		if ctx.Err() == nil && bytesContains(b, "stream_options") {
			resp.Body.Close()
			out2 := shallowCopy(payload)
			out2["model"] = cand.UpstreamName
			delete(out2, "stream_options")
			beforeRetry()
			return s.sendUpstream(ctx, cand, endpoint, out2)
		}
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytesReader(b), resp.Body), resp.Body}
	}
	return resp, nil
}

func (s *Server) sendUpstream(ctx context.Context, cand *store.RouteTarget, endpoint string, payload map[string]any) (*http.Response, error) {
	outBody, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	url := strings.TrimRight(cand.BaseURL, "/") + upstreamPathFor(cand.SiteProtocol, endpoint)
	timeout := cand.SiteTimeoutMs
	if timeout <= 0 {
		timeout = s.cfg.Relay.DefaultTimeoutMs
	}
	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytesReader(outBody))
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if stream, _ := payload["stream"].(bool); stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	s.setUpstreamHeaders(req, cand.SiteProtocol, cand.SiteAPIKeyEnc, cand.SiteHeaders)
	resp, err := s.client.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &cancelReadCloser{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

func (s *Server) setUpstreamHeaders(req *http.Request, protocol string, key []byte, headers map[string]string) {
	if len(key) > 0 {
		if plain, derr := auth.Decrypt(s.aesKey, key); derr == nil && len(plain) > 0 {
			if isAnthropicUpstream(protocol) {
				req.Header.Set("x-api-key", string(plain))
				req.Header.Set("anthropic-version", anthropicAPIVersion)
			} else {
				req.Header.Set("Authorization", "Bearer "+string(plain))
			}
		}
	}
	if isAnthropicUpstream(protocol) && req.Header.Get("anthropic-version") == "" {
		req.Header.Set("anthropic-version", anthropicAPIVersion)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
}

// adaptAnthropicUpstreamResponse 把 Anthropic 上游的响应转换成网关内部统一的 OpenAI 形状。
// 错误响应（>=400）原样透传：Anthropic 错误结构 {"type":"error","error":{...}} 能被通用解析器识别。
func (s *Server) adaptAnthropicUpstreamResponse(resp *http.Response, stream bool, cand *store.RouteTarget) (*http.Response, error) {
	if resp.StatusCode >= 400 {
		return resp, nil
	}
	// 流式：把上游 SSE 包一层后台翻译器，产出 OpenAI chunk 流
	if stream && isEventStream(resp) {
		resp.Body = anthropicStreamToOpenAI(resp.Body, cand.UpstreamName, s.cfg.Relay.StreamLineMaxBytes)
		return resp, nil
	}
	// 非流式：读整包翻译
	raw, err := readAllLimited(resp.Body, s.cfg.Relay.MaxResponseBytes)
	resp.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("读取 Anthropic 上游响应失败: %w", err)
	}
	translated, terr := anthropicToOpenAIResponse(raw, cand.UpstreamName)
	if terr != nil {
		return nil, terr
	}
	resp.Body = io.NopCloser(bytesReader(translated))
	resp.ContentLength = int64(len(translated))
	resp.Header.Set("Content-Length", fmt.Sprintf("%d", len(translated)))
	resp.Header.Set("Content-Type", "application/json")
	return resp, nil
}

type cancelReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelReadCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

func upstreamPath(endpoint string) string {
	switch endpoint {
	case endpointChat:
		return "/chat/completions"
	case endpointCompletions:
		return "/completions"
	case endpointEmbeddings:
		return "/embeddings"
	case endpointResponses:
		return "/responses"
	case endpointMessages:
		return "/chat/completions" // Anthropic 接入统一走上游 chat/completions
	}
	return "/"
}

// ============================ /v1/models ============================

// handleCountTokens 是 Anthropic 的辅助端点：估算输入 token 数。
// 本地按字符数估算（不发上游、不计费、不占预算）。
func (s *Server) handleCountTokens(w http.ResponseWriter, r *http.Request) {
	secret := extractAPIKey(r)
	if secret == "" {
		writeAnthropicError(w, http.StatusUnauthorized, "invalid_api_key", "缺少 API Key")
		return
	}
	key, accountStatus, err := s.st.GetKeyByHash(r.Context(), auth.LookupAPIKeyHash(s.pepper, secret))
	if err != nil {
		writeAnthropicError(w, http.StatusUnauthorized, "invalid_api_key", "API Key 无效")
		return
	}
	if !key.Enabled || accountStatus != 1 {
		writeAnthropicError(w, http.StatusForbidden, "key_disabled", "API Key 或账户不可用")
		return
	}
	if key.ExpiresAt != nil && time.Now().After(*key.ExpiresAt) {
		writeAnthropicError(w, http.StatusForbidden, "key_expired", "该 API Key 已过期")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.cfg.Relay.MaxBodyBytes))
	if err != nil || len(body) == 0 {
		writeAnthropicError(w, http.StatusBadRequest, "invalid_request", "请求体为空或过大")
		return
	}
	est := pricing.EstimatePrompt(len(body), s.cfg.Relay.EstimateCharsPerToken)
	writeJSON(w, http.StatusOK, map[string]any{"input_tokens": est})
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	secret := extractAPIKey(r)
	if secret == "" {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid_api_key", "缺少 API Key")
		return
	}
	key, accountStatus, err := s.st.GetKeyByHash(r.Context(), auth.LookupAPIKeyHash(s.pepper, secret))
	if err != nil {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid_api_key", "API Key 无效")
		return
	}
	if !key.Enabled || accountStatus != 1 {
		writeOpenAIError(w, http.StatusForbidden, "key_disabled", "API Key 或账户不可用")
		return
	}
	if key.ExpiresAt != nil && time.Now().After(*key.ExpiresAt) {
		writeOpenAIError(w, 403, "key_expired", "该 API Key 已过期")
		return
	}
	bindings, err := s.st.ListBindings(r.Context())
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "internal_error", "查询模型列表失败")
		return
	}
	data := make([]map[string]any, 0, len(bindings))
	at := time.Now()
	for _, b := range bindings {
		if !b.Enabled {
			continue
		}
		if !key.Policy.Allows(b.ID) || !key.AllowedAllBindings && !containsInt64(key.BindingIDs, b.ID) {
			continue
		}
		route, err := s.routes.get(r.Context(), s.st, b.PublicName)
		if err != nil {
			continue
		}
		route = route.At(at)
		ready := false
		for i := range route.Targets {
			target := &route.Targets[i]
			if target.Priority >= 0 && route.Quote(target, key.RateBP).Ready() {
				ready = true
				break
			}
		}
		if !ready {
			continue
		}
		data = append(data, map[string]any{
			"id":       b.PublicName,
			"object":   "model",
			"created":  b.CreatedAt.Unix(),
			"owned_by": "modles",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

// ============================ 工具函数 ============================

func newRequestID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return "req_" + hex.EncodeToString(b)
}

func extractAPIKey(r *http.Request) string {
	if v := r.Header.Get("Authorization"); v != "" {
		if len(v) > 7 && strings.EqualFold(v[:7], "Bearer ") {
			return strings.TrimSpace(v[7:])
		}
		return strings.TrimSpace(v)
	}
	if v := r.Header.Get("x-api-key"); v != "" {
		return strings.TrimSpace(v)
	}
	if v := r.Header.Get("api-key"); v != "" {
		return strings.TrimSpace(v)
	}
	return ""
}

func ensureIncludeUsage(payload map[string]any) bool {
	so, ok := payload["stream_options"].(map[string]any)
	if !ok || so == nil {
		payload["stream_options"] = map[string]any{"include_usage": true}
		return true
	}
	if v, ok := so["include_usage"].(bool); ok && v {
		return false
	}
	so = shallowCopy(so)
	so["include_usage"] = true
	payload["stream_options"] = so
	return true
}

func shallowCopy(m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}

func containsInt64(list []int64, v int64) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func budgetMessage(be *store.BudgetExceededError) string {
	if be.Scope != domain.ScopeAccount && be.Scope != domain.ScopeKey {
		return "共享预算不足，请联系管理员"
	}
	scopeName := map[string]string{
		domain.ScopeGlobal:  "平台总额度",
		domain.ScopeAccount: "账户预算",
		domain.ScopeKey:     "该 API Key 的预算",
		domain.ScopeBinding: "该模型预算",
		domain.ScopeSite:    "上游站点预算",
	}[be.Scope]
	if scopeName == "" {
		scopeName = be.Scope
	}
	if be.Unit == domain.BudgetUnitTokens {
		return fmt.Sprintf("%s 已用尽或本次请求将要超支（上限 %d tokens，已用+预留 %d tokens）",
			scopeName, be.Limit, be.Used)
	}
	return fmt.Sprintf("%s 已用尽或本次请求将要超支（上限 %s，已用+预留 %s）",
		scopeName, pricing.FormatUSD(be.Limit), pricing.FormatUSD(be.Used))
}

func isEventStream(resp *http.Response) bool {
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	return strings.Contains(ct, "text/event-stream")
}

func truncateString(s string, n int) string {
	s = strings.ToValidUTF8(s, "�")
	for i := range s {
		if n <= 0 {
			return s[:i]
		}
		n--
	}
	return s
}

func (s *Server) releaseSlot(c *store.RouteTarget, id string) {
	if c.SiteMaxConc <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := s.st.DB().ExecContext(ctx, "DELETE FROM site_slots WHERE site_id=? AND request_id=?", c.SiteID, id); err != nil {
		s.log.Error("site slot release failed", "request", id, "err", err)
	}
}
func (t *ctxTracker) takeLimits(ctx context.Context, w http.ResponseWriter, kind string, cost int64, account, key, binding int) bool {
	var buckets []store.Bucket
	add := func(scope string, id int64, cap int) {
		if cap > 0 {
			buckets = append(buckets, store.Bucket{Name: fmt.Sprintf("%s:%s:%d", kind, scope, id), Scope: scope, Capacity: cap})
		}
	}
	add("account", t.key.AccountID, account)
	add("key", t.key.ID, key)
	add("binding", t.route.BindingID, binding)
	blocked, err := t.s.st.ChargeLimits(ctx, buckets, cost, false)
	if err != nil {
		t.s.internalError(t, w, err)
		return false
	}
	if blocked != "" {
		t.s.metrics.IncCounter("modles_ratelimit_rejected_total", "被限流拒绝的请求数", map[string]string{"dimension": blocked, "kind": kind}, 1)
		t.fail(w, 429, "rate_limit_exceeded", map[string]string{"account": "账户", "key": "API Key", "binding": "模型"}[blocked]+"触发 "+strings.ToUpper(kind)+" 限流")
		return false
	}
	if kind == "tpm" {
		t.tpmEst = cost
		t.tpmBuckets = buckets
	}
	return true
}

// Only the owner wallet is visible to a downstream API key.
func (s *Server) handleBalance(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	secret := extractAPIKey(r)
	if secret == "" {
		writeOpenAIError(w, 401, "invalid_api_key", "缺少 API Key")
		return
	}
	key, status, err := s.st.GetKeyByHash(r.Context(), auth.LookupAPIKeyHash(s.pepper, secret))
	if err != nil {
		writeOpenAIError(w, 401, "invalid_api_key", "API Key 无效")
		return
	}
	if !key.Enabled || status != 1 || key.ExpiresAt != nil && !key.ExpiresAt.After(time.Now()) {
		writeOpenAIError(w, 403, "key_disabled", "密钥或账户不可用")
		return
	}
	amount, err := s.st.GetAccountBalance(r.Context(), key.AccountID)
	if err != nil {
		writeOpenAIError(w, 500, "internal_error", "查询失败")
		return
	}
	total := pricing.FormatUSD(amount)
	writeJSON(w, 200, map[string]any{"prepaid": key.AccountPrepaid, "balance_micro": amount, "is_available": !key.AccountPrepaid || amount > 0, "balance_infos": []map[string]string{{"currency": "USD", "total_balance": total, "granted_balance": "0.000000", "topped_up_balance": total}}})
}
