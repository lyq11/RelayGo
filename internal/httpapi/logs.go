package httpapi

import (
	"net/http"
	"time"

	"modles/internal/domain"
	"modles/internal/store"
)

func nowFunc() time.Time { return time.Now() }

// buildLogFilter 解析查询参数并套用账户角色限制。
func (s *Server) buildLogFilter(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) (store.LogFilter, bool) {
	f := store.LogFilter{}
	from, to, err := parseTimeRange(r, 7)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", err.Error())
		return f, false
	}
	f.From = &from
	f.To = &to
	f.AccountID = queryInt(r, "account_id", 0)
	f.APIKeyID = queryInt(r, "api_key_id", 0)
	f.BindingID = queryInt(r, "binding_id", 0)
	f.SiteID = queryInt(r, "site_id", 0)
	f.Model = queryStr(r, "model")
	f.Status = queryStr(r, "status")
	f.RequestID = queryStr(r, "request_id")
	f.Endpoint = queryStr(r, "endpoint")
	f.Page = int(queryInt(r, "page", 1))
	f.PageSize = int(queryInt(r, "page_size", 50))
	if f.PageSize <= 0 || f.PageSize > 500 {
		f.PageSize = 50
	}
	if u.Role == domain.RoleAccount {
		if u.AccountID == nil {
			writeErr(w, 403, "forbidden", "账户未绑定")
			return f, false
		}
		f.SiteID = 0
		f.Customer = true
		f.AccountID = *u.AccountID
	}
	return f, true
}

func customerLog(l *domain.UsageLog) {
	l.CostMicro = 0
	l.SiteID = 0
	l.SiteModelID = 0
	l.SiteName = ""
	l.UpstreamModel = ""
	l.ErrorMessage = ""
}

func (s *Server) handleListLogs(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	f, ok := s.buildLogFilter(w, r, u)
	if !ok {
		return
	}
	items, total, err := s.st.ListUsageLogs(r.Context(), f)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	if u.Role == domain.RoleAccount {
		for i := range items {
			customerLog(&items[i])
		}
	}
	writeOK(w, map[string]any{
		"items": items, "total": total, "page": f.Page, "page_size": f.PageSize,
	})
}

func (s *Server) handleGetLog(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的日志 id")
		return
	}
	l, err := s.st.GetUsageLog(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "日志")
		return
	}
	if u.Role == domain.RoleAccount && (u.AccountID == nil || *u.AccountID != l.AccountID) {
		writeErr(w, http.StatusForbidden, "forbidden", "无权查看他人的日志")
		return
	}
	if u.Role == domain.RoleAccount {
		customerLog(l)
	}
	writeOK(w, l)
}

func (s *Server) handleStatsOverview(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	f, ok := s.buildLogFilter(w, r, u)
	if !ok {
		return
	}
	totals, err := s.st.UsageTotals(r.Context(), f)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	if u.Role == domain.RoleAccount {
		totals.CostMicro = 0
	}
	writeOK(w, map[string]any{
		"totals": totals,
		"from":   f.From,
		"to":     f.To,
	})
}

func (s *Server) handleStatsTimeseries(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	f, ok := s.buildLogFilter(w, r, u)
	if !ok {
		return
	}
	interval := queryStr(r, "interval")
	if interval == "" {
		interval = "day"
		if f.From != nil && f.To != nil && f.To.Sub(*f.From) <= 48*time.Hour {
			interval = "hour"
		}
	}
	points, err := s.st.UsageTimeseries(r.Context(), f, interval)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	if u.Role == domain.RoleAccount {
		for i := range points {
			points[i].CostMicro = 0
		}
	}
	writeOK(w, map[string]any{"interval": interval, "points": points})
}

func (s *Server) handleStatsBreakdown(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	f, ok := s.buildLogFilter(w, r, u)
	if !ok {
		return
	}
	dim := queryStr(r, "dimension")
	if dim == "" {
		dim = "binding"
	}
	if u.Role == domain.RoleAccount && dim == "site" {
		writeErr(w, 403, "forbidden", "站点维度仅管理员可用")
		return
	}
	switch dim {
	case "account", "key", "binding", "site", "endpoint":
	default:
		writeErr(w, http.StatusBadRequest, "invalid_request", "dimension 只能是 account/key/binding/site/endpoint")
		return
	}
	rows, err := s.st.UsageBreakdown(r.Context(), f, dim)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	if u.Role == domain.RoleAccount {
		for i := range rows {
			rows[i].CostMicro = 0
		}
	}
	writeOK(w, map[string]any{"dimension": dim, "rows": rows})
}

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	page := int(queryInt(r, "page", 1))
	pageSize := int(queryInt(r, "page_size", 50))
	items, total, err := s.st.ListAudit(r.Context(), page, pageSize)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"items": items, "total": total, "page": page, "page_size": pageSize})
}
