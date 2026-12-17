package relay

import (
	"bytes"
	"encoding/json"
	"strings"

	"modles/internal/pricing"
)

// UsageInfo 一次请求的 token 计量结果。
type UsageInfo struct {
	Prompt     int64
	Completion int64
	Total      int64
	Cached     int64 // prompt 中命中缓存的部分
	CacheWrite int64 // 写入缓存的部分
	Reasoning  int64 // 思维链 token
	Found      bool  // 上游是否明确返回了 usage
	Estimated  bool  // 是否为本地估算
}

func (u *UsageInfo) toPricing() pricing.Usage {
	return pricing.Usage{Prompt: u.Prompt, Completion: u.Completion, Cached: u.Cached, CacheWrite: u.CacheWrite}
}

func numFromMap(m map[string]any, keys ...string) (int64, bool) {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case float64:
			return int64(t), true
		case int64:
			return t, true
		case json.Number:
			if n, err := t.Int64(); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

func subMap(m map[string]any, keys ...string) map[string]any {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if sm, ok := v.(map[string]any); ok {
				return sm
			}
		}
	}
	return nil
}

// parseUsageMap 解析 OpenAI 风格 usage 对象（兼容多种兼容层字段）。
func parseUsageMap(u map[string]any) (UsageInfo, bool) {
	if len(u) == 0 {
		return UsageInfo{}, false
	}
	var ui UsageInfo
	prompt, okP := numFromMap(u, "prompt_tokens", "input_tokens")
	completion, okC := numFromMap(u, "completion_tokens", "output_tokens")
	total, okT := numFromMap(u, "total_tokens")
	if !okP && !okC && !okT {
		return UsageInfo{}, false
	}
	ui.Prompt, ui.Completion, ui.Total = prompt, completion, total
	if ui.Total == 0 {
		ui.Total = ui.Prompt + ui.Completion
	}

	if d := subMap(u, "prompt_tokens_details", "input_tokens_details"); d != nil {
		if v, ok := numFromMap(d, "cached_tokens"); ok {
			ui.Cached = v
		}
		if v, ok := numFromMap(d, "cache_write_tokens", "cache_creation_tokens", "cache_creation_input_tokens"); ok {
			ui.CacheWrite = v
		}
	}
	// DeepSeek 等兼容层：prompt_cache_hit_tokens / prompt_cache_miss_tokens
	if ui.Cached == 0 {
		if v, ok := numFromMap(u, "prompt_cache_hit_tokens", "cache_read_input_tokens"); ok {
			ui.Cached = v
		}
	}
	if ui.CacheWrite == 0 {
		if v, ok := numFromMap(u, "cache_creation_input_tokens", "cache_creation_tokens"); ok {
			ui.CacheWrite = v
		}
	}
	if d := subMap(u, "completion_tokens_details", "output_tokens_details"); d != nil {
		if v, ok := numFromMap(d, "reasoning_tokens"); ok {
			ui.Reasoning = v
		}
	}
	ui.Found = true
	return ui, true
}

// ExtractUsageFromJSON 从完整响应体里提取 usage（非流式）。
func ExtractUsageFromJSON(body []byte) (UsageInfo, bool) {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return UsageInfo{}, false
	}
	if u, ok := m["usage"].(map[string]any); ok {
		if ui, ok := parseUsageMap(u); ok {
			return ui, true
		}
	}
	return UsageInfo{}, false
}

// StreamUsageTracker 逐行喂 SSE，边转发边抓 usage，并在拿不到 usage 时兜底估算。
type StreamUsageTracker struct {
	endpoint    string
	usage       UsageInfo
	found       bool
	outputBytes int
	dataSeen    int
}

func NewStreamUsageTracker(endpoint string) *StreamUsageTracker {
	return &StreamUsageTracker{endpoint: endpoint}
}

