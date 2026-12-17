package relay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"modles/internal/domain"
)

// ============================ 上游 Anthropic 站点适配 ============================
//
// 下游无论用 OpenAI 协议还是 Anthropic 协议接入，网关内部统一按 OpenAI 形状处理；
// 当候选上游站点的 protocol = anthropic 时，在这里做双向转换：
//
//   下游请求(OpenAI 形状) --openAIToAnthropicRequest--> 上游 /v1/messages
//   上游响应(Anthropic)  --anthropicToOpenAIResponse--> OpenAI chat.completion
//   上游 SSE(Anthropic)  --anthropicStreamToOpenAI--> OpenAI chat.completion.chunk 流
//
// 这样计费/日志/预算/下游协议翻译等所有下游环节无需关心上游说的是哪种协议。

const (
	anthropicAPIVersion       = "2023-06-01"
	anthropicDefaultMaxTokens = 4096
)

func isAnthropicUpstream(protocol string) bool {
	return protocol == domain.ProtocolAnthropic
}

// anthropicUpstreamSupportsEndpoint 判断某端点能否走 Anthropic 上游。
// Anthropic 只有 /v1/messages，因此只有 chat 类端点可转换；responses / completions / embeddings 不支持。
func anthropicUpstreamSupportsEndpoint(endpoint string) bool {
	return endpoint == endpointChat || endpoint == endpointMessages
}

func numFromAny(v any) int64 {
	switch t := v.(type) {
	case float64:
		return int64(t)
	case int64:
		return t
	case int:
		return int64(t)
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return n
		}
	}
	return 0
}

// 上游路径：Anthropic 站点只有一个端点。
func upstreamPathFor(protocol, endpoint string) string {
	if isAnthropicUpstream(protocol) {
		return "/messages"
	}
	return upstreamPath(endpoint)
}

// ============================ 请求：OpenAI → Anthropic ============================

