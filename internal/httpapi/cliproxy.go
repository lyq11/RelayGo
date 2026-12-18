package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"modles/internal/auth"
	"modles/internal/domain"
)

// Management is a separate trust boundary. Never accept a destination, path or
// management header from the browser, or forward cookies, redirects or raw errors.
var cpaHTTP = &http.Client{
	Timeout:       12 * time.Second,
	Transport:     &http.Transport{MaxIdleConnsPerHost: 4, IdleConnTimeout: 60 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (s *Server) registerCLIProxy(mux *http.ServeMux) {
	for _, route := range []string{"GET /api/v1/cliproxy/accounts", "POST /api/v1/cliproxy/{action}"} {
		mux.HandleFunc(route, s.authed(true, s.cliProxy))
	}
}

// 只共享账号展示字段。上游 v8 的 quota 是状态对象，飞鱼的 quota 表示能否查询额度。
type cpaAccountFields struct {
	Name        string `json:"name"`
	Provider    string `json:"provider"`
	Email       string `json:"email"`
	Status      string `json:"status"`
	Disabled    bool   `json:"disabled"`
	Unavailable bool   `json:"unavailable"`
	RuntimeOnly bool   `json:"runtime_only"`
	Source      string `json:"source"`
}

type cpaAccount struct {
	cpaAccountFields
	Quota   bool `json:"quota"`
	Mutable bool `json:"mutable"`
}

type cpaRecord struct {
	cpaAccountFields
	AuthIndex string          `json:"auth_index"`
	ProjectID string          `json:"project_id"`
	IDToken   json.RawMessage `json:"id_token"`
}

func (a cpaRecord) account() cpaAccount {
	return cpaAccount{
		cpaAccountFields: a.cpaAccountFields,
		Quota:            a.AuthIndex != "" && !a.Disabled && quotaURLs[a.Provider] != "",
		Mutable: !a.RuntimeOnly && (a.Source == "file" || a.Source == "") &&
			strings.HasSuffix(strings.ToLower(a.Name), ".json") && !strings.ContainsAny(a.Name, "/\\\x00\r\n"),
	}
}

type cpaReply struct {
	Cancelled  bool            `json:"cancelled"`
	Files      []cpaRecord     `json:"files"`
	StatusCode int             `json:"status_code"`
	Body       json.RawMessage `json:"body"`
	Status     string          `json:"status"`
	URL        string          `json:"url"`
	State      string          `json:"state"`
	UserCode   string          `json:"user_code"`
	ExpiresIn  int64           `json:"expires_in"`
}

func (s *Server) cpaCall(ctx context.Context, method, path string, data any) (cpaReply, int) {
	var out cpaReply
	var body []byte
	if data != nil {
		body, _ = json.Marshal(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.cfg.CLIProxy.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return out, 502
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.CLIProxy.ManagementKey)
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cpaHTTP.Do(req)
	if err != nil {
		return out, 502
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return out, resp.StatusCode
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return cpaReply{}, 502
	}
	return out, 200
}
func cpaError(w http.ResponseWriter, code int) {
	msg := "CLIProxyAPI 响应异常，请检查服务地址和网络连接"
	switch code {
	case 401, 403:
		msg = "CLIProxyAPI 拒绝访问，请检查管理密钥和管理来源限制"
	case 404:
		msg = "管理接口未开启或该版本不支持此操作"
	case 400, 409, 422:
		msg = "CLIProxyAPI 未接受该操作，请核对账号或重新授权"
	case 429:
		msg = "CLIProxyAPI 请求受限，请稍后重试"
	}
	writeErr(w, 502, "cliproxy_error", msg)
}
func (s *Server) cpaList(ctx context.Context) ([]cpaRecord, string, int) {
	path := "/v8/management/credentials"
	res, code := s.cpaCall(ctx, "GET", path, nil)
	// Only an unsupported read may fall back. Never replay a mutation.
	if code == 404 {
		path = "/v0/management/auth-files"
		res, code = s.cpaCall(ctx, "GET", path, nil)
	}
	if code == 200 && res.Files == nil {
		return nil, path, 502
	}
	return res.Files, path, code
}

type cpaFlow struct {
	Admin    int64
	Provider string
	State    string
	Legacy   bool
	Until    int64
}
type cpaInput struct {
	Name     string `json:"name"`
	Disabled *bool  `json:"disabled"`
	Provider string `json:"provider"`
	Session  string `json:"session"`
	Callback string `json:"callback"`
}

func (s *Server) cliProxy(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	w.Header().Set("Cache-Control", "no-store")
	action := r.PathValue("action")
	if s.cfg.CLIProxy.ManagementKey == "" {
		if action == "" {
			writeOK(w, map[string]bool{"configured": false})
		} else {
			writeErr(w, 503, "not_configured", "尚未配置 CLIProxyAPI")
		}
		return
	}
	var in cpaInput
	if action != "" {
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		if decodeJSON(r, &in) != nil {
			writeErr(w, 400, "invalid_request", "请求格式错误")
			return
		}
	}
	if action == "poll" || action == "callback" || action == "cancel" {
		s.cpaContinue(w, r, u, in, action)
		return
	}
	files, path, code := s.cpaList(r.Context())
	if code != 200 {
		cpaError(w, code)
		return
	}
	legacy := strings.HasPrefix(path, "/v0/")
	switch action {
	case "":
		version := "v8"
		if legacy {
			version = "v0"
		}
		items := make([]cpaAccount, len(files))
		for i, f := range files {
			items[i] = f.account()
		}
		writeOK(w, map[string]any{"configured": true, "version": version, "items": items})
	case "quota":
		for _, f := range files {
			if f.Name != "" && f.Name == in.Name && f.account().Quota {
				s.cpaQuota(w, r, f, legacy)
				return
			}
		}
		writeErr(w, 400, "quota_unavailable", "账号不可用或未提供额度查询")
	case "start":
		s.cpaStart(w, r, u, in.Provider, legacy)
	case "delete", "status":
		found := false
		for _, a := range files {
			if a.Name == in.Name && a.account().Mutable {
				found = true
				break
			}
		}
		if !found {
			writeErr(w, 400, "invalid_account", "仅能操作列表内的本地认证文件")
			return
		}
		var res cpaReply
		auditAction := "delete"
		if action == "delete" {
			res, code = s.cpaCall(r.Context(), "DELETE", path+"?name="+url.QueryEscape(in.Name), nil)
		} else {
			if in.Disabled == nil {
				writeErr(w, 400, "invalid_request", "缺少目标状态")
				return
			}
			auditAction = "enable"
			if *in.Disabled {
				auditAction = "disable"
			}
			res, code = s.cpaCall(r.Context(), "PATCH", path+"/status", map[string]any{"name": in.Name, "disabled": *in.Disabled})
		}
		if code != 200 || res.Status != "ok" {
			cpaError(w, code)
			return
		}
		s.audit(r, u, "cpa_"+auditAction, "cliproxy", 0, in.Name)
		writeOK(w, map[string]bool{"ok": true})
	default:
		writeErr(w, 404, "not_found", "未知操作")
	}
}

func (s *Server) cpaSessionKey() []byte {
	return auth.DeriveKey("relaygo/cliproxy/session/v1\x00" + s.pepper)
}
func (s *Server) cpaStart(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser, provider string, legacy bool) {
	oldPath, ok := map[string]string{"codex": "codex", "claude": "anthropic", "antigravity": "antigravity", "gemini": "gemini-cli", "kimi": "kimi", "xai": "xai"}[provider]
	if !ok || (legacy && (provider == "kimi" || provider == "xai")) || (!legacy && provider == "gemini") {
		writeErr(w, 400, "invalid_provider", "当前版本不支持该授权方式")
		return
	}
	path := "/v8/management/oauth/auth-url?is_webui=true&provider=" + provider
	if legacy {
		path = "/v0/management/" + oldPath + "-auth-url?is_webui=true"
	}
	res, code := s.cpaCall(r.Context(), "GET", path, nil)
	login, err := url.Parse(res.URL)
	if code != 200 || res.Status != "ok" || res.State == "" || err != nil || login.Scheme != "https" || login.Hostname() == "" || login.User != nil {
		cpaError(w, code)
		return
	}
	ttl := int64(600)
	if res.ExpiresIn > 0 && res.ExpiresIn < ttl {
		ttl = res.ExpiresIn
	}
	flow := cpaFlow{u.ID, provider, res.State, legacy, time.Now().Unix() + ttl}
	raw, _ := json.Marshal(flow)
	token, err := auth.Encrypt(s.cpaSessionKey(), raw)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	s.audit(r, u, "cpa_oauth_start", "cliproxy", 0, provider)
	writeOK(w, map[string]any{"url": res.URL, "session": base64.RawURLEncoding.EncodeToString(token), "user_code": res.UserCode, "expires_in": ttl})
}

func (s *Server) cpaContinue(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser, in cpaInput, action string) {
	blob, err := base64.RawURLEncoding.DecodeString(in.Session)
	raw, decErr := auth.Decrypt(s.cpaSessionKey(), blob)
	var flow cpaFlow
	if err != nil || decErr != nil || json.Unmarshal(raw, &flow) != nil || flow.Admin != u.ID || flow.Until <= time.Now().Unix() {
		writeErr(w, 400, "invalid_session", "授权会话已失效，请重新开始")
		return
	}
	state := "?state=" + url.QueryEscape(flow.State)
	path, method := "/v8/management/oauth/status"+state, "GET"
	var data any
	if flow.Legacy {
		path = "/v0/management/get-auth-status" + state
	}
	switch action {
	case "cancel":
		if flow.Legacy {
			writeErr(w, 400, "unsupported", "旧版只能停止等待")
			return
		}
		path, method = "/v8/management/oauth/session"+state, "DELETE"
	case "callback":
		cb, err := url.Parse(strings.TrimSpace(in.Callback))
		if err != nil || cb.Query().Get("state") != flow.State || cb.Query().Get("code") == "" || cb.Query().Get("error") != "" {
			writeErr(w, 400, "invalid_callback", "回调地址不属于本次授权或缺少授权码")
			return
		}
		method, path = "POST", "/v8/management/oauth/callback"
		if flow.Legacy {
			path = "/v0/management/oauth-callback"
		}
		data = map[string]string{"provider": flow.Provider, "state": flow.State, "code": cb.Query().Get("code")}
	}
	res, code := s.cpaCall(r.Context(), method, path, data)
	if code != 200 || (res.Status != "ok" && res.Status != "wait" && res.Status != "error") {
		cpaError(w, code)
		return
	}
	if action == "cancel" && !res.Cancelled {
		writeErr(w, 409, "not_cancelled", "授权已结束或无法取消，请刷新列表")
		return
	}
	if action == "poll" && res.Status == "ok" {
		s.audit(r, u, "cpa_oauth_ok", "cliproxy", 0, flow.Provider)
	}
	writeOK(w, map[string]string{"status": res.Status})
}
