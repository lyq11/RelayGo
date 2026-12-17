package httpapi

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"net/http"
	"strings"
	"unicode/utf8"

	"modles/internal/domain"
)

// ============================ 绑定层（对外模型） ============================

func (s *Server) handleListBindings(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	list, err := s.st.ListBindings(r.Context())
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"items": list, "total": len(list)})
}

type bindingReq struct {
	Logo                 *string `json:"logo"`
	Category             *string `json:"category"`
	PublicName           string  `json:"public_name"`
	Description          string  `json:"description"`
	Strategy             string  `json:"strategy"`
	PriceInMicro         *int64  `json:"price_in_micro"`
	PriceOutMicro        *int64  `json:"price_out_micro"`
	PriceCacheReadMicro  *int64  `json:"price_cache_read_micro"`
	PriceCacheWriteMicro *int64  `json:"price_cache_write_micro"`
	RPMLimit             int     `json:"rpm_limit"`
	TPMLimit             int     `json:"tpm_limit"`
	MaxOutputTokensCap   int     `json:"max_output_tokens_cap"`
	Enabled              *bool   `json:"enabled"`
}

func normalizeLogo(input string) (string, bool) {
	if input == "" {
		return "", true
	}
	const prefix = "data:image/png;base64,"
	if len(input) > 60000 || !strings.HasPrefix(input, prefix) {
		return "", false
	}
	raw, err := base64.StdEncoding.DecodeString(input[len(prefix):])
	if err != nil {
		return "", false
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width > 96 || cfg.Height > 96 {
		return "", false
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", false
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil || buf.Len() > 45000 {
		return "", false
	}
	return prefix + base64.StdEncoding.EncodeToString(buf.Bytes()), true
}

func (req bindingReq) applyDisplay(w http.ResponseWriter, b *domain.Binding) bool {
	if req.Logo != nil {
		logo, ok := normalizeLogo(*req.Logo)
		if !ok {
			writeErr(w, 400, "invalid_request", "模型 Logo 必须是 96×96 以内的 PNG 图标")
			return false
		}
		b.Logo = logo
	}
	if req.Category == nil {
		return true
	}
	b.Category = trimSpace(*req.Category)
	if utf8.RuneCountInString(b.Category) > 48 || b.Category == "全部" {
		writeErr(w, 400, "invalid_request", "分类最多 48 个字符，不能使用“全部”")
		return false
	}
	return true
}

func (s *Server) handleCreateBinding(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var req bindingReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	req.PublicName = trimSpace(req.PublicName)
	if req.PublicName == "" {
		writeErr(w, http.StatusBadRequest, "invalid_request", "对外模型名(public_name)不能为空")
		return
	}
	if req.Strategy == "" {
		req.Strategy = "priority"
	}
	if req.Strategy != "priority" && req.Strategy != "weighted" {
		writeErr(w, http.StatusBadRequest, "invalid_request", "strategy 只能是 priority 或 weighted")
		return
	}
	b := &domain.Binding{
		PublicName: req.PublicName, Description: req.Description, Strategy: req.Strategy,
		PriceInMicro: req.PriceInMicro, PriceOutMicro: req.PriceOutMicro,
		PriceCacheReadMicro: req.PriceCacheReadMicro, PriceCacheWriteMicro: req.PriceCacheWriteMicro,
		RPMLimit: req.RPMLimit, TPMLimit: req.TPMLimit, MaxOutputTokensCap: req.MaxOutputTokensCap,
		Enabled: true,
	}
	if req.Enabled != nil {
		b.Enabled = *req.Enabled
	}
	if !req.applyDisplay(w, b) {
		return
	}
	if err := s.st.CreateBinding(r.Context(), b); err != nil {
		s.handleStoreErr(w, r, err, "绑定")
		return
	}
	s.audit(r, u, "create_binding", "binding", b.ID, b.PublicName)
	writeOK(w, b)
}

func (s *Server) handleUpdateBinding(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的绑定 id")
		return
	}
	b, err := s.st.GetBinding(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "绑定")
		return
	}
	var req bindingReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if v := trimSpace(req.PublicName); v != "" {
		b.PublicName = v
	}
	b.Description = req.Description
	if req.Strategy != "" {
		if req.Strategy != "priority" && req.Strategy != "weighted" {
			writeErr(w, http.StatusBadRequest, "invalid_request", "strategy 只能是 priority 或 weighted")
			return
		}
		b.Strategy = req.Strategy
	}
	b.PriceInMicro = req.PriceInMicro
	b.PriceOutMicro = req.PriceOutMicro
	b.PriceCacheReadMicro = req.PriceCacheReadMicro
	b.PriceCacheWriteMicro = req.PriceCacheWriteMicro
	b.RPMLimit = req.RPMLimit
	b.TPMLimit = req.TPMLimit
	b.MaxOutputTokensCap = req.MaxOutputTokensCap
	if req.Enabled != nil {
		b.Enabled = *req.Enabled
	}
	if !req.applyDisplay(w, b) {
		return
	}
	if err := s.st.UpdateBinding(r.Context(), b); err != nil {
		s.handleStoreErr(w, r, err, "绑定")
		return
	}
	s.audit(r, u, "update_binding", "binding", b.ID, b.PublicName)
	writeOK(w, b)
}

