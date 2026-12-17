package httpapi

import (
	"errors"
	"fmt"
	"modles/internal/domain"
	"modles/internal/store"
	"net/http"
	"regexp"
)

var voucherUSD = regexp.MustCompile("^[0-9]{1,9}([.][0-9]{1,6})?$")

func (s *Server) issueVouchers(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var req struct {
		Amount      string
		Count, Days int
	}
	if decodeJSON(r, &req) != nil || !voucherUSD.MatchString(req.Amount) || req.Count < 1 || req.Count > 100 || req.Days < 0 || req.Days > 3650 {
		writeErr(w, 400, "invalid_request", "请输入有效金额（最多 6 位小数）、数量（1–100）和有效天数（0–3650）")
		return
	}
	amount, err := parseUSDToMicro(req.Amount)
	if err != nil || amount <= 0 {
		writeErr(w, 400, "invalid_request", "面额必须大于零")
		return
	}
	codes, err := s.st.IssueVouchers(r.Context(), amount, req.Count, req.Days, u.Username)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	s.audit(r, u, "issue_vouchers", "voucher", 0, fmt.Sprintf("count=%d amount_micro=%d days=%d", req.Count, amount, req.Days))
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, map[string]any{"codes": codes})
}
func (s *Server) listVouchers(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	page := queryInt(r, "page", 1)
	if page < 1 || page > 100000000 {
		writeErr(w, 400, "invalid_request", "页码无效")
		return
	}
	items, err := s.st.Vouchers(r.Context(), page)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"items": items[:min(len(items), 20)], "more": len(items) > 20})
}
func (s *Server) voucherErr(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrVoucherUnavailable) {
		writeErr(w, 409, "unavailable", err.Error())
		return
	}
	s.internalErr(w, r, err)
}
func (s *Server) voidVoucher(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, "invalid_request", "编号无效")
		return
	}
	if err = s.st.VoidVoucher(r.Context(), id); err != nil {
		s.voucherErr(w, r, err)
		return
	}
	s.audit(r, u, "void_voucher", "voucher", id, "")
	writeOK(w, map[string]any{"ok": true})
}
func (s *Server) redeemVoucher(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	if u.Role != domain.RoleAccount || u.AccountID == nil {
		writeErr(w, 403, "forbidden", "请使用客户账号兑换")
		return
	}
	blocked, err := s.st.ChargeLimits(r.Context(), []store.Bucket{{Name: fmt.Sprintf("redeem:%d", *u.AccountID), Scope: "account", Capacity: 10}}, 1, false)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	if blocked != "" {
		writeErr(w, 429, "rate_limit_exceeded", "兑换过于频繁，请稍后再试")
		return
	}
	var req struct{ Code string }
	if decodeJSON(r, &req) != nil || len(req.Code) > 100 || len(req.Code) < 35 {
		writeErr(w, 400, "invalid_request", "请输入完整兑换码")
		return
	}
	entry, err := s.st.RedeemVoucher(r.Context(), req.Code, *u.AccountID, u.Username)
	if err != nil {
		s.voucherErr(w, r, err)
		return
	}
	s.audit(r, u, "redeem_voucher", "account", *u.AccountID, fmt.Sprintf("ledger_id=%d amount_micro=%d", entry.ID, entry.DeltaMicro))
	writeOK(w, map[string]any{"amount_micro": entry.DeltaMicro, "balance_micro": entry.BalanceAfterMicro, "ledger_id": entry.ID})
}