// openAIToAnthropicRequest 把 OpenAI chat/completions 请求体转换成 Anthropic /v1/messages 请求体。
func openAIToAnthropicRequest(in map[string]any, upstreamModel string) (map[string]any, error) {
	out := map[string]any{"model": upstreamModel}

	// max_tokens 在 Anthropic 是必填项
	maxOut := int64(0)
	for _, k := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if v, ok := in[k]; ok && v != nil {
			if n := numFromAny(v); n > 0 {
				maxOut = n
				break
			}
		}
	}
	if maxOut <= 0 {
		maxOut = anthropicDefaultMaxTokens
	}
	out["max_tokens"] = maxOut

	for _, k := range []string{"temperature", "top_p"} {
		if v, ok := in[k]; ok && v != nil {
			out[k] = v
		}
	}
	switch stop := in["stop"].(type) {
	case string:
		if stop != "" {
			out["stop_sequences"] = []any{stop}
		}
	case []any:
		if len(stop) > 0 {
			out["stop_sequences"] = stop
		}
	}
	if v, ok := in["stream"].(bool); ok {
		out["stream"] = v
	}
	if u, ok := in["user"].(string); ok && u != "" {
		out["metadata"] = map[string]any{"user_id": u}
	}

	// ---- messages ----
	var systemParts []string
	msgs := make([]any, 0, 8)
	// 连续多条 role=tool 需合并进同一条 user 消息（Anthropic 要求 tool_result 都在 user 轮里），
	// 用下标记录上一条是否为待合并的 tool_result 容器。
	toolResultIdx := -1
	rawMsgs, _ := in["messages"].([]any)
	for _, rm := range rawMsgs {
		mm, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		switch role {
		case "system", "developer":
			if s := openAIContentText(mm["content"]); s != "" {
				systemParts = append(systemParts, s)
			}
		case "tool":
			id, _ := mm["tool_call_id"].(string)
			block := map[string]any{
				"type": "tool_result", "tool_use_id": id,
				"content": openAIContentText(mm["content"]),
			}
			if toolResultIdx >= 0 && toolResultIdx == len(msgs)-1 {
				prev, _ := msgs[toolResultIdx].(map[string]any)
				if prev != nil {
					if blocks, ok := prev["content"].([]any); ok {
						prev["content"] = append(blocks, block)
						continue
					}
				}
			}
			msgs = append(msgs, map[string]any{"role": "user", "content": []any{block}})
			toolResultIdx = len(msgs) - 1
		case "assistant":
			toolResultIdx = -1
			blocks := []any{}
			if s := openAIContentText(mm["content"]); s != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": s})
			}
			if tcs, ok := mm["tool_calls"].([]any); ok {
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
						if err := json.Unmarshal([]byte(args), &input); err != nil {
							input = map[string]any{}
						}
					}
					blocks = append(blocks, map[string]any{
						"type": "tool_use", "id": id, "name": name, "input": input,
					})
				}
			}
			if len(blocks) == 0 {
				continue // Anthropic 不接受空 content
			}
			msgs = append(msgs, map[string]any{"role": "assistant", "content": blocks})
		default: // user
			toolResultIdx = -1
			blocks := openAIContentToAnthropicBlocks(mm["content"])
			if len(blocks) == 0 {
				continue
			}
			if len(msgs) > 0 {
				prev := msgs[len(msgs)-1].(map[string]any)
				if prev["role"] == "user" {
					prev["content"] = append(prev["content"].([]any), blocks...)
					continue
				}
			}
			msgs = append(msgs, map[string]any{"role": "user", "content": blocks})
		}
	}
	if len(systemParts) > 0 {
		out["system"] = strings.Join(systemParts, "\n\n")
	}
	out["messages"] = msgs

	// ---- tools ----
	if tools, ok := in["tools"].([]any); ok && len(tools) > 0 {
		anthTools := make([]any, 0, len(tools))
		for _, t := range tools {
			tm, ok := t.(map[string]any)
			if !ok {
				continue
			}
			fn, _ := tm["function"].(map[string]any)
			name, _ := fn["name"].(string)
			if name == "" {
				continue
			}
			at := map[string]any{"name": name}
			if d, ok := fn["description"].(string); ok && d != "" {
				at["description"] = d
			}
			if p, ok := fn["parameters"]; ok && p != nil {
				at["input_schema"] = p
			} else {
				at["input_schema"] = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			anthTools = append(anthTools, at)
		}
		switch tc := in["tool_choice"].(type) {
		case string:
			switch tc {
			case "auto":
				out["tool_choice"] = map[string]any{"type": "auto"}
			case "required":
				out["tool_choice"] = map[string]any{"type": "any"}
			case "none":
				anthTools = nil // Anthropic 没有 none，直接不下发 tools
			}
		case map[string]any:
			if fn, ok := tc["function"].(map[string]any); ok {
				if name, ok := fn["name"].(string); ok && name != "" {
					out["tool_choice"] = map[string]any{"type": "tool", "name": name}
				}
			}
		}
		if len(anthTools) > 0 {
			out["tools"] = anthTools
		}
	}
	// response_format / seed / n / logprobs 等在 Anthropic 无对应，丢弃
	return out, nil
}

// openAIContentText 提取 OpenAI content（字符串或分段数组）里的纯文本。
func openAIContentText(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case []any:
		var sb strings.Builder
		for _, p := range c {
			pm, ok := p.(map[string]any)
			if !ok {
				continue
			}
			if s, ok := pm["text"].(string); ok {
				sb.WriteString(s)
			}
		}
		return sb.String()
	}
	return ""
}

// openAIContentToAnthropicBlocks 把 OpenAI 的 content 转成 Anthropic 内容块数组。
func openAIContentToAnthropicBlocks(v any) []any {
	switch c := v.(type) {
	case string:
		if c == "" {
			return nil
		}
		return []any{map[string]any{"type": "text", "text": c}}
	case []any:
		out := make([]any, 0, len(c))
		for _, p := range c {
			pm, ok := p.(map[string]any)
			if !ok {
				continue
			}
			switch pm["type"] {
			case "text":
				if s, ok := pm["text"].(string); ok && s != "" {
					out = append(out, map[string]any{"type": "text", "text": s})
				}
			case "image_url":
				iu, _ := pm["image_url"].(map[string]any)
				url, _ := iu["url"].(string)
				if blk := openAIImageToAnthropic(url); blk != nil {
					out = append(out, blk)
				}
			}
		}
		return out
	}
	return nil
}

