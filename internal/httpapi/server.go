package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"modles/internal/auth"
	"modles/internal/config"
	"modles/internal/domain"
	"modles/internal/outbound"
	"modles/internal/ratelimit"
	"modles/internal/store"
)

// Server 是控制台/管理 API（/api/v1）。
type Server struct {
	ModelHealth  func() map[int64]domain.UpstreamHealth
	st           *store.Store
	cfg          *config.Config
	log          *slog.Logger
	jwtSecret    []byte
	aesKey       []byte
	pepper       string
	loginLimiter *ratelimit.Limiter
	probeClient  *http.Client
	outbound     outbound.Policy
	trustedNets  []*net.IPNet
}

func New(st *store.Store, cfg *config.Config, logger *slog.Logger) *Server {
	policy := outbound.Policy{
		AllowPrivate:   cfg.Outbound.AllowPrivate,
		AllowHosts:     cfg.Outbound.AllowHosts,
		AllowRedirects: false, // 探测上游列表不允许跟随重定向
	}
	probe := outbound.NewHTTPClient(policy, cfg.ConnectTimeout())
	probe.Timeout = 20 * time.Second
	return &Server{
		st:           st,
		cfg:          cfg,
		log:          logger,
		jwtSecret:    []byte(cfg.Security.JWTSecret),
		aesKey:       auth.DeriveKey(cfg.Security.KeySecret),
		pepper:       cfg.Security.KeySecret,
		loginLimiter: ratelimit.New(),
		probeClient:  probe,
		outbound:     policy,
		trustedNets:  cfg.TrustedProxyNets(),
	}
}

type apiHandler func(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser)

