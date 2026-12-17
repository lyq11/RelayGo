package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"modles/internal/auth"
	"modles/internal/domain"
	"modles/internal/pricing"
	"modles/internal/store"
)

// scopeAccountID 账户角色只能操作自己账户的数据；管理员可以按参数过滤。
func scopeAccountID(u *domain.ConsoleUser, requested int64) int64 {
	if u.Role == domain.RoleAccount && u.AccountID != nil {
		return *u.AccountID
	}
	return requested
}

func (s *Server) handleListKeys(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	accountID := scopeAccountID(u, queryInt(r, "account_id", 0))
	list, err := s.st.ListKeys(r.Context(), accountID, queryStr(r, "keyword"))
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"items": list, "total": len(list)})
}

func (s *Server) handleCreateKey(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var req struct {
		AccountID          int64      `json:"account_id"`
		Name               string     `json:"name"`
		ExpiresAt          *time.Time `json:"expires_at"`
		AllowedAllBindings *bool      `json:"allowed_all_bindings"`
		BindingIDs         []int64    `json:"binding_ids"`
		RPMLimit           int        `json:"rpm_limit"`
		TPMLimit           int        `json:"tpm_limit"`
		Enabled            *bool      `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if u.Role != domain.RoleAdmin && (req.RPMLimit != 0 || req.TPMLimit != 0 || req.AllowedAllBindings != nil || req.BindingIDs != nil) {
		writeErr(w, 403, "forbidden", "仅管理员可设置限流与模型授权")
		return
	}
	if req.RPMLimit < 0 || req.TPMLimit < 0 {
		writeErr(w, 400, "invalid_request", "限额不能为负")
		return
	}
	req.Name = trimSpace(req.Name)
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, "invalid_request", "Key 名称不能为空")
		return
	}
	accountID := scopeAccountID(u, req.AccountID)
	if accountID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid_request", "必须指定所属账户(account_id)")
		return
	}
	if _, err := s.st.GetAccount(r.Context(), accountID); err != nil {
		s.handleStoreErr(w, r, err, "账户")
		return
	}
	secret, prefix, last4, hash, err := auth.GenerateAPIKey(s.pepper, "sk-ml-")
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	k := &domain.APIKey{
		AccountID: accountID, Name: req.Name, KeyPrefix: prefix, KeyLast4: last4, KeyHash: hash,
		Enabled: true, ExpiresAt: req.ExpiresAt, AllowedAllBindings: true,
		RPMLimit: req.RPMLimit, TPMLimit: req.TPMLimit,
	}
	if req.AllowedAllBindings != nil {
		k.AllowedAllBindings = *req.AllowedAllBindings
	}
	if req.Enabled != nil {
		k.Enabled = *req.Enabled
	}
	k.AdminDisabled = u.Role == domain.RoleAdmin && !k.Enabled
	if k.AllowedAllBindings {
		req.BindingIDs = nil
	}
	if u.Role == domain.RoleAdmin {
		err = s.st.CreateKey(r.Context(), k, req.BindingIDs)
	} else {
		if u.AccountID == nil {
			writeErr(w, 403, "forbidden", "账户未绑定")
			return
		}
		err = s.st.CreateCustomerKey(r.Context(), k)
	}
	if errors.Is(err, store.ErrKeyManaged) || errors.Is(err, store.ErrKeyLimit) {
		writeErr(w, 403, "forbidden", err.Error())
		return
	}
	if err != nil {
		s.handleStoreErr(w, r, err, "API Key")
		return
	}
	k.BindingIDs = req.BindingIDs
	s.audit(r, u, "create_key", "key", k.ID, k.Name)
	writeOK(w, map[string]any{"key": secret, "data": k})
}

func (s *Server) loadOwnedKey(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser, id int64) *domain.APIKey {
	k, err := s.st.GetKey(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "API Key")
		return nil
	}
	if u.Role == domain.RoleAccount && (u.AccountID == nil || *u.AccountID != k.AccountID) {
		writeErr(w, http.StatusForbidden, "forbidden", "无权操作他人的 API Key")
		return nil
	}
	return k
}

func (s *Server) handleSwitchCredential(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	w.Header().Set("Cache-Control", "no-store")
	if u.Role != domain.RoleAccount || u.AccountID == nil {
		writeErr(w, 403, "forbidden", "仅账户用户可导入自己的密钥")
		return
	}
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, "invalid_request", "非法的 Key id")
		return
	}
	k := s.loadOwnedKey(w, r, u, id)
	if k == nil {
		return
	}
	account, err := s.st.GetAccount(r.Context(), k.AccountID)
	if err != nil {
		s.handleStoreErr(w, r, err, "账户")
		return
	}
	if account.Status != 1 || !k.Enabled || k.AdminDisabled || (k.ExpiresAt != nil && !k.ExpiresAt.After(time.Now())) {
		writeErr(w, 403, "key_unavailable", "账户或密钥不可用")
		return
	}
	token, err := auth.SwitchCredential(s.pepper, k.KeyHash)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	s.audit(r, u, "cc_switch_import", "key", id, "")
	writeOK(w, map[string]string{"credential": token})
}

func (s *Server) handleUpdateKey(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的 Key id")
		return
	}
	k := s.loadOwnedKey(w, r, u, id)
	if k == nil {
		return
	}
	var req struct {
		Name               *string    `json:"name"`
		Enabled            *bool      `json:"enabled"`
		ExpiresAt          *time.Time `json:"expires_at"`
		AllowedAllBindings *bool      `json:"allowed_all_bindings"`
		BindingIDs         []int64    `json:"binding_ids"`
		RPMLimit           *int       `json:"rpm_limit"`
		TPMLimit           *int       `json:"tpm_limit"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if req.Name != nil {
		*req.Name = trimSpace(*req.Name)
		if *req.Name == "" {
			writeErr(w, 400, "invalid_request", "Key 名称不能为空")
			return
		}
		k.Name = trimSpace(*req.Name)
	}
	if u.Role != domain.RoleAdmin {
		if req.RPMLimit != nil || req.TPMLimit != nil || req.AllowedAllBindings != nil || req.BindingIDs != nil || req.ExpiresAt != nil {
			writeErr(w, 403, "forbidden", "无权修改管理员限制")
			return
		}
		if req.Enabled != nil && *req.Enabled && k.AdminDisabled {
			writeErr(w, 403, "forbidden", "此密钥已被管理员停用")
			return
		}
		// Update only customer-owned columns. Never replay a stale admin policy.
		_, err := s.st.DB().ExecContext(r.Context(), "UPDATE api_keys SET name=COALESCE(?,name), enabled=IF(admin_disabled,0,COALESCE(?,enabled)) WHERE id=? AND account_id=?", req.Name, req.Enabled, k.ID, k.AccountID)
		if err != nil {
			s.internalErr(w, r, err)
			return
		}
		k, err = s.st.GetKey(r.Context(), id)
		if err != nil {
			s.handleStoreErr(w, r, err, "密钥")
			return
		}
		s.audit(r, u, "update_key", "key", id, k.Name)
		writeOK(w, k)
		return
	}
	if req.Enabled != nil {
		k.Enabled = *req.Enabled
		k.AdminDisabled = !*req.Enabled
	}
	if req.ExpiresAt != nil {
		k.ExpiresAt = req.ExpiresAt
	}
	if req.RPMLimit != nil {
		k.RPMLimit = *req.RPMLimit
	}
	if req.TPMLimit != nil {
		k.TPMLimit = *req.TPMLimit
	}
	if k.RPMLimit < 0 || k.TPMLimit < 0 {
		writeErr(w, 400, "invalid_request", "限额不能为负")
		return
	}
	replaceBindings := false
	if req.AllowedAllBindings != nil {
		k.AllowedAllBindings = *req.AllowedAllBindings
		replaceBindings = true
	}
	if req.BindingIDs != nil {
		replaceBindings = true
	}
	bindingIDs := req.BindingIDs
	if k.AllowedAllBindings {
		bindingIDs = nil
	}
	if err := s.st.UpdateKey(r.Context(), k, bindingIDs, replaceBindings); err != nil {
		s.handleStoreErr(w, r, err, "API Key")
		return
	}
	k.BindingIDs = bindingIDs
	s.audit(r, u, "update_key", "key", k.ID, k.Name)
	writeOK(w, k)
}

func (s *Server) handleDeleteKey(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的 Key id")
		return
	}
	k := s.loadOwnedKey(w, r, u, id)
	if k == nil {
		return
	}
	if u.Role == domain.RoleAdmin {
		err = s.st.DeleteKey(r.Context(), id)
	} else {
		err = s.st.DeleteCustomerKey(r.Context(), id, k.AccountID)
	}
	if errors.Is(err, store.ErrKeyManaged) {
		writeErr(w, 403, "forbidden", err.Error())
		return
	}
	if err != nil {
		s.handleStoreErr(w, r, err, "API Key")
		return
	}
	s.audit(r, u, "delete_key", "key", id, k.Name)
	writeOK(w, map[string]any{"ok": true})
}

