package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"modles/internal/auth"
	"modles/internal/domain"
)

// validateSiteURL 校验站点的 base_url（协议头 + 出站策略）；探测与中转共用同一出站策略。
func (s *Server) validateSiteURL(baseURL string) error {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("base_url 不是合法 URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("base_url 必须以 http:// 或 https:// 开头")
	}
	if err := s.outbound.CheckHost(u.Hostname()); err != nil {
		return err
	}
	return nil
}

// ============================ 站点 ============================

func (s *Server) handleListSites(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	list, err := s.st.ListSites(r.Context())
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"items": list, "total": len(list)})
}

func (s *Server) handleCreateSite(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var req struct {
		Name              string            `json:"name"`
		Protocol          string            `json:"protocol"`
		BaseURL           string            `json:"base_url"`
		APIKey            string            `json:"api_key"`
		Headers           map[string]string `json:"headers"`
		TimeoutMs         int               `json:"timeout_ms"`
		MaxConcurrency    int               `json:"max_concurrency"`
		InjectStreamUsage *bool             `json:"inject_stream_usage"`
		Enabled           *bool             `json:"enabled"`
		Note              string            `json:"note"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	req.Name = trimSpace(req.Name)
	req.BaseURL = trimSpace(req.BaseURL)
	if req.Name == "" || req.BaseURL == "" {
		writeErr(w, http.StatusBadRequest, "invalid_request", "站点名称和 base_url 不能为空")
		return
	}
	if !strings.HasPrefix(req.BaseURL, "http://") && !strings.HasPrefix(req.BaseURL, "https://") {
		writeErr(w, http.StatusBadRequest, "invalid_request", "base_url 必须以 http:// 或 https:// 开头")
		return
	}
	if err := s.validateSiteURL(req.BaseURL); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	proto := strings.ToLower(trimSpace(req.Protocol))
	if proto == "" {
		proto = domain.ProtocolOpenAI
	}
	if proto != domain.ProtocolOpenAI && proto != domain.ProtocolAnthropic {
		writeErr(w, http.StatusBadRequest, "invalid_request", "protocol 只能是 openai 或 anthropic")
		return
	}
	st := &domain.Site{
		Name: req.Name, Protocol: proto, BaseURL: req.BaseURL, Headers: req.Headers,
		TimeoutMs: req.TimeoutMs, MaxConcurrency: req.MaxConcurrency,
		InjectStreamUsage: true, Enabled: true, Note: req.Note,
	}
	if proto == domain.ProtocolAnthropic {
		st.InjectStreamUsage = false // Anthropic 没有 stream_options，usage 本就在事件流里
	}
	if st.TimeoutMs <= 0 {
		st.TimeoutMs = s.cfg.Relay.DefaultTimeoutMs
	}
	if req.InjectStreamUsage != nil {
		st.InjectStreamUsage = *req.InjectStreamUsage
	}
	if req.Enabled != nil {
		st.Enabled = *req.Enabled
	}
	if req.APIKey != "" {
		enc, err := auth.Encrypt(s.aesKey, []byte(req.APIKey))
		if err != nil {
			s.internalErr(w, r, err)
			return
		}
		st.APIKeyEnc = enc
		st.APIKeyHint = auth.MaskKey(req.APIKey)
	}
	if err := s.st.CreateSite(r.Context(), st); err != nil {
		s.handleStoreErr(w, r, err, "站点")
		return
	}
	s.audit(r, u, "create_site", "site", st.ID, st.Name)
	writeOK(w, st)
}

func (s *Server) handleUpdateSite(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的站点 id")
		return
	}
	st, err := s.st.GetSite(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "站点")
		return
	}
	var req struct {
		Name              *string           `json:"name"`
		Protocol          *string           `json:"protocol"`
		BaseURL           *string           `json:"base_url"`
		APIKey            *string           `json:"api_key"`
		Headers           map[string]string `json:"headers"`
		TimeoutMs         *int              `json:"timeout_ms"`
		MaxConcurrency    *int              `json:"max_concurrency"`
		InjectStreamUsage *bool             `json:"inject_stream_usage"`
		Enabled           *bool             `json:"enabled"`
		Note              *string           `json:"note"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if req.Name != nil && trimSpace(*req.Name) != "" {
		st.Name = trimSpace(*req.Name)
	}
	if req.Protocol != nil {
		proto := strings.ToLower(trimSpace(*req.Protocol))
		if proto != domain.ProtocolOpenAI && proto != domain.ProtocolAnthropic {
			writeErr(w, http.StatusBadRequest, "invalid_request", "protocol 只能是 openai 或 anthropic")
			return
		}
		st.Protocol = proto
	}
	if req.BaseURL != nil && trimSpace(*req.BaseURL) != "" {
		if err := s.validateSiteURL(trimSpace(*req.BaseURL)); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		st.BaseURL = trimSpace(*req.BaseURL)
	}
	if req.Headers != nil {
		st.Headers = req.Headers
	}
	if req.TimeoutMs != nil && *req.TimeoutMs > 0 {
		st.TimeoutMs = *req.TimeoutMs
	}
	if req.MaxConcurrency != nil {
		st.MaxConcurrency = *req.MaxConcurrency
	}
	if req.InjectStreamUsage != nil {
		st.InjectStreamUsage = *req.InjectStreamUsage
	}
	if req.Enabled != nil {
		st.Enabled = *req.Enabled
	}
	if req.Note != nil {
		st.Note = *req.Note
	}
	updateKey := false
	if req.APIKey != nil && *req.APIKey != "" {
		enc, err := auth.Encrypt(s.aesKey, []byte(*req.APIKey))
		if err != nil {
			s.internalErr(w, r, err)
			return
		}
		st.APIKeyEnc = enc
		st.APIKeyHint = auth.MaskKey(*req.APIKey)
		updateKey = true
	}
	if err := s.st.UpdateSite(r.Context(), st, updateKey); err != nil {
		s.handleStoreErr(w, r, err, "站点")
		return
	}
	s.audit(r, u, "update_site", "site", st.ID, st.Name)
	writeOK(w, st)
}

func (s *Server) handleDeleteSite(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的站点 id")
		return
	}
	if err := s.st.DeleteSite(r.Context(), id); err != nil {
		s.handleStoreErr(w, r, err, "站点")
		return
	}
	s.audit(r, u, "delete_site", "site", id, "")
	writeOK(w, map[string]any{"ok": true})
}

