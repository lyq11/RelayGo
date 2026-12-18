package httpapi

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Never accept a client-supplied URL, token, auth_index or arbitrary header.
// Only CLIProxyAPI resolves the token placeholder.
var quotaURLs = map[string]string{
	"codex":       "https://chatgpt.com/backend-api/wham/usage",
	"claude":      "https://api.anthropic.com/api/oauth/usage",
	"antigravity": "https://daily-cloudcode-pa.googleapis.com/v1internal:retrieveUserQuotaSummary",
	"gemini":      "https://cloudcode-pa.googleapis.com/v1internal:retrieveUserQuota",
	"gemini-cli":  "https://cloudcode-pa.googleapis.com/v1internal:retrieveUserQuota",
	"kimi":        "https://api.kimi.com/coding/v1/usages",
	"kimi-ai":     "https://api.kimi.ai/coding/v1/usages",
	"xai":         "https://cli-chat-proxy.grok.com/v1/billing?format=credits",
}

func (s *Server) cpaQuota(w http.ResponseWriter, r *http.Request, f cpaRecord, legacy bool) {
	headers := map[string]string{"Authorization": "Bearer $TOKEN$", "Content-Type": "application/json", "Accept": "application/json"}
	request := map[string]any{"auth_index": f.AuthIndex, "method": "GET", "url": quotaURLs[f.Provider], "header": headers}
	switch f.Provider {
	case "codex":
		var id struct {
			Account string `json:"chatgpt_account_id"`
		}
		if json.Unmarshal(f.IDToken, &id) == nil && id.Account != "" && !strings.ContainsAny(id.Account, "\r\n") {
			headers["Chatgpt-Account-Id"] = id.Account
		}
	case "claude":
		headers["anthropic-beta"] = "oauth-2025-04-20"
	case "antigravity", "gemini", "gemini-cli":
		if f.ProjectID == "" {
			writeErr(w, 422, "missing_project", "账号列表缺少项目 ID，无法查询额度")
			return
		}
		project, _ := json.Marshal(map[string]string{"project": f.ProjectID})
		request["method"] = "POST"
		request["data"] = string(project)
	}
	path := "/v8/management/requests/api-call"
	if legacy {
		path = "/v0/management/api-call"
	}
	res, code := s.cpaCall(r.Context(), "POST", path, request)
	if code != 200 {
		cpaError(w, code)
		return
	}
	if res.StatusCode != 200 {
		msg := "额度接口没有返回可用结果"
		switch res.StatusCode {
		case 401, 403:
			msg = "账号授权已失效或无权读取额度"
		case 429:
			msg = "额度查询频率受限，请稍后再试"
		}
		writeErr(w, 502, "quota_error", msg)
		return
	}
	raw := res.Body
	var str string
	if json.Unmarshal(raw, &str) == nil {
		raw = []byte(str)
	}
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil {
		writeErr(w, 502, "quota_error", "无法解析额度响应")
		return
	}
	result := parseCPAQuota(f.Provider, payload, time.Now())
	if len(result.Windows) == 0 && result.Credits == "" {
		writeErr(w, 422, "quota_missing", "服务商未返回可识别的额度数据")
		return
	}
	writeOK(w, result)
}

type quotaWindow struct {
	Label     string  `json:"label"`
	Remaining float64 `json:"remaining"`
	Reset     int64   `json:"reset,omitempty"`
}
type accountQuota struct {
	Windows []quotaWindow `json:"windows"`
	Credits string        `json:"credits,omitempty"`
	Plan    string        `json:"plan,omitempty"`
	Checked int64         `json:"checked"`
}

