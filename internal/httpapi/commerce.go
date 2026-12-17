package httpapi

import (
	"fmt"
	"modles/internal/domain"
	"modles/internal/pricing"
	"modles/internal/store"
	"net/http"
	"strings"
	"time"
)

func (s *Server) registerCommerce(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/catalog", s.authed(false, s.catalog))
	m.HandleFunc("GET /api/v1/bindings/{id}/price-windows", s.authed(true, s.priceWindows))
	m.HandleFunc("PUT /api/v1/bindings/{id}/price-windows", s.authed(true, s.priceWindows))
	m.HandleFunc("GET /api/v1/reference-prices", s.authed(true, s.referencePrices))
	m.HandleFunc("POST /api/v1/reference-prices", s.authed(true, s.referencePrices))
	m.HandleFunc("GET /api/v1/bills/{id}", s.authed(false, s.bill))
	m.HandleFunc("GET /api/v1/profit", s.authed(true, s.profit))
	m.HandleFunc("GET /api/v1/pricing-groups", s.authed(true, s.groups))
	m.HandleFunc("POST /api/v1/pricing-groups", s.authed(true, s.changePricing))
	m.HandleFunc("POST /api/v1/site-models/{id}/probe", s.authed(true, s.probeModel))
}

type listing struct {
	Logo       string              `json:"logo,omitempty"`
	Category   string              `json:"category,omitempty"`
	Period     string              `json:"period,omitempty"`
	Windows    []store.PriceWindow `json:"windows,omitempty"`
	Regular    *pricing.Prices     `json:"regular_price,omitempty"`
	RegularMax *pricing.Prices     `json:"regular_max_price,omitempty"`
	ID         int64               `json:"id"`
	Model      string              `json:"model"`
	Protocols  []string            `json:"protocols"`
	Context    int                 `json:"context"`
	Stream     bool                `json:"stream"`
	Free       bool                `json:"free"`
	Ready      bool                `json:"ready"`
	Price      pricing.Prices      `json:"price"`
	MaxPrice   *pricing.Prices     `json:"max_price,omitempty"`
	Reference  *pricing.Prices     `json:"reference_price,omitempty"`
	Cost       *pricing.Prices     `json:"cost,omitempty"`
	Site       string              `json:"site,omitempty"`
}

// Customers select a binding, not a target. Combine only its eligible targets.
func (m *listing) includeTarget(t listing) {
	if len(t.Protocols) > len(m.Protocols) {
		// All targets support Chat and Messages, Responses is optional.
		m.Protocols = t.Protocols
	}
	m.Stream = m.Stream || t.Stream
	m.Context = min(m.Context, t.Context)
	if m.MaxPrice == nil {
		if m.Price == t.Price {
			return
		}
		upper := m.Price
		m.MaxPrice = &upper
	}
	lo, hi, p := &m.Price, m.MaxPrice, t.Price
	lo.In, hi.In = min(lo.In, p.In), max(hi.In, p.In)
	lo.Out, hi.Out = min(lo.Out, p.Out), max(hi.Out, p.Out)
	lo.CacheRead, hi.CacheRead = min(lo.CacheRead, p.CacheRead), max(hi.CacheRead, p.CacheRead)
	lo.CacheWrite, hi.CacheWrite = min(lo.CacheWrite, p.CacheWrite), max(hi.CacheWrite, p.CacheWrite)
}

func (s *Server) catalog(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	ctx := r.Context()
	account := scopeAccountID(u, queryInt(r, "account_id", 0))
	group, err := s.st.GroupFor(ctx, account)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	bindings, err := s.st.ListBindings(ctx)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	references, err := s.st.ReferencePrices(ctx)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	var items = []listing{}
	admin := u.Role == domain.RoleAdmin && queryStr(r, "manage") == "1"
	var policy domain.AccessPolicy
	if !admin && account > 0 {
		a, err := s.st.GetAccount(ctx, account)
		if err != nil {
			s.handleStoreErr(w, r, err, "账户")
			return
		}
		policy = a.Policy
	}
	at := time.Now()
	for _, b := range bindings {
		if !policy.Allows(b.ID) {
			continue
		}
		if !admin && !b.Enabled {
			continue
		}
		route, err := s.st.LoadRoute(ctx, b.PublicName)
		if err != nil {
			s.internalErr(w, r, err)
			return
		}
		start := len(items)
		active := route.At(at)
		items = appendCatalogRoute(items, active, group.Rate, admin)
		for i := start; i < len(items); i++ {
			items[i].Reference = references[b.ID]
			items[i].Category = b.Category
			items[i].Logo = b.Logo
			items[i].Period = active.Period
			if !admin && !route.Free && len(route.Windows) > 0 {
				for _, w := range route.Windows {
					items[i].Windows = append(items[i].Windows, w.ForAccount(group.Rate))
				}
				if regular := appendCatalogRoute(nil, route, group.Rate, false); len(regular) > 0 {
					items[i].Regular = &regular[0].Price
					items[i].RegularMax = regular[0].MaxPrice
				}
			}
		}
	}
	writeOK(w, map[string]any{"items": items, "base_url": strings.TrimRight(s.cfg.Console.PublicBaseURL, "/"), "rate_bp": group.Rate, "server_ms": at.UnixMilli()})
}

