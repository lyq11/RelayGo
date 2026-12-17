package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"modles/internal/auth"
	"modles/internal/config"
	"modles/internal/console"
	"modles/internal/domain"
	"modles/internal/httpapi"
	"modles/internal/quota"
	"modles/internal/relay"
	"modles/internal/store"
)

func main() {
	var cfgPath string
	flag.StringVar(&cfgPath, "config", "config.yaml", "配置文件路径")
	showEntry := flag.Bool("admin-entry", false, "打印本部署的管理员入口片段后退出")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load(cfgPath)
	if err != nil {
		logger.Error("加载配置失败", "err", err)
		os.Exit(1)
	}
	if *showEntry {
		os.Stdout.WriteString("/#/entry/" + auth.AdminEntry(cfg.Security.JWTSecret) + "\n")
		return
	}
	if lv := strings.ToLower(cfg.Server.LogLevel); lv == "debug" {
		logger = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
		slog.SetDefault(logger)
	}
	// 启动护栏提示（F04/F08）
	if cfg.IsDev() {
		logger.Warn("当前运行在 dev 模式（server.env=dev）：已跳过生产安全护栏，切勿直接对公网开放")
	} else {
		logger.Info("生产模式配置校验通过", "admin_addr", cfg.Server.AdminAddr,
			"tls_self_terminated", cfg.Server.TLSCertFile != "", "behind_tls_proxy", cfg.Server.BehindTLSProxy)
		if cfg.DB.AutoMigrate {
			logger.Warn("生产环境建议用独立发布步骤执行迁移（cmd/migrate）后再启动，db.auto_migrate 可设为 false")
		}
		if cfg.Outbound.AllowPrivate {
			logger.Warn("outbound.allow_private=true：网关可访问内网地址，请确保网络层已隔离敏感服务")
		}
	}
	logger.Info("RPM/TPM 限流与站点并发计数在进程内维护，仅对单实例精确（多实例部署前需共享限额，见 docs/PLAN.md）")

	ctx := context.Background()
	st, err := store.Open(ctx, cfg.DB.DSN, cfg.DB.MaxOpenConns, cfg.DB.MaxIdleConns, time.Duration(cfg.DB.ConnMaxLifeMs)*time.Millisecond)
	if err != nil {
		logger.Error("打开数据库失败", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	if cfg.DB.AutoMigrate {
		if err := st.Migrate(ctx); err != nil {
			logger.Error("执行数据库迁移失败", "err", err)
			os.Exit(1)
		}
	}

	if err := bootstrapAdmin(ctx, st, cfg, logger); err != nil {
		logger.Error("初始化管理员失败", "err", err)
		os.Exit(1)
	}

	q := quota.New(st)

	// ============================ relay 服务 ============================
	relayMux := http.NewServeMux()
	relaySrv := relay.New(st, cfg, q, logger)
	relaySrv.Register(relayMux)
	relayMux.HandleFunc("GET /healthz", healthz(st))

	// ============================ 控制台 / 管理 API 服务 ============================
	adminMux := http.NewServeMux()
	apiSrv := httpapi.New(st, cfg, logger)
	apiSrv.ModelHealth = relaySrv.ModelHealth
	apiSrv.Register(adminMux)
	console.Register(adminMux, cfg.Console.StaticDir)
	adminMux.HandleFunc("GET /healthz", healthz(st))

	// ============================ Prometheus 指标（仅管理面暴露） ============================
	procStart := time.Now()
	metricsReg := relaySrv.Metrics()
	metricsReg.RegisterFuncGauge("modles_uptime_seconds", "进程运行时间（秒）", func() float64 {
		return time.Since(procStart).Seconds()
	})
	metricsReg.RegisterFuncGauge("modles_settle_retries_pending", "待补偿的结算任务数（settle_retries 表）", func() float64 {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		n, err := st.CountSettleRetries(ctx)
		if err != nil {
			return math.NaN()
		}
		return float64(n)
	})
	metricsReg.RegisterFuncGauge("modles_reservations_open", "尚未结算的预授权数", func() float64 {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		n, err := st.CountOpenReservations(ctx)
		if err != nil {
			return math.NaN()
		}
		return float64(n)
	})
	metricsReg.SetGauge("modles_build_info", "构建信息", map[string]string{"env": cfg.Server.Env}, 1)
	adminMux.HandleFunc("GET /metrics", metricsReg.Handler())

	var servers []*http.Server

	handler := withMiddleware(relayMux, cfg)
	if cfg.Server.AdminAddr != "" {
		// 管理面独立端口：只暴露控制台 API + 静态资源
		servers = append(servers, &http.Server{Addr: cfg.Server.Addr, Handler: handler, ReadHeaderTimeout: 15 * time.Second})
		adminHandler := withMiddleware(adminMux, cfg)
		servers = append(servers, &http.Server{Addr: cfg.Server.AdminAddr, Handler: adminHandler, ReadHeaderTimeout: 15 * time.Second})
	} else {
		// 同端口：一个 mux 同时挂 relay + 控制台
		combined := http.NewServeMux()
		combined.Handle("/v1/", relayMux)
		combined.Handle("/responses", relayMux)
		combined.Handle("/responses/{$}", relayMux)
		combined.Handle("/user/balance", relayMux)
		combined.Handle("/", adminMux)
		// /v1/ 前缀整体交给 relayMux（其内部已按完整路径注册 /v1/chat/completions 等）；
		// /healthz、/api/* 与静态资源由 adminMux 处理
		servers = append(servers, &http.Server{Addr: cfg.Server.Addr, Handler: withMiddleware(combined, cfg), ReadHeaderTimeout: 15 * time.Second})
	}

	// ============================ 后台清理任务 ============================
	janitorCtx, stopJanitor := context.WithCancel(ctx)
	var workers sync.WaitGroup
	workers.Go(func() { janitor(janitorCtx, st, logger) })
	workers.Go(func() { settleRetryWorker(janitorCtx, st, logger) })
	workers.Go(func() { relaySrv.MonitorUpstreams(janitorCtx) })
	workers.Go(func() { apiSrv.MonitorBalances(janitorCtx) })

	// ============================ 启动 ============================
	errCh := make(chan error, len(servers))
	tlsOn := cfg.Server.TLSCertFile != "" && cfg.Server.TLSKeyFile != ""
	for _, srv := range servers {
		go func(s *http.Server) {
			logger.Info("服务已启动", "addr", s.Addr, "tls", tlsOn)
			var err error
			if tlsOn {
				err = s.ListenAndServeTLS(cfg.Server.TLSCertFile, cfg.Server.TLSKeyFile)
			} else {
				err = s.ListenAndServe()
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}(srv)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		logger.Info("收到退出信号，开始优雅关闭", "signal", sig.String())
	case err := <-errCh:
		logger.Error("服务异常退出", "err", err)
	}

	stopJanitor()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout())
	defer cancel()
	for _, srv := range servers {
		workers.Go(func() {
			if err := srv.Shutdown(shutdownCtx); err != nil {
				logger.Warn("关闭服务超时", "err", err)
				_ = srv.Close()
			}
		})
	}
	workers.Wait()
	logger.Info("已退出")
}

// bootstrapAdmin 首次启动时按配置创建管理员账号。
func bootstrapAdmin(ctx context.Context, st *store.Store, cfg *config.Config, logger *slog.Logger) error {
	n, err := st.CountUsers(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	username := cfg.Security.AdminUsername
	password := cfg.Security.AdminPassword
	if username == "" {
		username = "admin"
	}
	if password == "" {
		// 生成随机密码并打印一次
		pw, err := auth.RandomToken(9)
		if err != nil {
			return err
		}
		password = pw
		logger.Warn("未配置管理员密码，已生成随机密码，请立即登录后修改",
			"username", username, "password", password)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	u := &domain.ConsoleUser{Username: username, PasswordHash: hash, Role: domain.RoleAdmin, Status: 1}
	if err := st.CreateUser(ctx, u); err != nil {
		if store.IsDuplicate(err) {
			return nil
		}
		return err
	}
	logger.Info("已创建初始管理员", "username", username)
	return nil
}

// janitor 定期释放异常残留的预授权（进程崩溃、未完成结算的请求）。
func janitor(ctx context.Context, st *store.Store, logger *slog.Logger) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cutoff := time.Now().Add(-10 * time.Minute)
			n, err := st.ReleaseStaleReservations(ctx, cutoff)
			if err != nil {
				logger.Error("清理过期预授权失败", "err", err)
				continue
			}
			if n > 0 {
				logger.Warn("已释放过期预授权", "count", n)
			}
		}
	}
}

// ============================ 结算失败补偿（F03） ============================

const maxSettleRetryAttempts = 10

// settleRetryWorker 周期性重试结算队列里的任务。
// 结算终态失败时（数据库不可用等），请求数据已落 settle_retries，这里负责补账，
// 直到成功或达到最大次数（达到后拉长间隔并打 Error 日志，交由人工对账）。
func settleRetryWorker(ctx context.Context, st *store.Store, logger *slog.Logger) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			processSettleRetries(ctx, st, logger)
		}
	}
}