func qMap(v any) map[string]any { m, _ := v.(map[string]any); return m }
func qList(v any) []any         { l, _ := v.([]any); return l }
func qStr(v any) string         { s, _ := v.(string); return s }
func qNum(v any) (float64, bool) {
	n, ok := v.(float64)
	if !ok {
		var err error
		n, err = strconv.ParseFloat(qStr(v), 64)
		ok = err == nil
	}
	return n, ok && !math.IsInf(n, 0) && !math.IsNaN(n)
}
func qReset(v any) int64 {
	if n, ok := qNum(v); ok && n > 0 {
		if n > 1e12 {
			n /= 1000
		}
		if n < 1e11 {
			return int64(n)
		}
	}
	if t, err := time.Parse(time.RFC3339, qStr(v)); err == nil {
		return t.Unix()
	}
	return 0
}
func parseCPAQuota(provider string, m map[string]any, now time.Time) accountQuota {
	q := accountQuota{Checked: now.Unix(), Windows: []quotaWindow{}}
	add := func(label string, remaining float64, reset int64) {
		if math.IsNaN(remaining) || math.IsInf(remaining, 0) {
			return
		}
		q.Windows = append(q.Windows, quotaWindow{strings.TrimSpace(label), max(0, min(100, remaining)), reset})
	}
	switch provider {
	case "codex":
		q.Plan = qStr(m["plan_type"])
		for _, pair := range [][2]string{{"rate_limit", ""}, {"code_review_rate_limit", "代码审查 "}} {
			limit := qMap(m[pair[0]])
			for _, key := range []string{"primary_window", "secondary_window"} {
				w := qMap(limit[key])
				used, ok := qNum(w["used_percent"])
				if !ok || used < 0 {
					continue
				}
				duration, _ := qNum(w["limit_window_seconds"])
				title := map[string]string{"primary_window": "主额度", "secondary_window": "次额度"}[key]
				if duration == 18000 {
					title = "5 小时"
				} else if duration == 604800 {
					title = "7 天"
				}
				reset := qReset(w["reset_at"])
				if delta, valid := qNum(w["reset_after_seconds"]); reset == 0 && valid && delta >= 0 && delta < 31536000 {
					reset = now.Unix() + int64(delta)
				}
				add(pair[1]+title, 100-used, reset)
			}
		}
		c := qMap(m["credits"])
		if c["unlimited"] == true {
			q.Credits = "不限"
		} else if n, ok := qNum(c["balance"]); ok && c["has_credits"] != false {
			q.Credits = strconv.FormatFloat(n, 'f', -1, 64)
		}
	case "claude":
		for _, pair := range [][2]string{{"five_hour", "5 小时"}, {"seven_day", "7 天"}, {"seven_day_opus", "Opus 7 天"}, {"seven_day_sonnet", "Sonnet 7 天"}, {"seven_day_oauth_apps", "OAuth 应用 7 天"}, {"seven_day_cowork", "Cowork 7 天"}} {
			w := qMap(m[pair[0]])
			if used, ok := qNum(w["utilization"]); ok && used >= 0 {
				add(pair[1], 100-used, qReset(w["resets_at"]))
			}
		}
	case "antigravity", "gemini", "gemini-cli":
		groups := qList(m["groups"])
		if len(groups) == 0 {
			groups = []any{m}
		}
		for _, group := range groups {
			g := qMap(group)
			for _, item := range qList(g["buckets"]) {
				b := qMap(item)
				remaining, ok := qNum(b["remainingFraction"])
				if !ok || remaining < 0 || remaining > 1 {
					continue
				}
				name := qStr(b["displayName"])
				if name == "" {
					name = qStr(b["modelId"])
				}
				if name == "" {
					name = qStr(b["bucketId"])
				}
				add(qStr(g["displayName"])+" "+name, 100*remaining, qReset(b["resetTime"]))
			}
		}
	case "kimi", "kimi-ai":
		for _, item := range append([]any{m["usage"]}, qList(m["limits"])...) {
			w := qMap(item)
			label := qStr(w["name"])
			if label == "" {
				label = "用量限额"
			}
			if detail := qMap(w["detail"]); detail != nil {
				w = detail
			}
			total, ok := qNum(w["limit"])
			if !ok || total <= 0 {
				continue
			}
			left, ok := qNum(w["remaining"])
			if !ok {
				used, valid := qNum(w["used"])
				if !valid {
					continue
				}
				left = total - used
			}
			add(label, 100*left/total, qReset(w["resetAt"]))
		}
	case "xai":
		config := qMap(m["config"])
		if used, ok := qNum(config["creditUsagePercent"]); ok && used >= 0 {
			add("积分周期", 100-used, qReset(qMap(config["currentPeriod"])["end"]))
		}
	}
	return q
}
