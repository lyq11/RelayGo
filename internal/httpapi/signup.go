package httpapi

import (
	"modles/internal/auth"
	"modles/internal/store"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
)

var emailDomain = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?[.])+[a-z]{2,63}$`)

func normalizeEmail(value *string) bool {
	email := strings.ToLower(strings.TrimSpace(*value))
	local, host, ok := strings.Cut(email, "@")
	if !ok || len(local) > 64 || len(email) > 254 || !emailDomain.MatchString(host) {
		return false
	}
	for _, c := range local {
		if c > 126 || c < 33 {
			return false
		}
	}
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email {
		return false
	}
	*value = email
	return true
}

var signupName = regexp.MustCompile(`^[\p{L}\p{N}_.-]{2,64}$`)

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Server.AllowRegistration {
		writeErr(w, 403, "closed", "暂未开放注册")
		return
	}
	if !s.loginLimiter.Take("signup:"+clientIP(r, s.trustedNets), 1, 5.0/60, 5) {
		writeErr(w, 429, "rate_limit_exceeded", "注册过于频繁，请稍后再试")
		return
	}
	var req struct{ Username, Email, Password string }
	if decodeJSON(r, &req) != nil || !normalizeEmail(&req.Email) {
		writeErr(w, 400, "invalid_email", "请填写有效的邮箱地址")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if !signupName.MatchString(req.Username) || len(req.Password) < 8 || len(req.Password) > 72 {
		writeErr(w, 400, "invalid_request", "用户名为 2–64 位文字、数字、点、下划线或短横线，密码为 8–72 字节")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err == nil {
		err = s.st.RegisterCustomer(r.Context(), req.Username, req.Email, hash)
	}
	if err != nil && store.IsDuplicate(err) {
		writeErr(w, 409, "duplicate", "用户名或邮箱已被使用")
		return
	}
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]bool{"ok": true})
}