// ============================ 预付费余额：充值 / 账本 ============================

// handleTopUpAccount 给 Key 充值或人工调整余额（仅管理员）。
// 正数=充值，负数=扣减（余额不足则失败，不会扣成负数）。
func (s *Server) handleTopUpAccount(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的 Key id")
		return
	}
	a, err := s.st.GetAccount(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "账户")
		return
	}
	var req struct {
		AmountMicro int64  `json:"amount_micro"`
		AmountUSD   string `json:"amount_usd"` // 可选：以美元字符串下单，如 "10" / "0.5"
		Note        string `json:"note"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	amount := req.AmountMicro
	if amount == 0 && req.AmountUSD != "" {
		parsed, perr := parseUSDToMicro(req.AmountUSD)
		if perr != nil {
			writeErr(w, http.StatusBadRequest, "invalid_request", "amount_usd 不是合法金额: "+perr.Error())
			return
		}
		amount = parsed
	}
	if amount == 0 {
		writeErr(w, http.StatusBadRequest, "invalid_request", "amount_micro 或 amount_usd 必须提供且不为 0")
		return
	}
	entry, balance, err := s.st.TopUpAccount(r.Context(), id, amount, "", req.Note, u.Username)
	if err != nil {
		var bale *store.BalanceExceededError
		if errors.As(err, &bale) {
			writeErr(w, http.StatusBadRequest, "insufficient_balance",
				"扣减后余额不能为负（当前余额 "+pricing.FormatUSD(bale.Balance)+"）")
			return
		}
		s.internalErr(w, r, err)
		return
	}
	s.audit(r, u, "topup_account", "account", id, fmt.Sprintf("delta_micro=%d balance_micro=%d", amount, balance))
	writeOK(w, map[string]any{
		"ok":            true,
		"account":       a,
		"balance_micro": balance,
		"entry":         entry,
	})
}

// handleAccountLedger 查询某个 Key 的余额与账本明细。
func (s *Server) handleAccountLedger(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的 Key id")
		return
	}
	if u.Role != domain.RoleAdmin && (u.AccountID == nil || *u.AccountID != id) {
		writeErr(w, http.StatusForbidden, "forbidden", "无权查看该账户账本")
		return
	}
	if _, err := s.st.GetAccount(r.Context(), id); err != nil {
		s.handleStoreErr(w, r, err, "账户")
		return
	}
	page := int(queryInt(r, "page", 1))
	pageSize := int(queryInt(r, "page_size", 50))
	items, total, err := s.st.ListAccountLedger(r.Context(), id, page, pageSize)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	balance, err := s.st.GetAccountBalance(r.Context(), id)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{
		"items": items, "total": total, "page": page, "page_size": pageSize,
		"balance_micro": balance,
	})
}