func processSettleRetries(ctx context.Context, st *store.Store, logger *slog.Logger) {
	items, err := st.DueSettleRetries(ctx, time.Now(), 50)
	if err != nil {
		logger.Error("读取待重试结算失败", "err", err)
		return
	}
	for _, it := range items {
		var req store.SettleRequest
		if jerr := json.Unmarshal(it.Payload, &req); jerr != nil {
			logger.Error("待重试结算数据损坏，已删除并需人工对账", "err", jerr, "request_id", it.RequestID)
			_ = st.DeleteSettleRetry(ctx, it.RequestID)
			continue
		}
		if req.RequestID == "" {
			req.RequestID = it.RequestID
		}
		if err := st.Settle(ctx, &req); err != nil {
			attempts := it.Attempts + 1
			next := time.Now().Add(settleRetryBackoff(attempts))
			if attempts >= maxSettleRetryAttempts {
				next = time.Now().Add(24 * time.Hour)
				logger.Error("结算重试多次失败，需人工对账（request_id、payload 保留在 settle_retries 表）",
					"request_id", it.RequestID, "attempts", attempts, "err", err)
			} else {
				logger.Warn("结算重试失败", "request_id", it.RequestID, "attempts", attempts, "err", err)
			}
			_ = st.BumpSettleRetry(ctx, it.RequestID, err.Error(), attempts, next)
			continue
		}
		_ = st.DeleteSettleRetry(ctx, it.RequestID)
		logger.Info("结算重试成功", "request_id", it.RequestID, "attempts", it.Attempts+1)
	}
}

func settleRetryBackoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := 5 * time.Second << uint(attempts-1)
	if d > 10*time.Minute {
		d = 10 * time.Minute
	}
	return d
}

func healthz(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		status := http.StatusOK
		dbOK := true
		if err := st.DB().PingContext(ctx); err != nil {
			dbOK = false
			status = http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": dbOK, "db": dbOK, "time": time.Now()})
	}
}

// withMiddleware 组合：recover + CORS。
func withMiddleware(next http.Handler, cfg *config.Config) http.Handler {
	origins := map[string]bool{}
	for _, o := range cfg.Console.CORSOrigins {
		origins[strings.TrimRight(o, "/")] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic recovered", "panic", rec, "path", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"code":"internal_error","message":"服务内部错误"}}`))
			}
		}()
		if o := r.Header.Get("Origin"); o != "" && len(origins) > 0 && origins[strings.TrimRight(o, "/")] {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", o)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
