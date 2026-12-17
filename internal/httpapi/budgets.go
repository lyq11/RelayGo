package httpapi

import (
	"net/http"

	"modles/internal/domain"
	"modles/internal/store"
)

var validScopes = map[string]bool{
	domain.ScopeGlobal: true, domain.ScopeAccount: true, domain.ScopeKey: true,
	domain.ScopeBinding: true, domain.ScopeSite: true,
}

var validPeriods = map[string]bool{
	domain.PeriodTotal: true, domain.PeriodDay: true, domain.PeriodMonth: true,
}

var validUnits = map[string]bool{
	domain.BudgetUnitMicro: true, domain.BudgetUnitTokens: true,
}

func (s *Server) fillBudgetScopeNames(r *http.Request, list []domain.Budget) {
	accounts, _ := s.st.ListAccounts(r.Context(), "")
	keys, _ := s.st.ListKeys(r.Context(), 0, "")
	bindings, _ := s.st.ListBindings(r.Context())
	sites, _ := s.st.ListSites(r.Context())

	accName := map[int64]string{}
	for _, a := range accounts {
		accName[a.ID] = a.Name
	}
	keyName := map[int64]string{}
	for _, k := range keys {
		keyName[k.ID] = k.Name
	}
	bindName := map[int64]string{}
	for _, b := range bindings {
		bindName[b.ID] = b.PublicName
	}
	siteName := map[int64]string{}
	for _, st := range sites {
		siteName[st.ID] = st.Name
	}
	for i := range list {
		switch list[i].Scope {
		case domain.ScopeGlobal:
			list[i].ScopeName = "平台全局"
		case domain.ScopeAccount:
			list[i].ScopeName = accName[list[i].ScopeID]
		case domain.ScopeKey:
			list[i].ScopeName = keyName[list[i].ScopeID]
		case domain.ScopeBinding:
			list[i].ScopeName = bindName[list[i].ScopeID]
		case domain.ScopeSite:
			list[i].ScopeName = siteName[list[i].ScopeID]
		}
	}
}

func (s *Server) handleListBudgets(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	all, err := s.st.ListBudgets(r.Context())
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	s.fillBudgetScopeNames(r, all)

	if u.Role == domain.RoleAccount {
		if u.AccountID == nil {
			writeErr(w, 403, "forbidden", "账户未绑定")
			return
		}
		keys, err := s.st.ListKeys(r.Context(), *u.AccountID, "")
		if err != nil {
			s.internalErr(w, r, err)
			return
		}
		ownKeys := map[int64]bool{}
		for _, k := range keys {
			ownKeys[k.ID] = true
		}
		filtered := make([]domain.Budget, 0, len(all))
		for _, b := range all {

			if b.Scope == domain.ScopeAccount && b.ScopeID == *u.AccountID {
				filtered = append(filtered, b)
				continue
			}
			if b.Scope == domain.ScopeKey && ownKeys[b.ScopeID] {
				filtered = append(filtered, b)
				continue
			}
		}
		all = filtered
	}
	writeOK(w, map[string]any{"items": all, "total": len(all)})
}

func (s *Server) handleCreateBudget(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var req struct {
		Scope      string `json:"scope"`
		ScopeID    int64  `json:"scope_id"`
		Period     string `json:"period"`
		Unit       string `json:"unit"`
		LimitMicro int64  `json:"limit_micro"`
		Enabled    *bool  `json:"enabled"`
		Note       string `json:"note"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if !validScopes[req.Scope] {
		writeErr(w, http.StatusBadRequest, "invalid_request", "scope 只能是 global/account/key/binding/site")
		return
	}
	if req.Period == "" {
		req.Period = domain.PeriodTotal
	}
	if !validPeriods[req.Period] {
		writeErr(w, http.StatusBadRequest, "invalid_request", "period 只能是 total/day/month")
		return
	}
	if req.Unit == "" {
		req.Unit = domain.BudgetUnitMicro
	}
	if !validUnits[req.Unit] {
		writeErr(w, http.StatusBadRequest, "invalid_request", "unit 只能是 micro（微美元）或 tokens（token 数）")
		return
	}
	if req.LimitMicro <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid_request", "limit_micro 必须大于 0（unit=tokens 时表示 token 上限）")
		return
	}
	if req.Scope == domain.ScopeGlobal {
		req.ScopeID = 0
	} else if req.ScopeID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid_request", "该 scope 必须指定 scope_id")
		return
	} else if !s.scopeTargetExists(r, req.Scope, req.ScopeID) {
		writeErr(w, http.StatusBadRequest, "invalid_request", "scope_id 指向的对象不存在")
		return
	}
	b := &domain.Budget{
		Scope: req.Scope, ScopeID: req.ScopeID, Period: req.Period, Unit: req.Unit,
		LimitMicro: req.LimitMicro, Enabled: true, Note: req.Note,
	}
	if req.Enabled != nil {
		b.Enabled = *req.Enabled
	}
	if err := s.st.CreateBudget(r.Context(), b); err != nil {
		s.handleStoreErr(w, r, err, "预算")
		return
	}
	s.audit(r, u, "create_budget", "budget", b.ID, req.Scope)
	b.PeriodKey = store.PeriodKey(b.Period, nowFunc())
	writeOK(w, b)
}

func (s *Server) scopeTargetExists(r *http.Request, scope string, id int64) bool {
	switch scope {
	case domain.ScopeAccount:
		_, err := s.st.GetAccount(r.Context(), id)
		return err == nil
	case domain.ScopeKey:
		_, err := s.st.GetKey(r.Context(), id)
		return err == nil
	case domain.ScopeBinding:
		_, err := s.st.GetBinding(r.Context(), id)
		return err == nil
	case domain.ScopeSite:
		_, err := s.st.GetSite(r.Context(), id)
		return err == nil
	}
	return false
}

func (s *Server) handleUpdateBudget(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的预算 id")
		return
	}
	all, err := s.st.ListBudgets(r.Context())
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	var target *domain.Budget
	for i := range all {
		if all[i].ID == id {
			target = &all[i]
			break
		}
	}
	if target == nil {
		writeErr(w, http.StatusNotFound, "not_found", "预算不存在")
		return
	}
	var req struct {
		LimitMicro *int64  `json:"limit_micro"`
		Unit       *string `json:"unit"`
		Enabled    *bool   `json:"enabled"`
		Note       *string `json:"note"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if req.LimitMicro != nil {
		if *req.LimitMicro <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid_request", "limit_micro 必须大于 0")
			return
		}
		target.LimitMicro = *req.LimitMicro
	}
	if req.Unit != nil {
		if !validUnits[*req.Unit] {
			writeErr(w, http.StatusBadRequest, "invalid_request", "unit 只能是 micro 或 tokens")
			return
		}
		target.Unit = *req.Unit
	}
	if req.Enabled != nil {
		target.Enabled = *req.Enabled
	}
	if req.Note != nil {
		target.Note = *req.Note
	}
	if err := s.st.UpdateBudget(r.Context(), target); err != nil {
		s.handleStoreErr(w, r, err, "预算")
		return
	}
	s.audit(r, u, "update_budget", "budget", target.ID, "")
	writeOK(w, target)
}

func (s *Server) handleDeleteBudget(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的预算 id")
		return
	}
	if err := s.st.DeleteBudget(r.Context(), id); err != nil {
		s.handleStoreErr(w, r, err, "预算")
		return
	}
	s.audit(r, u, "delete_budget", "budget", id, "")
	writeOK(w, map[string]any{"ok": true})
}
