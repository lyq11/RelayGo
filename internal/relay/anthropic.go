package relay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"modles/internal/pricing"
)

// ============================ 请求：Anthropic → OpenAI ============================

// anthropicToOpenAI 把 Anthropic Messages API 的请求体转换成 OpenAI chat/completions 请求体。
// 只做转发所需的字段映射，未知字段直接丢弃（OpenAI 上游不认）。
func anthropicToOpenAI(in map[string]any) (map[string]any, error) {
	out := map[string]any{}
	if v, ok := in["model"]; ok {
		out["model"] = v
	}
	msgs := make([]any, 0, 8)

	// system（字符串或内容块数组）→ system 消息
	if sys, ok := in["system"]; ok && sys != nil {
		if s := anthropicText(sys); s != "" {
			msgs = append(msgs, map[string]any{"role": "system", "content": s})
		}
	}

	rawMsgs, _ := in["messages"].([]any)
	for _, rm := range rawMsgs {
		mm, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		switch c := mm["content"].(type) {
		case string:
			msgs = append(msgs, map[string]any{"role": role, "content": c})
		case []any:
			if role == "assistant" {
				msgs = append(msgs, anthropicAssistantMessage(c))
			} else {
				msgs = append(msgs, anthropicUserMessages(c)...)
			}
		}
	}
	out["messages"] = msgs

	// 采样参数
	for _, k := range []string{"max_tokens", "temperature", "top_p", "presence_penalty", "frequency_penalty", "stream", "user"} {
		if v, ok := in[k]; ok && v != nil {
			out[k] = v
		}
	}
	if ss, ok := in["stop_sequences"].([]any); ok && len(ss) > 0 {
		out["stop"] = ss
	}

	// tools
	if tools, ok := in["tools"].([]any); ok && len(tools) > 0 {
		oaTools := make([]any, 0, len(tools))
		for _, t := range tools {
			tm, ok := t.(map[string]any)
			if !ok {
				continue
			}
			name, _ := tm["name"].(string)
			if name == "" {
				continue
			}
			fn := map[string]any{"name": name}
			if d, ok := tm["description"].(string); ok {
				fn["description"] = d
			}
			if sc, ok := tm["input_schema"]; ok && sc != nil {
				fn["parameters"] = sc
			}
			oaTools = append(oaTools, map[string]any{"type": "function", "function": fn})
		}
		if len(oaTools) > 0 {
			out["tools"] = oaTools
		}
		if tc, ok := in["tool_choice"].(map[string]any); ok {
			typ, _ := tc["type"].(string)
			switch typ {
			case "auto":
				out["tool_choice"] = "auto"
			case "any":
				out["tool_choice"] = "required"
			case "none":
				out["tool_choice"] = "none"
			case "tool":
				if name, ok := tc["name"].(string); ok && name != "" {
					out["tool_choice"] = map[string]any{
						"type":     "function",
						"function": map[string]any{"name": name},
					}
				}
			}
		}
	}
	return out, nil
}

// anthropicAssistantMessage 把 assistant 的 text / tool_use 块转换成带 tool_calls 的消息。
func anthropicAssistantMessage(blocks []any) map[string]any {
	var texts []string
	var toolCalls []any
	for _, b := range blocks {
		bm, ok := b.(map[string]any)
		if !ok {
			continue
		}
		switch bm["type"] {
		case "text":
			if s, ok := bm["text"].(string); ok {
				texts = append(texts, s)
			}
		case "tool_use":
			id, _ := bm["id"].(string)
			name, _ := bm["name"].(string)
			args := "{}"
			if input, ok := bm["input"]; ok && input != nil {
				if raw, err := json.Marshal(input); err == nil {
					args = string(raw)
				}
			}
			toolCalls = append(toolCalls, map[string]any{
				"id":       id,
				"type":     "function",
				"function": map[string]any{"name": name, "arguments": args},
			})
		}
	}
	msg := map[string]any{"role": "assistant"}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
		if len(texts) == 0 {
			msg["content"] = nil
		} else {
			msg["content"] = strings.Join(texts, "")
		}
	} else {
		msg["content"] = strings.Join(texts, "")
	}
	return msg
}