func (s *Server) priceWindows(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, "invalid_request", "无效绑定")
		return
	}
	b, err := s.st.GetBinding(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "绑定")
		return
	}
	if r.Method == http.MethodGet {
		route, err := s.st.LoadRoute(r.Context(), b.PublicName)
		if err != nil {
			s.handleStoreErr(w, r, err, "绑定")
			return
		}
		writeOK(w, map[string]any{"windows": route.Windows})
		return
	}
	var req struct {
		Windows []store.PriceWindow `json:"windows"`
	}
	if decodeJSON(r, &req) != nil || req.Windows == nil {
		writeErr(w, 400, "invalid_request", "请提交完整时段列表")
		return
	}
	if err := store.ValidateWindows(req.Windows); err != nil {
		writeErr(w, 400, "invalid_request", err.Error())
		return
	}
	if err := s.st.SetPriceWindows(r.Context(), id, req.Windows); err != nil {
		s.handleStoreErr(w, r, err, "绑定")
		return
	}
	s.audit(r, u, "price_windows", "binding", id, fmt.Sprintf("%s 设置 %d 个时段", b.PublicName, len(req.Windows)))
	writeOK(w, map[string]bool{"ok": true})
}

func (s *Server) referencePrices(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	if r.Method == http.MethodGet {
		prices, err := s.st.ReferencePrices(r.Context())
		if err != nil {
			s.internalErr(w, r, err)
			return
		}
		writeOK(w, map[string]any{"prices": prices})
		return
	}
	var req struct {
		Items []store.ReferencePrice `json:"items"`
	}
	if decodeJSON(r, &req) != nil || len(req.Items) == 0 || len(req.Items) > 1000 {
		writeErr(w, 400, "invalid_request", "请提交 1 到 1000 条官方价记录")
		return
	}
	seen := map[int64]bool{}
	for _, item := range req.Items {
		p := item.Price
		if item.ID <= 0 || item.Model == "" || seen[item.ID] || p == nil ||
			min(p.In, p.Out, p.CacheRead, p.CacheWrite) < 0 || max(p.In, p.Out, p.CacheRead, p.CacheWrite) > 9007199254740991 {
			writeErr(w, 400, "invalid_request", "模型重复或官方价格无效")
			return
		}
		seen[item.ID] = true
	}
	if err := s.st.SetReferencePrices(r.Context(), req.Items); err != nil {
		s.handleStoreErr(w, r, err, "模型绑定")
		return
	}
	s.audit(r, u, "reference_prices", "binding", 0, fmt.Sprintf("更新 %d 个模型的官方价", len(req.Items)))
	writeOK(w, map[string]any{"updated": len(req.Items)})
}

func appendCatalogRoute(items []listing, route *store.Route, rate int, admin bool) []listing {
	start := len(items)
	for i := range route.Targets {
		t := &route.Targets[i]
		if t.Priority < 0 {
			continue
		}
		q := route.Quote(t, rate)
		if !admin && !q.Ready() {
			continue
		}
		row := listing{ID: route.BindingID, Model: route.PublicName, Protocols: []string{"Chat", "Messages"}, Context: t.ContextWindow, Stream: t.SupportsStream, Free: q.Free, Ready: q.Ready(), Price: q.Sale}
		if t.SiteProtocol != domain.ProtocolAnthropic && t.SupportsResponses {
			row.Protocols = append(row.Protocols, "Responses")
		}
		if admin {
			row.Cost = &q.Cost
			row.Site = t.SiteName + " / " + t.UpstreamName
		} else if len(items) > start {
			items[start].includeTarget(row)
			continue
		}
		items = append(items, row)
	}
	return items
}