func (s *Server) handleDeleteBinding(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的绑定 id")
		return
	}
	if err := s.st.DeleteBinding(r.Context(), id); err != nil {
		s.handleStoreErr(w, r, err, "绑定")
		return
	}
	s.audit(r, u, "delete_binding", "binding", id, "")
	writeOK(w, map[string]any{"ok": true})
}

// ============================ 绑定目标（路由） ============================

func (s *Server) handleCreateTarget(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	bindingID, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的绑定 id")
		return
	}
	if _, err := s.st.GetBinding(r.Context(), bindingID); err != nil {
		s.handleStoreErr(w, r, err, "绑定")
		return
	}
	var req struct {
		SiteModelID int64 `json:"site_model_id"`
		Backup      bool  `json:"backup"`
		Priority    int   `json:"priority"`
		Weight      int   `json:"weight"`
		Enabled     *bool `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if req.SiteModelID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid_request", "site_model_id 不能为空")
		return
	}
	if _, err := s.st.GetSiteModel(r.Context(), req.SiteModelID); err != nil {
		s.handleStoreErr(w, r, err, "上游模型")
		return
	}
	if req.Weight <= 0 {
		req.Weight = 1
	}
	t := &domain.BindingTarget{
		BindingID: bindingID, SiteModelID: req.SiteModelID,
		Priority: req.Priority, Backup: req.Backup, Weight: req.Weight, Enabled: true,
	}
	if req.Enabled != nil {
		t.Enabled = *req.Enabled
	}
	if err := s.st.CreateBindingTarget(r.Context(), t); err != nil {
		s.handleStoreErr(w, r, err, "绑定目标")
		return
	}
	s.audit(r, u, "create_binding_target", "binding", bindingID, "")
	writeOK(w, t)
}

func (s *Server) handleUpdateTarget(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	bindingID, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的绑定 id")
		return
	}
	tid, err := pathID(r, "tid")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的目标 id")
		return
	}
	var req struct {
		Priority int   `json:"priority"`
		Backup   *bool `json:"backup"`
		Weight   int   `json:"weight"`
		Enabled  *bool `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if req.Weight <= 0 {
		req.Weight = 1
	}
	t := &domain.BindingTarget{ID: tid, BindingID: bindingID, Priority: req.Priority, Weight: req.Weight, Enabled: true}
	if req.Enabled != nil {
		t.Enabled = *req.Enabled
	}
	if err := s.st.UpdateBindingTarget(r.Context(), t, req.Backup); err != nil {
		s.handleStoreErr(w, r, err, "绑定目标")
		return
	}
	s.audit(r, u, "update_binding_target", "binding", bindingID, "")
	writeOK(w, map[string]any{"ok": true})
}

func (s *Server) handleDeleteTarget(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	bindingID, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的绑定 id")
		return
	}
	tid, err := pathID(r, "tid")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的目标 id")
		return
	}
	if err := s.st.DeleteBindingTarget(r.Context(), bindingID, tid); err != nil {
		s.handleStoreErr(w, r, err, "绑定目标")
		return
	}
	s.audit(r, u, "delete_binding_target", "binding", bindingID, "")
	writeOK(w, map[string]any{"ok": true})
}