// anthropicUserMessages 把 user 的内容块转换成一条或多条消息：
// text/image 归入 user 消息，tool_result 拆成独立的 role=tool 消息。
func anthropicUserMessages(blocks []any) []any {
	out := []any{}
	parts := []any{}
	flush := func() {
		if len(parts) == 0 {
			return
		}
		if len(parts) == 1 {
			if pm, ok := parts[0].(map[string]any); ok && pm["type"] == "text" {
				if s, ok := pm["text"].(string); ok {
					out = append(out, map[string]any{"role": "user", "content": s})
					parts = parts[:0]
					return
				}
			}
		}
		out = append(out, map[string]any{"role": "user", "content": parts})
		parts = nil
	}
	for _, b := range blocks {
		bm, ok := b.(map[string]any)
		if !ok {
			continue
		}
		switch bm["type"] {
		case "text":
			if s, ok := bm["text"].(string); ok {
				parts = append(parts, map[string]any{"type": "text", "text": s})
			}
		case "image":
			if u := anthropicImageURL(bm); u != "" {
				parts = append(parts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": u},
				})
			}
		case "tool_result":
			flush()
			tid, _ := bm["tool_use_id"].(string)
			out = append(out, map[string]any{
				"role":         "tool",
				"tool_call_id": tid,
				"content":      anthropicText(bm["content"]),
			})
		}
	}
	flush()
	return out
}

// anthropicText 提取 Anthropic 内容（字符串 / 内容块数组）里的文本。
func anthropicText(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case map[string]any:
		if s, ok := c["text"].(string); ok {
			return s
		}
	case []any:
		var sb strings.Builder
		for _, b := range c {
			bm, ok := b.(map[string]any)
			if !ok {
				continue
			}
			if s, ok := bm["text"].(string); ok {
				sb.WriteString(s)
			}
			if tc, ok := bm["content"]; ok && bm["type"] == "tool_result" {
				sb.WriteString(anthropicText(tc))
			}
		}
		return sb.String()
	}
	return ""
}

func anthropicImageURL(bm map[string]any) string {
	src, ok := bm["source"].(map[string]any)
	if !ok {
		return ""
	}
	switch t, _ := src["type"].(string); t {
	case "base64":
		mt, _ := src["media_type"].(string)
		data, _ := src["data"].(string)
		if data == "" {
			return ""
		}
		if mt == "" {
			mt = "image/png"
		}
		return "data:" + mt + ";base64," + data
	case "url":
		u, _ := src["url"].(string)
		return u
	}
	return ""
}

// ============================ 响应：非流式 OpenAI → Anthropic ============================

func anthropicStopReason(finishReason string) string {
	switch finishReason {
	case "length":
		return "max_tokens"
	case "tool_calls", "function_call":
		return "tool_use"
	default:
		return "end_turn"
	}
}

// anthropicUsage 把内部计量结果映射成 Anthropic usage。
// Anthropic 的 input_tokens 不含缓存部分：input = prompt - cached - cache_write。
func anthropicUsage(ui UsageInfo) map[string]any {
	in := ui.Prompt - ui.Cached - ui.CacheWrite
	if in < 0 {
		in = 0
	}
	u := map[string]any{
		"input_tokens":  in,
		"output_tokens": ui.Completion,
	}
	if ui.Cached > 0 {
		u["cache_read_input_tokens"] = ui.Cached
	}
	if ui.CacheWrite > 0 {
		u["cache_creation_input_tokens"] = ui.CacheWrite
	}
	return u
}

func anthropicMessageID(openAIID, reqID string) string {
	if openAIID != "" {
		if strings.HasPrefix(openAIID, "msg_") {
			return openAIID
		}
		return "msg_" + openAIID
	}
	return "msg_" + strings.TrimPrefix(reqID, "req_")
}