func openAIImageToAnthropic(url string) map[string]any {
	if url == "" {
		return nil
	}
	if strings.HasPrefix(url, "data:") {
		// data:image/png;base64,xxxx
		rest := strings.TrimPrefix(url, "data:")
		meta, data, ok := strings.Cut(rest, ",")
		if !ok {
			return nil
		}
		mt, _, _ := strings.Cut(meta, ";")
		if mt == "" {
			mt = "image/png"
		}
		return map[string]any{
			"type":   "image",
			"source": map[string]any{"type": "base64", "media_type": mt, "data": data},
		}
	}
	return map[string]any{
		"type":   "image",
		"source": map[string]any{"type": "url", "url": url},
	}
}

// ============================ 响应：非流式 Anthropic → OpenAI ============================

// anthropicResponse 用于解析 Anthropic 非流式响应。
type anthropicResponse struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Role       string `json:"role"`
	Model      string `json:"model"`
	StopReason string `json:"stop_reason"`
	Content    []struct {
		Type     string          `json:"type"`
		Text     string          `json:"text"`
		Thinking string          `json:"thinking"`
		ID       string          `json:"id"`
		Name     string          `json:"name"`
		Input    json.RawMessage `json:"input"`
	} `json:"content"`
	Usage struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

func openAIFinishReason(anthropicStop string) string {
	switch anthropicStop {
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	default:
		return "stop"
	}
}

func openAIChatID(anthropicID string) string {
	if anthropicID == "" {
		return fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano())
	}
	return "chatcmpl-" + strings.TrimPrefix(anthropicID, "msg_")
}

// anthropicToOpenAIResponse 把 Anthropic message 响应转换成 OpenAI chat.completion。
func anthropicToOpenAIResponse(body []byte, model string) ([]byte, error) {
	var ar anthropicResponse
	if err := json.Unmarshal(body, &ar); err != nil {
		return nil, fmt.Errorf("解析 Anthropic 响应失败: %w", err)
	}

	var text, thinking strings.Builder
	toolCalls := []any{}
	for i, blk := range ar.Content {
		switch blk.Type {
		case "text":
			text.WriteString(blk.Text)
		case "thinking":
			thinking.WriteString(blk.Thinking)
		case "tool_use":
			args := "{}"
			if len(blk.Input) > 0 && string(blk.Input) != "null" {
				args = string(blk.Input)
			}
			id := blk.ID
			if id == "" {
				id = fmt.Sprintf("call_%d", i)
			}
			toolCalls = append(toolCalls, map[string]any{
				"id": id, "type": "function",
				"function": map[string]any{"name": blk.Name, "arguments": args},
			})
		}
	}

	msg := map[string]any{"role": "assistant", "content": text.String()}
	if text.Len() == 0 {
		msg["content"] = nil
	}
	if thinking.Len() > 0 {
		msg["reasoning_content"] = thinking.String()
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
	}
	finish := openAIFinishReason(ar.StopReason)
	if len(toolCalls) > 0 {
		finish = "tool_calls"
	}

	// Anthropic 的 input_tokens 不含缓存部分；OpenAI 的 prompt_tokens 含 → 相加
	prompt := ar.Usage.InputTokens + ar.Usage.CacheReadInputTokens + ar.Usage.CacheCreationInputTokens
	usage := map[string]any{
		"prompt_tokens":     prompt,
		"completion_tokens": ar.Usage.OutputTokens,
		"total_tokens":      prompt + ar.Usage.OutputTokens,
	}
	if ar.Usage.CacheReadInputTokens > 0 || ar.Usage.CacheCreationInputTokens > 0 {
		details := map[string]any{}
		if ar.Usage.CacheReadInputTokens > 0 {
			details["cached_tokens"] = ar.Usage.CacheReadInputTokens
		}
		if ar.Usage.CacheCreationInputTokens > 0 {
			details["cache_write_tokens"] = ar.Usage.CacheCreationInputTokens
		}
		usage["prompt_tokens_details"] = details
	}

	out := map[string]any{
		"id":      openAIChatID(ar.ID),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       msg,
			"finish_reason": finish,
		}},
		"usage": usage,
	}
	return json.Marshal(out)
}