type upstreamModelsResp struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

func (s *Server) probeSiteModels(r *http.Request, st *domain.Site) ([]string, int, time.Duration, error) {
	url := strings.TrimRight(st.BaseURL, "/") + "/models"
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, 0, err
	}
	if len(st.APIKeyEnc) > 0 {
		if plain, derr := auth.Decrypt(s.aesKey, st.APIKeyEnc); derr == nil {
			if st.Protocol == domain.ProtocolAnthropic {
				// Anthropic: x-api-key + anthropic-version
				req.Header.Set("x-api-key", string(plain))
				req.Header.Set("anthropic-version", "2023-06-01")
			} else {
				req.Header.Set("Authorization", "Bearer "+string(plain))
			}
		}
	}
	for k, v := range st.Headers {
		req.Header.Set(k, v)
	}
	start := time.Now()
	resp, err := s.probeClient.Do(req)
	latency := time.Since(start)
	if err != nil {
		return nil, 0, latency, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, resp.StatusCode, latency, fmt.Errorf("上游返回 %d: %s", resp.StatusCode, truncateStr(string(body), 200))
	}
	var parsed upstreamModelsResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, resp.StatusCode, latency, fmt.Errorf("解析上游模型列表失败: %v", err)
	}
	ids := make([]string, 0, len(parsed.Data))
	for _, d := range parsed.Data {
		if d.ID != "" {
			ids = append(ids, d.ID)
		}
	}
	return ids, resp.StatusCode, latency, nil
}

func (s *Server) handleTestSite(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的站点 id")
		return
	}
	st, err := s.st.GetSite(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "站点")
		return
	}
	ids, status, latency, perr := s.probeSiteModels(r, st)
	result := map[string]any{
		"ok":          perr == nil,
		"status":      status,
		"latency_ms":  latency.Milliseconds(),
		"model_count": len(ids),
	}
	if perr != nil {
		result["error"] = perr.Error()
	}
	writeOK(w, result)
}

func (s *Server) handleSyncSiteModels(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的站点 id")
		return
	}
	st, err := s.st.GetSite(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "站点")
		return
	}
	ids, _, _, perr := s.probeSiteModels(r, st)
	if perr != nil {
		writeErr(w, http.StatusBadGateway, "upstream_error", "拉取上游模型列表失败: "+perr.Error())
		return
	}
	created, existing := 0, 0
	supportsResponses := st.Protocol != domain.ProtocolAnthropic
	for _, name := range ids {
		m := &domain.SiteModel{
			SiteID: id, UpstreamName: name, DisplayName: name,
			SupportsStream: true, SupportsResponses: supportsResponses, Enabled: true,
		}
		isNew, err := s.st.UpsertSiteModelByName(r.Context(), m)
		if err != nil {
			s.internalErr(w, r, err)
			return
		}
		if isNew {
			created++
		} else {
			existing++
		}
	}
	s.audit(r, u, "sync_site_models", "site", id, fmt.Sprintf("created=%d existing=%d", created, existing))
	writeOK(w, map[string]any{"created": created, "existing": existing, "total": len(ids)})
}