// openAIToAnthropic 把 OpenAI chat/completions 的非流式响应转成 Anthropic message 对象。
func openAIToAnthropic(body []byte, publicModel string) ([]byte, bool) {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, false
	}
	choices, _ := m["choices"].([]any)
	if len(choices) == 0 {
		return nil, false
	}
	c0, ok := choices[0].(map[string]any)
	if !ok {
		return nil, false
	}

	content := []any{}
	hasToolUse := false
	if msg, ok := c0["message"].(map[string]any); ok {
		if s, ok := msg["reasoning_content"].(string); ok && s != "" {
			content = append(content, map[string]any{"type": "thinking", "thinking": s})
		}
		if s, ok := msg["content"].(string); ok && s != "" {
			content = append(content, map[string]any{"type": "text", "text": s})
		}
		if tcs, ok := msg["tool_calls"].([]any); ok {
			for i, tc := range tcs {
				tcm, ok := tc.(map[string]any)
				if !ok {
					continue
				}
				fn, _ := tcm["function"].(map[string]any)
				id, _ := tcm["id"].(string)
				if id == "" {
					id = fmt.Sprintf("toolu_%d", i)
				}
				name, _ := fn["name"].(string)
				input := map[string]any{}
				if args, ok := fn["arguments"].(string); ok && strings.TrimSpace(args) != "" {
					_ = json.Unmarshal([]byte(args), &input)
				}
				content = append(content, map[string]any{
					"type": "tool_use", "id": id, "name": name, "input": input,
				})
				hasToolUse = true
			}
		}
	}

	stopReason := "end_turn"
	if fr, ok := c0["finish_reason"].(string); ok && fr != "" {
		stopReason = anthropicStopReason(fr)
	}
	if hasToolUse {
		stopReason = "tool_use"
	}

	usage := map[string]any{"input_tokens": 0, "output_tokens": 0}
	if u, ok := m["usage"].(map[string]any); ok {
		if ui, ok := parseUsageMap(u); ok {
			usage = anthropicUsage(ui)
		}
	}

	openAIID, _ := m["id"].(string)
	out := map[string]any{
		"id":            anthropicMessageID(openAIID, ""),
		"type":          "message",
		"role":          "assistant",
		"model":         publicModel,
		"content":       content,
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage":         usage,
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, false
	}
	return b, true
}

// writeAnthropicError 按 Anthropic 的错误结构写回。
func writeAnthropicError(w http.ResponseWriter, status int, code, message string) {
	typ := "api_error"
	switch {
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity || status == http.StatusNotFound:
		typ = "invalid_request_error"
	case status == http.StatusUnauthorized:
		typ = "authentication_error"
	case status == http.StatusForbidden:
		typ = "permission_error"
	case status == http.StatusPaymentRequired:
		typ = "insufficient_quota"
	case status == http.StatusTooManyRequests:
		typ = "rate_limit_error"
	case status == http.StatusRequestEntityTooLarge:
		typ = "request_too_large"
	}
	writeJSON(w, status, map[string]any{
		"type": "error",
		"error": map[string]any{
			"type":    typ,
			"message": message,
			"code":    code,
		},
	})
}

// ============================ 流式：OpenAI chunks → Anthropic SSE ============================

// anthropicStreamWriter 把上游 OpenAI 的 SSE 分块实时翻译成 Anthropic 的事件流。
type anthropicStreamWriter struct {
	w             http.ResponseWriter
	flusher       http.Flusher
	reqID         string
	model         string
	estIn         int64
	charsPerToken int

	started bool
	err     error

	nextIndex int // 下一个可用的 content block 下标

	// 当前打开的内容块：-1 表示没有
	curIndex int
	curType  string // "text" | "thinking" | "tool_use" | ""

	tools      map[int]*pendingTool
	toolBytes  int
	hasToolUse bool

	finishReason string
	usage        UsageInfo
	usageFound   bool

	outputBytes int
}

func newAnthropicStreamWriter(w http.ResponseWriter, flusher http.Flusher, model, reqID string, estIn int64, charsPerToken int) *anthropicStreamWriter {
	return &anthropicStreamWriter{
		w: w, flusher: flusher, reqID: reqID, model: model, estIn: estIn,
		charsPerToken: charsPerToken,
		curIndex:      -1, tools: map[int]*pendingTool{},
	}
}

func (a *anthropicStreamWriter) event(name string, payload any) {
	if a.err != nil {
		return
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	if _, err := fmt.Fprintf(a.w, "event: %s\ndata: %s\n\n", name, b); err != nil {
		a.err = err
		return
	}
	if a.flusher != nil {
		a.flusher.Flush()
	}
}

func (a *anthropicStreamWriter) ensureStart() {
	if a.started {
		return
	}
	a.started = true
	a.event("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            anthropicMessageID("", a.reqID),
			"type":          "message",
			"role":          "assistant",
			"model":         a.model,
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			// 流式场景上游 usage 只有在最后一帧才到达，这里的 input_tokens 是预估值，
			// 权威数字在 message_delta.usage 里给出。
			"usage": map[string]any{"input_tokens": a.estIn, "output_tokens": 0},
		},
	})
}