// ============================ 流式：Anthropic events → OpenAI chunks ============================

// anthropicUpstreamTranslator 把上游 Anthropic 事件流实时翻译成 OpenAI chunk 流。
type anthropicUpstreamTranslator struct {
	w       io.Writer
	id      string
	model   string
	created int64

	toolIdx    map[int]int // Anthropic content block index → OpenAI tool_calls index
	nextTool   int
	prompt     int64 // 含缓存命中/写入的总输入
	completion int64
	cached     int64
	cacheWrite int64

	sawDelta     bool
	finishReason string
	done         bool
}

func newAnthropicUpstreamTranslator(w io.Writer, model string) *anthropicUpstreamTranslator {
	return &anthropicUpstreamTranslator{
		w: w, id: openAIChatID(""), model: model, created: time.Now().Unix(),
		toolIdx: map[int]int{},
	}
}

// emit 写出一个 OpenAI chat.completion.chunk（SSE data 行）。
func (t *anthropicUpstreamTranslator) emit(delta map[string]any, finishReason any, usage map[string]any) error {
	if delta == nil {
		delta = map[string]any{}
	}
	chunk := map[string]any{
		"id":      t.id,
		"object":  "chat.completion.chunk",
		"created": t.created,
		"model":   t.model,
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         delta,
			"finish_reason": finishReason,
		}},
	}
	if usage != nil {
		chunk["usage"] = usage
	}
	b, err := json.Marshal(chunk)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(t.w, "data: %s\n\n", b); err != nil {
		return err
	}
	return nil
}

func (t *anthropicUpstreamTranslator) finalUsage() map[string]any {
	usage := map[string]any{
		"prompt_tokens":     t.prompt,
		"completion_tokens": t.completion,
		"total_tokens":      t.prompt + t.completion,
	}
	if t.cached > 0 || t.cacheWrite > 0 {
		details := map[string]any{}
		if t.cached > 0 {
			details["cached_tokens"] = t.cached
		}
		if t.cacheWrite > 0 {
			details["cache_write_tokens"] = t.cacheWrite
		}
		usage["prompt_tokens_details"] = details
	}
	return usage
}

