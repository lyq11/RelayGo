package httpapi

import (
	"crypto/hmac"
	"errors"
	"net/http"
	"strings"
	"time"

	"modles/internal/auth"
	"modles/internal/domain"
	"modles/internal/store"
)

func (s *Server) validEntry(entry string) bool {
	return hmac.Equal([]byte(entry), []byte(auth.AdminEntry(s.cfg.Security.JWTSecret)))
}

func (s *Server) checkEntry(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Entry string `json:"entry"`
	}
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, map[string]bool{"valid": decodeJSON(r, &req) == nil && s.validEntry(req.Entry)})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Entry    string `json:"entry"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	req.Username = trimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		writeErr(w, http.StatusBadRequest, "invalid_request", "用户名和密码不能为空")
		return
	}
	// 登录限流：IP 维度 + 用户名维度，地址来自可信来源（见 clientIP）
	ip := clientIP(r, s.trustedNets)
	userKey := strings.ToLower(req.Username)
	if ip == "" {
		ip = "unknown"
	}
	if !s.loginLimiter.Take("login:ip:"+ip, 1, 30.0/60, 30) {
		writeErr(w, http.StatusTooManyRequests, "rate_limit_exceeded", "该来源登录尝试过于频繁，请稍后再试")
		return
	}
	if !s.loginLimiter.Take("login:user:"+userKey, 1, 10.0/60, 10) {
		writeErr(w, http.StatusTooManyRequests, "rate_limit_exceeded", "登录尝试过于频繁，请稍后再试")
		return
	}
	if !s.loginLimiter.Take("login:pair:"+ip+":"+userKey, 1, 10.0/60, 10) {
		writeErr(w, http.StatusTooManyRequests, "rate_limit_exceeded", "登录尝试过于频繁，请稍后再试")
		return
	}

	u, err := s.st.GetUserByUsername(r.Context(), req.Username)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
			return
		}
		s.internalErr(w, r, err)
		return
	}
	validRole := u.Role == domain.RoleAccount && req.Entry == "" || u.Role == domain.RoleAdmin && s.validEntry(req.Entry)
	if !auth.VerifyPassword(req.Password, u.PasswordHash) || !validRole {
		writeErr(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
		return
	}
	if u.Status != 1 {
		writeErr(w, http.StatusForbidden, "user_disabled", "用户已被停用")
		return
	}
	now := time.Now()
	_ = s.st.TouchUserLogin(r.Context(), u.ID, now)
	ttl := s.cfg.TokenTTL()
	claims := auth.Claims{SessionVersion: u.SessionVersion,
		Sub:      u.ID,
		Username: u.Username,
		Role:     u.Role,
		Iat:      now.Unix(),
		Exp:      now.Add(ttl).Unix(),
	}
	if u.AccountID != nil {
		claims.AccountID = *u.AccountID
	}
	token, err := auth.SignJWT(s.jwtSecret, claims)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	s.audit(r, u, "login", "user", u.ID, "")
	writeOK(w, map[string]any{
		"token":      token,
		"expires_at": now.Add(ttl),
		"user":       u,
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	writeOK(w, map[string]any{"user": u})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if len(req.NewPassword) < 8 {
		writeErr(w, http.StatusBadRequest, "invalid_request", "新密码至少 8 位")
		return
	}
	if !auth.VerifyPassword(req.OldPassword, u.PasswordHash) {
		writeErr(w, http.StatusBadRequest, "invalid_credentials", "原密码不正确")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	if err := s.st.UpdateUserPassword(r.Context(), u.ID, hash, u.SessionVersion); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 401, "expired", "登录已失效，请重新登录")
			return
		}
		s.internalErr(w, r, err)
		return
	}
	s.audit(r, u, "change_password", "user", u.ID, "")
	writeOK(w, map[string]any{"ok": true})
}

// ============================ 账户 ============================

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	list, err := s.st.ListAccounts(r.Context(), queryStr(r, "keyword"))
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"items": list, "total": len(list)})
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var req struct {
		Policy  *domain.AccessPolicy `json:"policy"`
		Prepaid *bool                `json:"prepaid"`
		Name    string               `json:"name"`
		Slug    string               `json:"slug"`
		Note    string               `json:"note"`
		Status  *int                 `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	req.Name = trimSpace(req.Name)
	req.Slug = trimSpace(req.Slug)
	if req.Name == "" || req.Slug == "" {
		writeErr(w, http.StatusBadRequest, "invalid_request", "账户名称和标识(slug)不能为空")
		return
	}
	acc := &domain.Account{Name: req.Name, Slug: req.Slug, Note: req.Note, Status: 1}
	if req.Policy != nil {
		if req.Policy.RPM < 0 || req.Policy.TPM < 0 || req.Policy.RPM > 1000000000 || req.Policy.TPM > 1000000000 {
			writeErr(w, 400, "invalid_request", "账户限额必须在 0 至 10 亿之间")
			return
		}
		acc.Policy = *req.Policy
	}
	if req.Prepaid != nil {
		acc.Prepaid = *req.Prepaid
	}
	if req.Status != nil {
		acc.Status = *req.Status
	}
	if err := s.st.CreateAccount(r.Context(), acc); err != nil {
		s.handleStoreErr(w, r, err, "账户")
		return
	}
	s.audit(r, u, "create_account", "account", acc.ID, acc.Name)
	writeOK(w, acc)
}