// closeBlock 关闭当前打开的内容块。
func (a *anthropicStreamWriter) closeBlock() {
	if a.curIndex < 0 {
		return
	}
	a.event("content_block_stop", map[string]any{
		"type":  "content_block_stop",
		"index": a.curIndex,
	})
	a.curIndex = -1
	a.curType = ""
}

// openBlock 关闭旧块并开启一个新块。
func (a *anthropicStreamWriter) openBlock(blockType string, block map[string]any) int {
	a.ensureStart()
	a.closeBlock()
	idx := a.nextIndex
	a.nextIndex++
	a.curIndex = idx
	a.curType = blockType
	a.event("content_block_start", map[string]any{
		"type":          "content_block_start",
		"index":         idx,
		"content_block": block,
	})
	return idx
}

// FeedLine 喂入上游 SSE 的一行，翻译并写出 Anthropic 事件。
func (a *anthropicStreamWriter) FeedLine(line []byte) {
	if a.err != nil {
		return
	}
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || !bytes.HasPrefix(trimmed, []byte("data:")) {
		return
	}
	payload := bytes.TrimSpace(trimmed[len("data:"):])
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return
	}
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return
	}

	// usage 帧（OpenAI stream_options.include_usage 的最后一帧）
	if u, ok := m["usage"].(map[string]any); ok {
		if ui, ok := parseUsageMap(u); ok && ui.Prompt+ui.Completion > 0 {
			a.usage = ui
			a.usageFound = true
		}
	}

	choices, ok := m["choices"].([]any)
	if !ok || len(choices) == 0 {
		return
	}
	c0, ok := choices[0].(map[string]any)
	if !ok {
		return
	}
	if fr, ok := c0["finish_reason"].(string); ok && fr != "" {
		a.finishReason = fr
	}
	delta, ok := c0["delta"].(map[string]any)
	if !ok {
		if txt, ok := c0["text"].(string); ok && txt != "" {
			a.writeText(txt)
		}
		return
	}

	// 思维链（DeepSeek 等）→ thinking 块
	if rc, ok := delta["reasoning_content"].(string); ok && rc != "" {
		a.writeThinking(rc)
	}
	// 正文 → text 块
	if s, ok := delta["content"].(string); ok && s != "" {
		a.writeText(s)
	}
	// 工具调用 → tool_use 块
	if tcs, ok := delta["tool_calls"].([]any); ok {
		for _, tc := range tcs {
			tcm, ok := tc.(map[string]any)
			if !ok {
				continue
			}
			a.writeToolCallDelta(tcm)
		}
	}
}

func (a *anthropicStreamWriter) writeText(s string) {
	a.outputBytes += len(s)
	if a.curType != "text" {
		a.openBlock("text", map[string]any{"type": "text", "text": ""})
	}
	a.event("content_block_delta", map[string]any{
		"type":  "content_block_delta",
		"index": a.curIndex,
		"delta": map[string]any{"type": "text_delta", "text": s},
	})
}

func (a *anthropicStreamWriter) writeThinking(s string) {
	a.outputBytes += len(s)
	if a.curType != "thinking" {
		a.openBlock("thinking", map[string]any{"type": "thinking", "thinking": ""})
	}
	a.event("content_block_delta", map[string]any{
		"type":  "content_block_delta",
		"index": a.curIndex,
		"delta": map[string]any{"type": "thinking_delta", "thinking": s},
	})
}

// Tool deltas can interleave. Emit one complete block per index in order.
var errToolDataLimit = errors.New("upstream tool data exceeds limit")

type pendingTool struct {
	id, name string
	args     strings.Builder
}

func (a *anthropicStreamWriter) writeToolCallDelta(tc map[string]any) {
	idx := int(numFromAny(tc["index"]))
	fn, _ := tc["function"].(map[string]any)
	id, _ := tc["id"].(string)
	name, _ := fn["name"].(string)
	args, _ := fn["arguments"].(string)
	a.toolBytes += len(id) + len(name) + len(args)
	if idx < 0 || idx >= 1024 || a.toolBytes > 16<<20 {
		a.err = errToolDataLimit
		return
	}
	p := a.tools[idx]
	if p == nil {
		p = &pendingTool{}
		a.tools[idx] = p
	}
	if id != "" {
		p.id = id
	}
	if name != "" {
		p.name = name
		a.outputBytes += len(name)
	}
	p.args.WriteString(args)
	a.outputBytes += len(args)
	a.hasToolUse = true
}

