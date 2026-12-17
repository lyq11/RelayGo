package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"modles/internal/domain"
)

// postAnthropic 用 Anthropic 客户端习惯的 x-api-key 头发起请求。
func (e *testEnv) postAnthropic(path string, body any) (*http.Response, []byte) {
	e.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		e.t.Fatalf("序列化请求失败: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, e.httpServer.URL+path, bytes.NewReader(b))
	if err != nil {
		e.t.Fatalf("构造请求失败: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", e.keySecret)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

type sseEvent struct {
	Event string
	Data  map[string]any
}

// parseSSE 把 Anthropic 事件流解析成事件列表。
func parseSSE(t *testing.T, raw string) []sseEvent {
	t.Helper()
	var out []sseEvent
	for _, block := range strings.Split(raw, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		ev := sseEvent{}
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, "event:"):
				ev.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				if err := json.Unmarshal([]byte(payload), &ev.Data); err != nil {
					t.Fatalf("事件 data 不是合法 JSON: %s", payload)
				}
			}
		}
		if ev.Event == "" || ev.Data == nil {
			t.Fatalf("事件块格式不完整: %q", block)
		}
		out = append(out, ev)
	}
	return out
}

func eventsOf(evs []sseEvent, name string) []sseEvent {
	var out []sseEvent
	for _, e := range evs {
		if e.Event == name {
			out = append(out, e)
		}
	}
	return out
}

func eventNames(evs []sseEvent) []string {
	out := make([]string, 0, len(evs))
	for _, e := range evs {
		out = append(out, e.Event)
	}
	return out
}

func jsonNum(m map[string]any, key string) float64 {
	if v, ok := m[key].(float64); ok {
		return v
	}
	return -1
}

// ============================ 非流式 ============================