// ============================ 上游模型 ============================

func (s *Server) handleListSiteModels(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	list, err := s.st.ListSiteModels(r.Context(), queryInt(r, "site_id", 0))
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"items": list, "total": len(list)})
}

type siteModelReq struct {
	SiteID               int64  `json:"site_id"`
	UpstreamName         string `json:"upstream_name"`
	DisplayName          string `json:"display_name"`
	ContextWindow        int    `json:"context_window"`
	PriceInMicro         int64  `json:"price_in_micro"`
	PriceOutMicro        int64  `json:"price_out_micro"`
	PriceCacheReadMicro  int64  `json:"price_cache_read_micro"`
	PriceCacheWriteMicro int64  `json:"price_cache_write_micro"`
	SupportsStream       *bool  `json:"supports_stream"`
	SupportsResponses    *bool  `json:"supports_responses"`
	Enabled              *bool  `json:"enabled"`
}

func (s *Server) handleCreateSiteModel(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var req siteModelReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	req.UpstreamName = trimSpace(req.UpstreamName)
	if req.SiteID <= 0 || req.UpstreamName == "" {
		writeErr(w, http.StatusBadRequest, "invalid_request", "site_id 和 upstream_name 不能为空")
		return
	}
	if _, err := s.st.GetSite(r.Context(), req.SiteID); err != nil {
		s.handleStoreErr(w, r, err, "站点")
		return
	}
	m := &domain.SiteModel{
		SiteID: req.SiteID, UpstreamName: req.UpstreamName, DisplayName: req.DisplayName,
		ContextWindow: req.ContextWindow, PriceInMicro: req.PriceInMicro, PriceOutMicro: req.PriceOutMicro,
		PriceCacheReadMicro: req.PriceCacheReadMicro, PriceCacheWriteMicro: req.PriceCacheWriteMicro,
		SupportsStream: true, SupportsResponses: true, Enabled: true,
	}
	if m.DisplayName == "" {
		m.DisplayName = m.UpstreamName
	}
	if req.SupportsStream != nil {
		m.SupportsStream = *req.SupportsStream
	}
	if req.SupportsResponses != nil {
		m.SupportsResponses = *req.SupportsResponses
	}
	if req.Enabled != nil {
		m.Enabled = *req.Enabled
	}
	if err := s.st.CreateSiteModel(r.Context(), m); err != nil {
		s.handleStoreErr(w, r, err, "上游模型")
		return
	}
	s.audit(r, u, "create_site_model", "site_model", m.ID, m.UpstreamName)
	writeOK(w, m)
}

func (s *Server) handleUpdateSiteModel(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的模型 id")
		return
	}
	m, err := s.st.GetSiteModel(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "上游模型")
		return
	}
	var req siteModelReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "请求体格式错误")
		return
	}
	if v := trimSpace(req.UpstreamName); v != "" {
		m.UpstreamName = v
	}
	if req.DisplayName != "" {
		m.DisplayName = req.DisplayName
	}
	m.ContextWindow = req.ContextWindow
	m.PriceInMicro = req.PriceInMicro
	m.PriceOutMicro = req.PriceOutMicro
	m.PriceCacheReadMicro = req.PriceCacheReadMicro
	m.PriceCacheWriteMicro = req.PriceCacheWriteMicro
	if req.SupportsStream != nil {
		m.SupportsStream = *req.SupportsStream
	}
	if req.SupportsResponses != nil {
		m.SupportsResponses = *req.SupportsResponses
	}
	if req.Enabled != nil {
		m.Enabled = *req.Enabled
	}
	if err := s.st.UpdateSiteModel(r.Context(), m); err != nil {
		s.handleStoreErr(w, r, err, "上游模型")
		return
	}
	s.audit(r, u, "update_site_model", "site_model", m.ID, m.UpstreamName)
	writeOK(w, m)
}

func (s *Server) handleDeleteSiteModel(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "非法的模型 id")
		return
	}
	if err := s.st.DeleteSiteModel(r.Context(), id); err != nil {
		s.handleStoreErr(w, r, err, "上游模型")
		return
	}
	s.audit(r, u, "delete_site_model", "site_model", id, "")
	writeOK(w, map[string]any{"ok": true})
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
