package httpapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"modles/internal/auth"
	"modles/internal/domain"
	"net/http"
	"strings"
	"time"
)

// Probe only a stored model with a fixed, bounded sample. Never return upstream headers or raw content.
func (s *Server) probeModel(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var in struct {
		Endpoint string
		Stream   bool
		Confirm  bool
	}
	id, err := pathID(r, "id")
	if err != nil || decodeJSON(r, &in) != nil || !in.Confirm {
		writeErr(w, 400, "invalid_request", "请确认发起真实调用")
		return
	}
	m, err := s.st.GetSiteModel(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "模型")
		return
	}
	site, err := s.st.GetSite(r.Context(), m.SiteID)
	if err != nil {
		s.handleStoreErr(w, r, err, "站点")
		return
	}
	anthropic := site.Protocol == domain.ProtocolAnthropic
	if anthropic != (in.Endpoint == "messages") {
		writeErr(w, 400, "invalid_request", "协议与站点不匹配")
		return
	}
	payload := map[string]any{"model": m.UpstreamName}
	const question = "Reply with OK."
	switch in.Endpoint {
	case "chat/completions", "messages":
		payload["messages"] = []map[string]string{{"role": "user", "content": question}}
		payload["max_tokens"] = 32
		payload["stream"] = in.Stream
		if !anthropic && in.Stream && site.InjectStreamUsage {
			payload["stream_options"] = map[string]bool{"include_usage": true}
		}
	case "responses":
		payload["input"] = question
		payload["max_output_tokens"] = 32
		payload["stream"] = in.Stream
	case "embeddings":
		if in.Stream {
			writeErr(w, 400, "invalid_request", "Embeddings 不支持流式")
			return
		}
		payload["input"] = "hello"
	default:
		writeErr(w, 400, "invalid_request", "不支持该接口")
		return
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(r.Context(), "POST", strings.TrimRight(site.BaseURL, "/")+"/"+in.Endpoint, bytes.NewReader(body))
	if err != nil {
		writeErr(w, 400, "invalid_request", "上游地址有误")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if in.Stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	if anthropic {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	if len(site.APIKeyEnc) > 0 {
		key, e := auth.Decrypt(s.aesKey, site.APIKeyEnc)
		if e != nil {
			writeErr(w, 500, "invalid_config", "无法读取站点密钥")
			return
		}
		if anthropic {
			req.Header.Set("x-api-key", string(key))
		} else {
			req.Header.Set("Authorization", "Bearer "+string(key))
		}
	}
	for k, v := range site.Headers {
		req.Header.Set(k, v)
	}
	s.audit(r, u, "probe_model", "site_model", id, fmt.Sprintf("%s stream=%t", in.Endpoint, in.Stream))
	start := time.Now()
	resp, err := s.probeClient.Do(req)
	if err != nil {
		writeOK(w, map[string]any{"ok": false, "error": "上游连接失败或超时", "latency_ms": time.Since(start).Milliseconds()})
		return
	}
	defer resp.Body.Close()
	result := map[string]any{"status": resp.StatusCode, "ok": false}
	defer func() { result["latency_ms"] = time.Since(start).Milliseconds(); writeOK(w, result) }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		result["error"] = "上游返回非成功状态"
		return
	}
	result["first_byte_ms"] = time.Since(start).Milliseconds()
	ok, usage := readProbe(io.LimitReader(resp.Body, 2<<20), in.Endpoint, in.Stream)
	result["ok"] = ok
	result["usage"] = usage
	if !ok {
		result["error"] = "响应结构不匹配或流未正常结束"
	}
}

func readProbe(src io.Reader, endpoint string, stream bool) (bool, bool) {
	usage := false
	check := func(v map[string]any) bool {
		if u, ok := v["usage"].(map[string]any); ok && len(u) > 0 {
			usage = true
		}
		if v["error"] != nil {
			return false
		}
		switch endpoint {
		case "responses":
			return v["object"] == "response" && (v["status"] == "completed" || v["status"] == "incomplete")
		case "messages":
			return v["type"] == "message" && v["content"] != nil
		case "embeddings":
			a, _ := v["data"].([]any)
			return len(a) > 0
		default:
			a, _ := v["choices"].([]any)
			return len(a) > 0
		}
	}
	if !stream {
		var v map[string]any
		if json.NewDecoder(src).Decode(&v) != nil {
			return false, false
		}
		valid := check(v)
		return valid, usage
	}
	scan := bufio.NewScanner(src)
	scan.Buffer(make([]byte, 4096), 2<<20)
	seen := false
	for scan.Scan() {
		line := scan.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "[DONE]" {
			return endpoint == "chat/completions" && seen, usage
		}
		var v map[string]any
		if json.Unmarshal([]byte(data), &v) != nil || v["error"] != nil || v["type"] == "error" {
			return false, usage
		}
		valid := check(v)
		switch endpoint {
		case "chat/completions":
			seen = seen || valid
		case "responses":
			if v["type"] == "response.completed" || v["type"] == "response.incomplete" {
				nested, _ := v["response"].(map[string]any)
				check(nested)
				return nested != nil && nested["error"] == nil, usage
			}
		case "messages":
			if v["type"] == "message_start" {
				seen = true
				msg, _ := v["message"].(map[string]any)
				check(msg)
			}
			if v["type"] == "message_stop" {
				return seen, usage
			}
		}
	}
	return false, usage
}