// FeedLine 喂入上游 SSE 一行，翻译后写出 OpenAI chunk。
func (t *anthropicUpstreamTranslator) FeedLine(line []byte) error {
	if t.done {
		return nil
	}
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || !bytes.HasPrefix(trimmed, []byte("data:")) {
		return nil
	}
	payload := bytes.TrimSpace(trimmed[len("data:"):])
	if len(payload) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return nil
	}
	typ, _ := m["type"].(string)

	switch typ {
	case "message_start":
		msg, _ := m["message"].(map[string]any)
		if msg == nil {
			msg = map[string]any{}
		}
		if id, ok := msg["id"].(string); ok && id != "" {
			t.id = openAIChatID(id)
		}
		if u, ok := msg["usage"].(map[string]any); ok {
			// Anthropic: 总输入 = input_tokens + cache_read + cache_creation
			in := numFromAny(u["input_tokens"])
			t.cached = numFromAny(u["cache_read_input_tokens"])
			t.cacheWrite = numFromAny(u["cache_creation_input_tokens"])
			t.prompt = in + t.cached + t.cacheWrite
			if out := numFromAny(u["output_tokens"]); out > 0 {
				t.completion = out
			}
		}
		return t.emit(map[string]any{"role": "assistant", "content": ""}, nil, nil)

	case "content_block_start":
		cb, _ := m["content_block"].(map[string]any)
		if cb == nil {
			return nil
		}
		if cb["type"] == "tool_use" {
			blockIdx := int(numFromAny(m["index"]))
			toolIdx := t.nextTool
			t.nextTool++
			t.toolIdx[blockIdx] = toolIdx
			id, _ := cb["id"].(string)
			name, _ := cb["name"].(string)
			return t.emit(map[string]any{
				"tool_calls": []any{map[string]any{
					"index": toolIdx, "id": id, "type": "function",
					"function": map[string]any{"name": name, "arguments": ""},
				}},
			}, nil, nil)
		}
		return nil

	case "content_block_delta":
		d, _ := m["delta"].(map[string]any)
		if d == nil {
			return nil
		}
		switch d["type"] {
		case "text_delta":
			if s, ok := d["text"].(string); ok && s != "" {
				return t.emit(map[string]any{"content": s}, nil, nil)
			}
		case "thinking_delta":
			if s, ok := d["thinking"].(string); ok && s != "" {
				return t.emit(map[string]any{"reasoning_content": s}, nil, nil)
			}
		case "input_json_delta":
			partial, _ := d["partial_json"].(string)
			if partial == "" {
				return nil
			}
			blockIdx := int(numFromAny(m["index"]))
			toolIdx, ok := t.toolIdx[blockIdx]
			if !ok {
				return nil
			}
			return t.emit(map[string]any{
				"tool_calls": []any{map[string]any{
					"index":    toolIdx,
					"function": map[string]any{"arguments": partial},
				}},
			}, nil, nil)
		}
		return nil

	case "message_delta":
		t.sawDelta = true
		if d, ok := m["delta"].(map[string]any); ok {
			if sr, ok := d["stop_reason"].(string); ok && sr != "" {
				t.finishReason = openAIFinishReason(sr)
			}
		}
		if u, ok := m["usage"].(map[string]any); ok {
			if out := numFromAny(u["output_tokens"]); out > 0 {
				t.completion = out
			}
			if in := numFromAny(u["input_tokens"]); in > 0 && t.prompt == 0 {
				t.prompt = in
			}
		}
		return nil

	case "message_stop":
		return t.Finish()

	case "error":
		return errors.New("upstream stream error")
	}
	return nil
}

// Finish 写出收尾 chunk（finish_reason + usage）并结束流。
func (t *anthropicUpstreamTranslator) Finish() error {
	if t.done {
		return nil
	}
	if !t.sawDelta {
		return io.ErrUnexpectedEOF
	}
	t.done = true
	finish := t.finishReason
	if finish == "" {
		finish = "stop"
	}
	if err := t.emit(map[string]any{}, finish, t.finalUsage()); err != nil {
		return err
	}
	_, err := io.WriteString(t.w, "data: [DONE]\n\n")
	return err
}

// anthropicStreamToOpenAI 把上游 Anthropic SSE 流转成 OpenAI chunk 流（io.Pipe 后台翻译）。
// 返回的 ReadCloser 被关闭时，会同时关闭上游 body（取消上游请求）。
func anthropicStreamToOpenAI(src io.ReadCloser, model string, maxLine int) io.ReadCloser {
	pr, pw := io.Pipe()
	var closeOnce sync.Once
	closeSrc := func() { closeOnce.Do(func() { _ = src.Close() }) }

	go func() {
		defer func() {
			closeSrc()
			_ = pw.Close()
		}()
		tr := newAnthropicUpstreamTranslator(pw, model)
		reader := bufio.NewReaderSize(src, 32*1024)
		for {
			line, err := readLineLimited(reader, maxLine)
			if errors.Is(err, errLineTooLong) {
				_ = pw.CloseWithError(err)
				return
			}
			if len(line) > 0 {
				if werr := tr.FeedLine(line); werr != nil {
					_ = pw.CloseWithError(werr)
					return
				}
			}
			if tr.done {
				return
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					err = tr.Finish()
				}
				_ = pw.CloseWithError(err)
				return
			}
		}
	}()
	return &pipeReadCloser{ReadCloser: pr, closeSrc: closeSrc}
}

type pipeReadCloser struct {
	io.ReadCloser
	closeSrc func()
}

func (p *pipeReadCloser) Close() error {
	err := p.ReadCloser.Close()
	p.closeSrc()
	return err
}