// Register 注册控制台 API 路由。
func (s *Server) Register(mux *http.ServeMux) {
	s.registerCommerce(mux)
	s.registerCLIProxy(mux)
	mux.HandleFunc("GET /api/v1/announcement", s.authed(false, s.announcement))
	mux.HandleFunc("PUT /api/v1/announcement", s.authed(true, s.publishAnnouncement))
	mux.HandleFunc("POST /api/v1/announcement/read", s.authed(false, s.readAnnouncement))
	s.registerBalances(mux)
	// 认证
	mux.HandleFunc("GET /api/v1/auth/registration", func(w http.ResponseWriter, r *http.Request) {
		writeOK(w, map[string]bool{"enabled": s.cfg.Server.AllowRegistration})
	})
	mux.HandleFunc("POST /api/v1/auth/register", s.handleRegister)
	mux.HandleFunc("POST /api/v1/auth/entry", s.checkEntry)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("GET /api/v1/auth/me", s.authed(false, s.handleMe))
	mux.HandleFunc("POST /api/v1/auth/password", s.authed(false, s.handleChangePassword))

	// 账户 & 控制台用户（仅管理员）
	mux.HandleFunc("GET /api/v1/accounts", s.authed(true, s.handleListAccounts))
	mux.HandleFunc("POST /api/v1/accounts", s.authed(true, s.handleCreateAccount))
	mux.HandleFunc("PUT /api/v1/accounts/{id}", s.authed(true, s.handleUpdateAccount))
	mux.HandleFunc("DELETE /api/v1/accounts/{id}", s.authed(true, s.handleDeleteAccount))
	mux.HandleFunc("GET /api/v1/users", s.authed(true, s.handleListUsers))
	mux.HandleFunc("POST /api/v1/users", s.authed(true, s.handleCreateUser))
	mux.HandleFunc("PUT /api/v1/users/{id}", s.authed(true, s.handleUpdateUser))
	mux.HandleFunc("DELETE /api/v1/users/{id}", s.authed(true, s.handleDeleteUser))

	// 上游站点 / 上游模型
	mux.HandleFunc("GET /api/v1/sites", s.authed(true, s.handleListSites))
	mux.HandleFunc("POST /api/v1/sites", s.authed(true, s.handleCreateSite))
	mux.HandleFunc("PUT /api/v1/sites/{id}", s.authed(true, s.handleUpdateSite))
	mux.HandleFunc("DELETE /api/v1/sites/{id}", s.authed(true, s.handleDeleteSite))
	mux.HandleFunc("POST /api/v1/sites/{id}/test", s.authed(true, s.handleTestSite))
	mux.HandleFunc("POST /api/v1/sites/{id}/sync-models", s.authed(true, s.handleSyncSiteModels))
	mux.HandleFunc("GET /api/v1/site-models", s.authed(true, s.handleListSiteModels))
	mux.HandleFunc("POST /api/v1/site-models", s.authed(true, s.handleCreateSiteModel))
	mux.HandleFunc("PUT /api/v1/site-models/{id}", s.authed(true, s.handleUpdateSiteModel))
	mux.HandleFunc("DELETE /api/v1/site-models/{id}", s.authed(true, s.handleDeleteSiteModel))

	// 绑定层
	mux.HandleFunc("GET /api/v1/bindings", s.authed(true, s.handleListBindings))
	mux.HandleFunc("GET /api/v1/model-health", s.authed(true, func(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
		items := map[int64]domain.UpstreamHealth{}
		if s.ModelHealth != nil {
			items = s.ModelHealth()
		}
		writeOK(w, map[string]any{"items": items})
	}))
	mux.HandleFunc("POST /api/v1/bindings", s.authed(true, s.handleCreateBinding))
	mux.HandleFunc("PUT /api/v1/bindings/{id}", s.authed(true, s.handleUpdateBinding))
	mux.HandleFunc("DELETE /api/v1/bindings/{id}", s.authed(true, s.handleDeleteBinding))
	mux.HandleFunc("POST /api/v1/bindings/{id}/targets", s.authed(true, s.handleCreateTarget))
	mux.HandleFunc("PUT /api/v1/bindings/{id}/targets/{tid}", s.authed(true, s.handleUpdateTarget))
	mux.HandleFunc("DELETE /api/v1/bindings/{id}/targets/{tid}", s.authed(true, s.handleDeleteTarget))

	// 下游 API Key
	mux.HandleFunc("GET /api/v1/keys", s.authed(false, s.handleListKeys))
	mux.HandleFunc("POST /api/v1/keys", s.authed(false, s.handleCreateKey))
	mux.HandleFunc("POST /api/v1/keys/{id}/cc-switch", s.authed(false, s.handleSwitchCredential))
	mux.HandleFunc("PUT /api/v1/keys/{id}", s.authed(false, s.handleUpdateKey))
	mux.HandleFunc("DELETE /api/v1/keys/{id}", s.authed(false, s.handleDeleteKey))
	mux.HandleFunc("POST /api/v1/vouchers", s.authed(true, s.issueVouchers))
	mux.HandleFunc("GET /api/v1/vouchers", s.authed(true, s.listVouchers))
	mux.HandleFunc("POST /api/v1/vouchers/{id}/void", s.authed(true, s.voidVoucher))
	mux.HandleFunc("POST /api/v1/redeem", s.authed(false, s.redeemVoucher))
	mux.HandleFunc("POST /api/v1/accounts/{id}/topup", s.authed(true, s.handleTopUpAccount))
	mux.HandleFunc("GET /api/v1/accounts/{id}/ledger", s.authed(false, s.handleAccountLedger))
	for _, route := range []string{"POST /api/v1/keys/{id}/topup", "GET /api/v1/keys/{id}/ledger"} {
		mux.HandleFunc(route, s.authed(false, func(w http.ResponseWriter, r *http.Request, _ *domain.ConsoleUser) {
			writeErr(w, http.StatusGone, "account_wallet_required", "钱包已迁移到账户，请使用账户充值或账本接口")
		}))
	}

	// 预算
	mux.HandleFunc("GET /api/v1/budgets", s.authed(false, s.handleListBudgets))
	mux.HandleFunc("POST /api/v1/budgets", s.authed(true, s.handleCreateBudget))
	mux.HandleFunc("PUT /api/v1/budgets/{id}", s.authed(true, s.handleUpdateBudget))
	mux.HandleFunc("DELETE /api/v1/budgets/{id}", s.authed(true, s.handleDeleteBudget))

	// 日志 / 统计
	mux.HandleFunc("GET /api/v1/logs", s.authed(false, s.handleListLogs))
	mux.HandleFunc("GET /api/v1/logs/{id}", s.authed(false, s.handleGetLog))
	mux.HandleFunc("GET /api/v1/stats/overview", s.authed(false, s.handleStatsOverview))
	mux.HandleFunc("GET /api/v1/stats/timeseries", s.authed(false, s.handleStatsTimeseries))
	mux.HandleFunc("GET /api/v1/stats/breakdown", s.authed(false, s.handleStatsBreakdown))
	mux.HandleFunc("GET /api/v1/audit-logs", s.authed(true, s.handleListAudit))
}