func TestMessagesNonStream(t *testing.T) {
	e := newTestEnv(t)

	resp, raw := e.postAnthropic("/v1/messages", map[string]any{
		"model":      "my-gpt-4o",
		"max_tokens": 64,
		"messages":   []any{map[string]any{"role": "user", "content": "hello"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}

	var msg map[string]any
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if msg["type"] != "message" || msg["role"] != "assistant" {
		t.Fatalf("响应结构不符合 Anthropic message: %s", raw)
	}
	if msg["model"] != "my-gpt-4o" {
		t.Fatalf("响应 model 应为对外模型名 my-gpt-4o，实际 %v", msg["model"])
	}
	content, _ := msg["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("content 不应为空: %s", raw)
	}
	first, _ := content[0].(map[string]any)
	if first["type"] != "text" || first["text"] != "Hello world" {
		t.Fatalf("文本块不正确: %v", first)
	}
	if msg["stop_reason"] != "end_turn" {
		t.Fatalf("stop_reason 应为 end_turn，实际 %v", msg["stop_reason"])
	}
	usage, _ := msg["usage"].(map[string]any)
	// Anthropic 口径：input_tokens 不含缓存部分 → 100 - 40 = 60
	if jsonNum(usage, "input_tokens") != 60 || jsonNum(usage, "output_tokens") != 20 {
		t.Fatalf("usage 映射不正确: %v", usage)
	}
	if jsonNum(usage, "cache_read_input_tokens") != 40 {
		t.Fatalf("缓存命中应映射为 cache_read_input_tokens: %v", usage)
	}

	// 上游收到的是真实模型名
	e.up.mu.Lock()
	gotModel := e.up.lastModel
	e.up.mu.Unlock()
	if gotModel != e.upstreamName {
		t.Fatalf("上游收到的 model 应为 %s，实际 %s", e.upstreamName, gotModel)
	}

	// 计量落库：与 OpenAI 接入完全一致（prompt 100 / completion 20 / cached 40）
	logs := e.waitLogs(1)
	l := logs[0]
	if l.Endpoint != "messages" {
		t.Fatalf("endpoint 应记录为 messages，实际 %s", l.Endpoint)
	}
	if l.PromptTokens != 100 || l.CompletionTokens != 20 || l.CachedTokens != 40 {
		t.Fatalf("usage 记录不正确: %+v", l)
	}
	want := expectedCost(100, 20, 40)
	if l.CostMicro != want || l.ChargedMicro != want {
		t.Fatalf("成本/扣费应为 %d，实际 cost=%d charged=%d", want, l.CostMicro, l.ChargedMicro)
	}
	if l.StatusCode != 200 || l.ErrorCode != "" {
		t.Fatalf("日志状态不正确: %+v", l)
	}
}

// ============================ 流式 ============================

func TestMessagesStream(t *testing.T) {
	e := newTestEnv(t)

	resp, raw := e.postAnthropic("/v1/messages", map[string]any{
		"model":      "my-gpt-4o",
		"max_tokens": 64,
		"stream":     true,
		"messages":   []any{map[string]any{"role": "user", "content": "hello"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("流式响应 Content-Type 应为 text/event-stream，实际 %s", ct)
	}

	evs := parseSSE(t, string(raw))
	names := eventNames(evs)
	if len(evs) == 0 || names[0] != "message_start" {
		t.Fatalf("第一个事件必须是 message_start，实际 %v", names)
	}
	if names[len(names)-1] != "message_stop" {
		t.Fatalf("最后一个事件必须是 message_stop，实际 %v", names)
	}
	if len(eventsOf(evs, "message_delta")) != 1 {
		t.Fatalf("应恰好有一个 message_delta，实际 %v", names)
	}

	// 拼接文本增量
	var text strings.Builder
	for _, ev := range eventsOf(evs, "content_block_delta") {
		d, _ := ev.Data["delta"].(map[string]any)
		if d["type"] == "text_delta" {
			s, _ := d["text"].(string)
			text.WriteString(s)
		}
	}
	if text.String() != "Hello world" {
		t.Fatalf("文本增量应拼接为 Hello world，实际 %q", text.String())
	}

	// message_start 里是估算的输入
	start := eventsOf(evs, "message_start")[0]
	msg, _ := start.Data["message"].(map[string]any)
	if msg["model"] != "my-gpt-4o" || msg["role"] != "assistant" {
		t.Fatalf("message_start 的 message 不正确: %v", msg)
	}
	if id, _ := msg["id"].(string); !strings.HasPrefix(id, "msg_") {
		t.Fatalf("message.id 应以 msg_ 开头，实际 %v", msg["id"])
	}

	// 至少有一次 content_block_start / content_block_stop 配对
	starts := eventsOf(evs, "content_block_start")
	stops := eventsOf(evs, "content_block_stop")
	if len(starts) == 0 || len(starts) != len(stops) {
		t.Fatalf("content_block_start/stop 应成对出现: start=%d stop=%d (%v)", len(starts), len(stops), names)
	}

	// 最终 usage 在 message_delta 里给出真实值
	md := eventsOf(evs, "message_delta")[0]
	d, _ := md.Data["delta"].(map[string]any)
	if d["stop_reason"] != "end_turn" {
		t.Fatalf("stop_reason 应为 end_turn，实际 %v", d["stop_reason"])
	}
	u, _ := md.Data["usage"].(map[string]any)
	if jsonNum(u, "input_tokens") != 60 || jsonNum(u, "output_tokens") != 20 {
		t.Fatalf("message_delta.usage 映射不正确: %v", u)
	}
	if jsonNum(u, "cache_read_input_tokens") != 40 {
		t.Fatalf("message_delta.usage 应带缓存命中: %v", u)
	}

	logs := e.waitLogs(1)
	l := logs[0]
	if !l.Stream || l.Endpoint != "messages" {
		t.Fatalf("日志应记录为流式 messages: %+v", l)
	}
	if l.PromptTokens != 100 || l.CompletionTokens != 20 || l.CachedTokens != 40 {
		t.Fatalf("流式 usage 记录不正确: %+v", l)
	}
	if l.CostMicro != expectedCost(100, 20, 40) {
		t.Fatalf("流式成本不正确: %d", l.CostMicro)
	}
	if l.TTFTMs < 0 {
		t.Fatalf("TTFT 记录异常")
	}
}

// ============================ 工具调用 ============================

func TestMessagesToolUseNonStream(t *testing.T) {
	e := newTestEnv(t)
	e.up.mu.Lock()
	e.up.toolCall = true
	e.up.mu.Unlock()

	resp, raw := e.postAnthropic("/v1/messages", map[string]any{
		"model":      "my-gpt-4o",
		"max_tokens": 128,
		"tools": []any{map[string]any{
			"name": "get_weather", "description": "查天气",
			"input_schema": map[string]any{"type": "object"},
		}},
		"messages": []any{map[string]any{"role": "user", "content": "上海天气"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	var msg map[string]any
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if msg["stop_reason"] != "tool_use" {
		t.Fatalf("工具调用的 stop_reason 应为 tool_use，实际 %v", msg["stop_reason"])
	}
	content, _ := msg["content"].([]any)
	var toolUse map[string]any
	for _, c := range content {
		cm, _ := c.(map[string]any)
		if cm["type"] == "tool_use" {
			toolUse = cm
		}
	}
	if toolUse == nil {
		t.Fatalf("content 里应有 tool_use 块: %s", raw)
	}
	if toolUse["id"] != "call_1" || toolUse["name"] != "get_weather" {
		t.Fatalf("tool_use 字段不正确: %v", toolUse)
	}
	input, _ := toolUse["input"].(map[string]any)
	if input["city"] != "Paris" {
		t.Fatalf("tool_use.input 应解析为对象，实际 %v", toolUse["input"])
	}

	// 上游收到的 tools 已是 OpenAI 格式
	e.up.mu.Lock()
	bodyRaw := append([]byte(nil), e.up.lastBody...)
	e.up.mu.Unlock()
	var sent map[string]any
	if err := json.Unmarshal(bodyRaw, &sent); err != nil {
		t.Fatalf("上游请求体不是合法 JSON: %v", err)
	}
	tools, _ := sent["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("上游应收到 1 个 tool，实际 %v", sent["tools"])
	}
	t0, _ := tools[0].(map[string]any)
	fn, _ := t0["function"].(map[string]any)
	if t0["type"] != "function" || fn["name"] != "get_weather" {
		t.Fatalf("tools 转换不正确: %v", t0)
	}
	if _, ok := fn["parameters"]; !ok {
		t.Fatalf("input_schema 应映射为 parameters: %v", fn)
	}

	logs := e.waitLogs(1)
	if logs[0].Endpoint != "messages" || logs[0].StatusCode != 200 {
		t.Fatalf("工具调用日志不正确: %+v", logs[0])
	}
}

func TestMessagesToolUseStream(t *testing.T) {
	e := newTestEnv(t)
	e.up.mu.Lock()
	e.up.toolCall = true
	e.up.mu.Unlock()

	resp, raw := e.postAnthropic("/v1/messages", map[string]any{
		"model":      "my-gpt-4o",
		"max_tokens": 128,
		"stream":     true,
		"tools": []any{map[string]any{
			"name": "get_weather", "input_schema": map[string]any{"type": "object"},
		}},
		"messages": []any{map[string]any{"role": "user", "content": "上海天气"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	evs := parseSSE(t, string(raw))

	// 应有 tool_use 的 content_block_start
	var toolBlockIdx = -1
	var toolName string
	for _, ev := range eventsOf(evs, "content_block_start") {
		cb, _ := ev.Data["content_block"].(map[string]any)
		if cb["type"] == "tool_use" {
			toolBlockIdx = int(jsonNum(ev.Data, "index"))
			toolName, _ = cb["name"].(string)
			if id, _ := cb["id"].(string); id != "call_1" {
				t.Fatalf("tool_use 的 id 应为 call_1，实际 %v", cb["id"])
			}
		}
	}
	if toolBlockIdx < 0 || toolName != "get_weather" {
		t.Fatalf("应输出 tool_use 块: %v", eventNames(evs))
	}

	// input_json_delta 拼接起来必须是合法 JSON 且内容正确
	var args strings.Builder
	for _, ev := range eventsOf(evs, "content_block_delta") {
		if int(jsonNum(ev.Data, "index")) != toolBlockIdx {
			continue
		}
		d, _ := ev.Data["delta"].(map[string]any)
		if d["type"] == "input_json_delta" {
			s, _ := d["partial_json"].(string)
			args.WriteString(s)
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(args.String()), &parsed); err != nil {
		t.Fatalf("input_json_delta 拼接结果不是合法 JSON: %q", args.String())
	}
	if parsed["city"] != "Paris" {
		t.Fatalf("工具入参不正确: %v", parsed)
	}

	md := eventsOf(evs, "message_delta")[0]
	d, _ := md.Data["delta"].(map[string]any)
	if d["stop_reason"] != "tool_use" {
		t.Fatalf("stop_reason 应为 tool_use，实际 %v", d["stop_reason"])
	}
	if len(eventsOf(evs, "message_stop")) != 1 {
		t.Fatalf("应以 message_stop 收尾: %v", eventNames(evs))
	}

	logs := e.waitLogs(1)
	if logs[0].PromptTokens != 100 || logs[0].CompletionTokens != 20 {
		t.Fatalf("工具调用流式 usage 记录不正确: %+v", logs[0])
	}
}

// ============================ 请求转换细节 ============================

func TestMessagesRequestTranslation(t *testing.T) {
	e := newTestEnv(t)

	resp, raw := e.postAnthropic("/v1/messages", map[string]any{
		"model":          "my-gpt-4o",
		"max_tokens":     128,
		"temperature":    0.5,
		"stop_sequences": []any{"\n\nHuman:"},
		"system": []any{map[string]any{
			"type": "text", "text": "你是一个严谨的助手",
		}},
		"tools": []any{map[string]any{
			"name":         "get_weather",
			"description":  "查天气",
			"input_schema": map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}},
		}},
		"tool_choice": map[string]any{"type": "tool", "name": "get_weather"},
		"messages": []any{
			map[string]any{"role": "user", "content": "上海天气"},
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "text", "text": "我查一下"},
				map[string]any{"type": "tool_use", "id": "toolu_1", "name": "get_weather", "input": map[string]any{"city": "上海"}},
			}},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "content": "晴 25 度"},
				map[string]any{"type": "text", "text": "请总结"},
			}},
		},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}

	e.up.mu.Lock()
	bodyRaw := append([]byte(nil), e.up.lastBody...)
	e.up.mu.Unlock()

	var sent map[string]any
	if err := json.Unmarshal(bodyRaw, &sent); err != nil {
		t.Fatalf("上游请求体不是合法 JSON: %v", err)
	}
	if sent["model"] != e.upstreamName {
		t.Fatalf("model 应改写为上游真实名: %v", sent["model"])
	}
	if jsonNum(sent, "max_tokens") != 128 || jsonNum(sent, "temperature") != 0.5 {
		t.Fatalf("采样参数未透传: %v / %v", sent["max_tokens"], sent["temperature"])
	}
	if stop, _ := sent["stop"].([]any); len(stop) != 1 || stop[0] != "\n\nHuman:" {
		t.Fatalf("stop_sequences 应映射为 stop: %v", sent["stop"])
	}
	tc, _ := sent["tool_choice"].(map[string]any)
	if tc["type"] != "function" {
		t.Fatalf("tool_choice(type=tool) 应映射为 function 选择: %v", sent["tool_choice"])
	}

	msgs, _ := sent["messages"].([]any)
	if len(msgs) != 5 {
		t.Fatalf("应转换出 5 条消息（system + user + assistant + tool + user），实际 %d: %s", len(msgs), bodyRaw)
	}
	m0, _ := msgs[0].(map[string]any)
	if m0["role"] != "system" || m0["content"] != "你是一个严谨的助手" {
		t.Fatalf("system 转换不正确: %v", m0)
	}
	m1, _ := msgs[1].(map[string]any)
	if m1["role"] != "user" || m1["content"] != "上海天气" {
		t.Fatalf("普通 user 消息不正确: %v", m1)
	}
	m2, _ := msgs[2].(map[string]any)
	if m2["role"] != "assistant" || m2["content"] != "我查一下" {
		t.Fatalf("assistant 文本不正确: %v", m2)
	}
	calls, _ := m2["tool_calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("assistant 的 tool_use 应转换为 tool_calls: %v", m2)
	}
	c0, _ := calls[0].(map[string]any)
	fn, _ := c0["function"].(map[string]any)
	var args map[string]any
	if err := json.Unmarshal([]byte(fn["arguments"].(string)), &args); err != nil || args["city"] != "上海" {
		t.Fatalf("tool_calls.arguments 不正确: %v", fn)
	}
	m3, _ := msgs[3].(map[string]any)
	if m3["role"] != "tool" || m3["tool_call_id"] != "toolu_1" || m3["content"] != "晴 25 度" {
		t.Fatalf("tool_result 应转换为 role=tool 消息: %v", m3)
	}
	m4, _ := msgs[4].(map[string]any)
	if m4["role"] != "user" || m4["content"] != "请总结" {
		t.Fatalf("tool_result 之后的文本应单独成一条 user 消息: %v", m4)
	}
}

// ============================ 错误格式 ============================

func TestMessagesErrorFormat(t *testing.T) {
	e := newTestEnv(t)

	// 未知模型 → 404，且是 Anthropic 的错误结构
	resp, raw := e.postAnthropic("/v1/messages", map[string]any{
		"model":      "nope",
		"max_tokens": 8,
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 404 {
		t.Fatalf("未知模型应返回 404，实际 %d: %s", resp.StatusCode, raw)
	}
	var er map[string]any
	if err := json.Unmarshal(raw, &er); err != nil {
		t.Fatalf("错误响应不是合法 JSON: %v", err)
	}
	if er["type"] != "error" {
		t.Fatalf("Anthropic 错误响应应为 {type:error,...}: %s", raw)
	}
	eb, _ := er["error"].(map[string]any)
	if eb["type"] != "invalid_request_error" {
		t.Fatalf("404 应映射为 invalid_request_error: %v", eb)
	}

	// 预算不足 → 402
	if err := e.st.CreateBudget(t.Context(), &domain.Budget{
		Scope: domain.ScopeKey, ScopeID: e.keyID, Period: domain.PeriodTotal, LimitMicro: 100, Enabled: true,
	}); err != nil {
		t.Fatalf("创建预算失败: %v", err)
	}
	resp2, raw2 := e.postAnthropic("/v1/messages", map[string]any{
		"model":      "my-gpt-4o",
		"max_tokens": 64,
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp2.StatusCode != 402 {
		t.Fatalf("预算不足应返回 402，实际 %d: %s", resp2.StatusCode, raw2)
	}
	if !strings.Contains(string(raw2), `"type":"error"`) || !strings.Contains(string(raw2), "insufficient_quota") {
		t.Fatalf("预算不足应是 Anthropic 错误格式: %s", raw2)
	}
}