func (a *anthropicStreamWriter) flushTools() {
	for _, idx := range slices.Sorted(maps.Keys(a.tools)) {
		p := a.tools[idx]
		if p.id == "" {
			p.id = fmt.Sprintf("toolu_%s_%d", strings.TrimPrefix(a.reqID, "req_"), idx)
		}
		block := a.openBlock("tool_use", map[string]any{"type": "tool_use", "id": p.id, "name": p.name, "input": map[string]any{}})
		if p.args.Len() > 0 {
			a.event("content_block_delta", map[string]any{"type": "content_block_delta", "index": block, "delta": map[string]any{"type": "input_json_delta", "partial_json": p.args.String()}})
		}
	}
}

// Finish 收尾：关闭内容块、发 message_delta（含最终 usage）与 message_stop，并返回计量结果。
func (a *anthropicStreamWriter) Finish() UsageInfo {
	a.ensureStart()
	a.flushTools()
	a.closeBlock()

	ui := a.usage
	if !a.usageFound {
		// 上游没给 usage：按请求体估算的输入 + 累积文本估算的输出兜底
		ui = UsageInfo{
			Prompt:     a.estIn,
			Completion: pricing.EstimateOutputBytes(a.outputBytes, a.charsPerToken),
			Estimated:  true,
		}
		ui.Total = ui.Prompt + ui.Completion
	}

	stop := "end_turn"
	if a.finishReason != "" {
		stop = anthropicStopReason(a.finishReason)
	}
	if a.hasToolUse {
		stop = "tool_use"
	}

	usage := anthropicUsage(ui)
	a.event("message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": stop, "stop_sequence": nil},
		"usage": usage,
	})
	a.event("message_stop", map[string]any{"type": "message_stop"})
	return ui
}

// ============================ 流式转发主循环 ============================

func (s *Server) pipeAnthropicStream(w http.ResponseWriter, r *http.Request, t *ctxTracker, resp *http.Response) {
	flusher, _ := w.(http.Flusher)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(resp.StatusCode)
	if flusher != nil {
		flusher.Flush()
	}
	t.statusCode = resp.StatusCode

	tracker := NewStreamUsageTracker(endpointChat)
	tw := newAnthropicStreamWriter(w, flusher, t.requestedModel, t.reqID, t.estPrompt, s.cfg.Relay.EstimateCharsPerToken)
	reader := bufio.NewReaderSize(resp.Body, 32*1024)
	firstByte := true

	for {
		line, rerr := readLineLimited(reader, s.cfg.Relay.StreamLineMaxBytes)
		if errors.Is(rerr, errLineTooLong) {
			// 超长行不喂给翻译器（避免把残缺 JSON 翻给客户端）
			t.errorCode = "upstream_line_too_long"
			t.errorMessage = "上游返回的单行数据超过上限"
			break
		}
		if len(line) > 0 {
			if firstByte {
				t.ttftMs = int(time.Since(t.start).Milliseconds())
				firstByte = false
			}
			tracker.FeedLine(line)
			if !t.checkpoint(tracker) {
				t.usage = t.savedUsage
				return
			}
			tw.FeedLine(line)
			if errors.Is(tw.err, errToolDataLimit) {
				t.errorCode = "upstream_tool_too_large"
				t.errorMessage = tw.err.Error()
				break
			}
			if tw.err != nil {
				t.errorCode = "client_disconnected"
				t.errorMessage = "客户端提前断开连接"
				break
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			if r.Context().Err() != nil {
				t.errorCode = "client_disconnected"
				t.errorMessage = "客户端提前断开连接"
			} else {
				t.errorCode = "upstream_stream_error"
				t.errorMessage = rerr.Error()
			}
			break
		}
	}
	t.usage = tracker.Result(t.estPrompt, s.cfg.Relay.EstimateCharsPerToken)
	if t.errorCode != "" {
		return
	}
	tw.usage = t.usage
	tw.usageFound = true
	tw.Finish()
	if tw.err != nil {
		t.errorCode = "client_disconnected"
		t.errorMessage = "客户端提前断开连接"
	}
}