func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的账户 id")
		return
	}
	acc, err := s.st.GetAccount(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "账户")
		return
	}
	var req struct {
		Policy  *domain.AccessPolicy `json:"policy"`
		Prepaid *bool                `json:"prepaid"`
		Name    *string              `json:"name"`
		Slug    *string              `json:"slug"`
		Note    *string              `json:"note"`
		Status  *int                 `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if req.Name != nil {
		acc.Name = trimSpace(*req.Name)
	}
	if req.Slug != nil {
		acc.Slug = trimSpace(*req.Slug)
	}
	if req.Note != nil {
		acc.Note = *req.Note
	}
	if req.Policy != nil {
		if req.Policy.RPM < 0 || req.Policy.TPM < 0 || req.Policy.RPM > 1000000000 || req.Policy.TPM > 1000000000 {
			writeErr(w, 400, "invalid_request", "账户限额必须在 0 至 10 亿之间")
			return
		}
		acc.Policy = *req.Policy
	}
	if req.Prepaid != nil {
		acc.Prepaid = *req.Prepaid
	}
	if req.Status != nil {
		acc.Status = *req.Status
	}
	if acc.Name == "" || acc.Slug == "" {
		writeErr(w, http.StatusBadRequest, "invalid_request", "账户名称和标识(slug)不能为空")
		return
	}
	if err := s.st.UpdateAccount(r.Context(), acc); err != nil {
		s.handleStoreErr(w, r, err, "账户")
		return
	}
	s.audit(r, u, "update_account", "account", acc.ID, acc.Name)
	writeOK(w, acc)
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的账户 id")
		return
	}
	if err := s.st.DeleteAccount(r.Context(), id); err != nil {
		s.handleStoreErr(w, r, err, "账户")
		return
	}
	s.audit(r, u, "delete_account", "account", id, "")
	writeOK(w, map[string]any{"ok": true})
}

// ============================ 控制台用户 ============================

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	list, err := s.st.ListUsers(r.Context())
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"items": list, "total": len(list)})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var req struct {
		Email     string
		Username  string `json:"username"`
		Password  string `json:"password"`
		Role      string `json:"role"`
		AccountID *int64 `json:"account_id"`
		Status    *int   `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	req.Username = trimSpace(req.Username)
	if req.Username == "" || len(req.Password) < 8 {
		writeErr(w, http.StatusBadRequest, "invalid_request", "用户名不能为空，密码至少 8 位")
		return
	}
	if !normalizeEmail(&req.Email) {
		writeErr(w, 400, "invalid_email", "请填写有效的邮箱地址")
		return
	}
	if req.Role == "" {
		req.Role = domain.RoleAccount
	}
	if req.Role != domain.RoleAdmin && req.Role != domain.RoleAccount {
		writeErr(w, http.StatusBadRequest, "invalid_request", "role 只能是 admin 或 account")
		return
	}
	if req.Role == domain.RoleAccount && req.AccountID == nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "account 角色必须绑定账户")
		return
	}
	if req.Role == domain.RoleAdmin {
		req.AccountID = nil
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	nu := &domain.ConsoleUser{Email: req.Email,
		Username: req.Username, PasswordHash: hash, Role: req.Role,
		AccountID: req.AccountID, Status: 1,
	}
	if req.Status != nil {
		nu.Status = *req.Status
	}
	if err := s.st.CreateUser(r.Context(), nu); err != nil {
		s.handleStoreErr(w, r, err, "用户")
		return
	}
	s.audit(r, u, "create_user", "user", nu.ID, nu.Username)
	writeOK(w, nu)
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的用户 id")
		return
	}
	target, err := s.st.GetUser(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "用户")
		return
	}
	var req struct {
		Email     *string
		Username  *string `json:"username"`
		Password  *string `json:"password"`
		Role      *string `json:"role"`
		AccountID *int64  `json:"account_id"`
		Status    *int    `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if req.Email != nil {
		if !normalizeEmail(req.Email) {
			writeErr(w, 400, "invalid_email", "请填写有效的邮箱地址")
			return
		}
		target.Email = *req.Email
	}
	if req.Username != nil {
		target.Username = trimSpace(*req.Username)
	}
	if req.Role != nil {
		if *req.Role != domain.RoleAdmin && *req.Role != domain.RoleAccount {
			writeErr(w, http.StatusBadRequest, "invalid_request", "role 只能是 admin 或 account")
			return
		}
		target.Role = *req.Role
	}
	if req.AccountID != nil {
		target.AccountID = req.AccountID
	}
	if target.Role == domain.RoleAdmin {
		target.AccountID = nil
	}
	if target.Role == domain.RoleAccount && target.AccountID == nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "account 角色必须绑定账户")
		return
	}
	if req.Status != nil {
		target.Status = *req.Status
	}
	newHash := ""
	if req.Password != nil && *req.Password != "" {
		if len(*req.Password) < 8 {
			writeErr(w, http.StatusBadRequest, "invalid_request", "密码至少 8 位")
			return
		}
		h, err := auth.HashPassword(*req.Password)
		if err != nil {
			s.internalErr(w, r, err)
			return
		}
		newHash = h
	}
	if err := s.st.UpdateUser(r.Context(), target, newHash); err != nil {
		s.handleStoreErr(w, r, err, "用户")
		return
	}
	s.audit(r, u, "update_user", "user", target.ID, target.Username)
	writeOK(w, target)
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的用户 id")
		return
	}
	if id == u.ID {
		writeErr(w, http.StatusBadRequest, "invalid_request", "不能删除当前登录的自己")
		return
	}
	if err := s.st.DeleteUser(r.Context(), id); err != nil {
		s.handleStoreErr(w, r, err, "用户")
		return
	}
	s.audit(r, u, "delete_user", "user", id, "")
	writeOK(w, map[string]any{"ok": true})
}

func trimSpace(v string) string {
	start, end := 0, len(v)
	for start < end && (v[start] == ' ' || v[start] == '\t' || v[start] == '\n' || v[start] == '\r') {
		start++
	}
	for end > start && (v[end-1] == ' ' || v[end-1] == '\t' || v[end-1] == '\n' || v[end-1] == '\r') {
		end--
	}
	return v[start:end]
}