// ============================ 中间件 ============================

func (s *Server) authed(adminOnly bool, h apiHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := ""
		if v := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(v), "bearer ") {
			token = strings.TrimSpace(v[7:])
		}
		if token == "" {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "未登录")
			return
		}
		claims, err := auth.VerifyJWT(s.jwtSecret, token)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "登录状态已失效，请重新登录")
			return
		}
		u, err := s.st.GetUser(r.Context(), claims.Sub)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "用户不存在")
			return
		}
		if claims.SessionVersion != u.SessionVersion {
			writeErr(w, 401, "expired", "账号信息已变更，请重新登录")
			return
		}
		if u.Status != 1 {
			writeErr(w, http.StatusForbidden, "user_disabled", "用户已被停用")
			return
		}
		if u.Role != domain.RoleAdmin && (u.Role != domain.RoleAccount || u.AccountID == nil || *u.AccountID <= 0) {
			writeErr(w, 403, "invalid_account", "请联系管理员绑定账户")
			return
		}
		if adminOnly && u.Role != domain.RoleAdmin {
			writeErr(w, http.StatusForbidden, "forbidden", "需要管理员权限")
			return
		}
		h(w, r, u)
	}
}

// ============================ 响应工具 ============================

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeOK(w http.ResponseWriter, v any) {
	writeJSON(w, http.StatusOK, v)
}

func writeErr(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"code": code, "message": message},
	})
}

func (s *Server) internalErr(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("控制台 API 内部错误", "err", err, "path", r.URL.Path)
	writeErr(w, http.StatusInternalServerError, "internal_error", "服务内部错误")
}

func (s *Server) handleStoreErr(w http.ResponseWriter, r *http.Request, err error, what string) {
	var inUse store.ErrInUse
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", what+"不存在")
	case errors.As(err, &inUse):
		writeErr(w, http.StatusConflict, "in_use", inUse.Error())
	case store.IsDuplicate(err):
		writeErr(w, http.StatusConflict, "duplicate", what+"已存在（唯一字段冲突）")
	default:
		s.internalErr(w, r, err)
	}
}

func decodeJSON(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return errors.New("请求体为空")
	}
	return json.Unmarshal(body, v)
}

func pathID(r *http.Request, name string) (int64, error) {
	v := r.PathValue(name)
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("非法的 id")
	}
	return id, nil
}

func queryInt(r *http.Request, name string, def int64) int64 {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}

func queryStr(r *http.Request, name string) string {
	return strings.TrimSpace(r.URL.Query().Get(name))
}

// parseTimeRange 解析 from/to（支持 RFC3339 或 2006-01-02）。
func parseTimeRange(r *http.Request, defDays int) (from, to time.Time, err error) {
	now := time.Now()
	to = now
	from = now.AddDate(0, 0, -defDays)
	if v := queryStr(r, "from"); v != "" {
		from, err = parseFlexTime(v)
		if err != nil {
			return
		}
	}
	if v := queryStr(r, "to"); v != "" {
		to, err = parseFlexTime(v)
		if err != nil {
			return
		}
	}
	return from, to, nil
}

func parseFlexTime(v string) (time.Time, error) {
	layouts := []string{time.RFC3339, time.DateTime, "2006-01-02T15:04:05", "2006-01-02T15:04", time.DateOnly}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, v, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("时间格式不正确: " + v)
}

func (s *Server) audit(r *http.Request, u *domain.ConsoleUser, action, target string, targetID int64, detail string) {
	ip := clientIP(r, s.trustedNets)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
	defer cancel()
	if err := s.st.InsertAudit(ctx, &domain.AuditLog{
		ActorID: u.ID, ActorName: u.Username, Action: action,
		Target: target, TargetID: targetID, Detail: detail, IP: ip,
	}); err != nil {
		s.log.Error("审计写入失败", "actor_id", u.ID, "action", action, "target", target, "target_id", targetID, "err", err)
	}
}