// FeedLine 喂入一行 SSE（可带 \r\n 结尾）。
func (t *StreamUsageTracker) FeedLine(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return
	}
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return
	}
	payload := bytes.TrimSpace(trimmed[len("data:"):])
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return
	}
	t.dataSeen++
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return
	}

	// 1) usage（chat/completions/completions 风格：顶层 usage）
	if u, ok := m["usage"].(map[string]any); ok {
		if ui, ok := parseUsageMap(u); ok && ui.Prompt+ui.Completion > 0 {
			t.usage = ui
			t.found = true
		}
	}

	// 2) Responses API 事件
	if typ, _ := m["type"].(string); typ != "" {
		switch typ {
		case "response.completed", "response.incomplete", "response.failed":
			if resp, ok := m["response"].(map[string]any); ok {
				if u, ok := resp["usage"].(map[string]any); ok {
					if ui, ok := parseUsageMap(u); ok {
						t.usage = ui
						t.found = true
					}
				}
			}
		case "response.output_item.added":
			if item, ok := m["item"].(map[string]any); ok && item["type"] == "function_call" {
				name, _ := item["name"].(string)
				t.outputBytes += len(name)
			}
		case "response.output_text.delta", "response.function_call_arguments.delta":
			if d, ok := m["delta"].(string); ok {
				t.outputBytes += len(d)
			}
		}
	}

	// 3) 累积输出文本，用于兜底估算
	if choices, ok := m["choices"].([]any); ok && len(choices) > 0 {
		for _, choice := range choices {
			c0, _ := choice.(map[string]any)
			if delta, ok := c0["delta"].(map[string]any); ok {
				calls, _ := delta["tool_calls"].([]any)
				for _, call := range calls {
					tc, _ := call.(map[string]any)
					fn, _ := tc["function"].(map[string]any)
					for _, key := range []string{"name", "arguments"} {
						v, _ := fn[key].(string)
						t.outputBytes += len(v)
					}
				}
				if content, ok := delta["content"].(string); ok {
					t.outputBytes += len(content)
				}
				if rc, ok := delta["reasoning_content"].(string); ok {
					t.outputBytes += len(rc)
				}
			}
			if txt, ok := c0["text"].(string); ok {
				t.outputBytes += len(txt)
			}
		}
	}
}

// Result 返回最终计量结果；若上游没给 usage 则按累积文本估算并标记 Estimated。
// promptEst 为请求体估算出的 prompt tokens，兜底时一并计入，避免只算输出不算输入。
func (t *StreamUsageTracker) Result(promptEst int64, charsPerToken int) UsageInfo {
	if t.found {
		ui := t.usage
		if ui.Completion == 0 && t.outputBytes > 0 {
			ui.Completion = pricing.EstimateOutputBytes(t.outputBytes, charsPerToken)
			ui.Total = ui.Prompt + ui.Completion
			ui.Estimated = true
		}
		return ui
	}
	ui := UsageInfo{
		Prompt:     promptEst,
		Completion: pricing.EstimateOutputBytes(t.outputBytes, charsPerToken),
		Estimated:  true,
	}
	ui.Total = ui.Prompt + ui.Completion
	return ui
}

// ExtractResponseText 从上游响应 JSON 中提取模型输出文本，用于无 usage 时的兜底估算。
// 支持 chat.completions / completions / responses / embeddings 几种常见结构。
func ExtractResponseText(body []byte) string {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return string(body)
	}
	var sb strings.Builder
	if choices, ok := m["choices"].([]any); ok {
		for _, c := range choices {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			if msg, ok := cm["message"].(map[string]any); ok {
				if s, ok := msg["content"].(string); ok {
					sb.WriteString(s)
				}
				// 兼容 content 为分段数组的兼容层
				if parts, ok := msg["content"].([]any); ok {
					for _, p := range parts {
						pm, ok := p.(map[string]any)
						if !ok {
							continue
						}
						if s, ok := pm["text"].(string); ok {
							sb.WriteString(s)
						}
					}
				}
				if s, ok := msg["reasoning_content"].(string); ok {
					sb.WriteString(s)
				}
				if tcs, ok := msg["tool_calls"].([]any); ok {
					for _, tc := range tcs {
						tcm, ok := tc.(map[string]any)
						if !ok {
							continue
						}
						if fn, ok := tcm["function"].(map[string]any); ok {
							if s, ok := fn["arguments"].(string); ok {
								sb.WriteString(s)
							}
						}
					}
				}
			}
			if s, ok := cm["text"].(string); ok {
				sb.WriteString(s)
			}
		}
	}
	// Responses API: output[].content[].text
	if out, ok := m["output"].([]any); ok {
		for _, o := range out {
			om, ok := o.(map[string]any)
			if !ok {
				continue
			}
			if content, ok := om["content"].([]any); ok {
				for _, cc := range content {
					ccm, ok := cc.(map[string]any)
					if !ok {
						continue
					}
					if s, ok := ccm["text"].(string); ok {
						sb.WriteString(s)
					}
				}
			}
		}
	}
	return sb.String()
}