func (s *Server) bill(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, "invalid_request", "账单编号无效")
		return
	}
	l, err := s.st.GetUsageLog(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "请求")
		return
	}
	if u.Role != domain.RoleAdmin && (u.AccountID == nil || l.AccountID != *u.AccountID) {
		writeErr(w, 403, "forbidden", "无权查看该账单")
		return
	}
	q, err := s.st.Snapshot(r.Context(), l.RequestID)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	out := map[string]any{"request_id": l.RequestID, "charged": l.ChargedMicro, "estimated": l.UsageEstimated}
	if q != nil {
		p := q.Sale.WithCacheDefaults()
		parts := []map[string]any{}
		add := func(label string, n, price int64) {
			n = max(0, n)
			parts = append(parts, map[string]any{"label": label, "tokens": n, "price": price, "amount": pricing.Cost(pricing.Prices{In: price}, pricing.Usage{Prompt: n})})
		}
		add("普通输入", (pricing.Usage{Prompt: l.PromptTokens, Cached: l.CachedTokens, CacheWrite: l.CacheWriteTokens}).OrdinaryInput(), p.In)
		add("缓存读取", l.CachedTokens, p.CacheRead)
		add("缓存写入", l.CacheWriteTokens, p.CacheWrite)
		add("输出", l.CompletionTokens, p.Out)
		out["parts"] = parts
		out["rate_bp"] = q.RateBP
		out["period"] = q.Period
		if u.Role == domain.RoleAdmin && q.KnownCost() {
			out["cost"] = l.CostMicro
			out["profit"] = l.ChargedMicro - l.CostMicro
		}
	}
	writeOK(w, out)
}

func (s *Server) profit(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	f, ok := s.buildLogFilter(w, r, u)
	if !ok {
		return
	}
	rows, err := s.st.Profit(r.Context(), f)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"rows": rows})
}

func (s *Server) groups(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	rows, err := s.st.DB().QueryContext(r.Context(), "SELECT id,name,rate_bp FROM pricing_groups ORDER BY id")
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	defer rows.Close()
	groups := []store.PriceGroup{{Name: "标准", Rate: store.StandardRate}}
	for rows.Next() {
		var g store.PriceGroup
		if err := rows.Scan(&g.ID, &g.Name, &g.Rate); err != nil {
			s.internalErr(w, r, err)
			return
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		s.internalErr(w, r, err)
		return
	}
	links, err := s.st.DB().QueryContext(r.Context(), "SELECT account_id,group_id FROM account_pricing")
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	defer links.Close()
	members := map[int64]int64{}
	for links.Next() {
		var a, g int64
		if err := links.Scan(&a, &g); err != nil {
			s.internalErr(w, r, err)
			return
		}
		members[a] = g
	}
	if err := links.Err(); err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"groups": groups, "members": members})
}

func (s *Server) changePricing(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var in struct {
		store.PriceGroup
		Action string
		Free   *bool
	}
	ctx := r.Context()
	bad := func() { writeErr(w, 400, "invalid_request", "请检查定价参数和分组") }
	if decodeJSON(r, &in) != nil || in.ID < 0 {
		bad()
		return
	}
	db := s.st.DB()
	var err error
	switch in.Action {
	case "group":
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" || in.Name == "标准" || len([]rune(in.Name)) > 64 || in.Rate < 1 || in.Rate > 1000000 {
			bad()
			return
		}
		if in.ID == 0 {
			res, e := db.ExecContext(ctx, "INSERT INTO pricing_groups(name,rate_bp) VALUES(?,?)", in.Name, in.Rate)
			err = e
			if e == nil {
				in.ID, _ = res.LastInsertId()
			}
		} else {
			_, err = db.ExecContext(ctx, "UPDATE pricing_groups SET name=?,rate_bp=? WHERE id=?", in.Name, in.Rate, in.ID)
		}
	case "assign":
		var account int64
		account = queryInt(r, "account_id", 0)
		if _, e := s.st.GetAccount(ctx, account); e != nil {
			s.handleStoreErr(w, r, e, "账户")
			return
		}
		if in.ID == 0 {
			_, err = db.ExecContext(ctx, "DELETE FROM account_pricing WHERE account_id=?", account)
		} else {
			var exists int
			if e := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM pricing_groups WHERE id=?", in.ID).Scan(&exists); e != nil {
				s.internalErr(w, r, e)
				return
			}
			if exists != 1 {
				bad()
				return
			}
			_, err = db.ExecContext(ctx, "INSERT INTO account_pricing(account_id,group_id) VALUES(?,?) ON DUPLICATE KEY UPDATE group_id=VALUES(group_id)", account, in.ID)
		}
		in.Name = fmt.Sprintf("account=%d", account)
	case "free":
		if in.Free == nil {
			bad()
			return
		}
		if _, e := s.st.GetBinding(ctx, in.ID); e != nil {
			s.handleStoreErr(w, r, e, "绑定")
			return
		}
		if *in.Free {
			_, err = db.ExecContext(ctx, "INSERT IGNORE INTO free_bindings(binding_id) VALUES(?)", in.ID)
		} else {
			_, err = db.ExecContext(ctx, "DELETE FROM free_bindings WHERE binding_id=?", in.ID)
		}
		in.Name = fmt.Sprintf("free=%t", *in.Free)
	default:
		bad()
		return
	}
	if err != nil {
		s.handleStoreErr(w, r, err, "价格配置")
		return
	}
	s.audit(r, u, "pricing_"+in.Action, "pricing", in.ID, fmt.Sprintf("%s rate_bp=%d", in.Name, in.Rate))
	writeOK(w, map[string]any{"ok": true, "id": in.ID})
}
