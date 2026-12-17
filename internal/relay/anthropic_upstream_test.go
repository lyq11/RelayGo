package relay

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"modles/internal/auth"
)

// ============================ 假 Anthropic 上游 ============================

type fakeAnthropicUpstream struct {
	srv        *httptest.Server
	mu         sync.Mutex
	callCount  atomic.Int64
	lastBody   []byte
	lastAPIKey string
	lastVer    string
	lastPath   string

	inputTok     int64
	cacheReadTok int64
	cacheWrite   int64
	outputTok    int64

	toolCall   bool
	failStatus int
}

func newFakeAnthropicUpstream(t *testing.T) *fakeAnthropicUpstream {
	f := &fakeAnthropicUpstream{inputTok: 60, cacheReadTok: 40, outputTok: 25}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/messages", f.handleMessages)
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-test-1","type":"model"}]}`))
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAnthropicUpstream) record(r *http.Request) (stream bool) {
	raw, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.lastBody = raw
	f.lastAPIKey = r.Header.Get("x-api-key")
	f.lastVer = r.Header.Get("anthropic-version")
	f.lastPath = r.URL.Path
	f.mu.Unlock()
	f.callCount.Add(1)
	var body struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(raw, &body)
	return body.Stream
}

func (f *fakeAnthropicUpstream) usageJSON() string {
	return fmt.Sprintf(`{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d}`,
		f.inputTok, f.outputTok, f.cacheReadTok, f.cacheWrite)
}

func (f *fakeAnthropicUpstream) textUsageJSON() string {
	return fmt.Sprintf(`{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d}`,
		f.inputTok, f.outputTok, f.cacheReadTok)
}

func (f *fakeAnthropicUpstream) handleMessages(w http.ResponseWriter, r *http.Request) {
	stream := f.record(r)
	f.mu.Lock()
	fail := f.failStatus
	tool := f.toolCall
	f.mu.Unlock()
	if fail != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(fail)
		fmt.Fprint(w, `{"type":"error","error":{"type":"api_error","message":"fake anthropic failure"}}`)
		return
	}
	if stream {
		f.writeStream(w, tool)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if tool {
		fmt.Fprintf(w, `{"id":"msg_tc","type":"message","role":"assistant","model":"claude-test-1","content":[{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city":"Paris"}}],"stop_reason":"tool_use","stop_sequence":null,"usage":%s}`, f.usageJSON())
		return
	}
	fmt.Fprintf(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-test-1","content":[{"type":"text","text":"Hello from claude"}],"stop_reason":"end_turn","stop_sequence":null,"usage":%s}`, f.usageJSON())
}

func (f *fakeAnthropicUpstream) writeStream(w http.ResponseWriter, tool bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	send := func(event, data string) {
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		if fl != nil {
			fl.Flush()
		}
	}
	send("message_start", fmt.Sprintf(`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test-1","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":%d,"output_tokens":0,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d}}}`,
		f.inputTok, f.cacheReadTok, f.cacheWrite))
	if tool {
		send("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{}}}`)
		send("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"city\":"}}`)
		send("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"\"Paris\"}"}}`)
		send("content_block_stop", `{"type":"content_block_stop","index":0}`)
		send("message_delta", fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":%d}}`, f.outputTok))
		send("message_stop", `{"type":"message_stop"}`)
		return
	}
	send("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
	send("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}`)
	send("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" from claude"}}`)
	send("content_block_stop", `{"type":"content_block_stop","index":0}`)
	send("message_delta", fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":%d}}`, f.outputTok))
	send("message_stop", `{"type":"message_stop"}`)
}

// ============================ 测试辅助 ============================

// setSiteUpstreamKey 给站点补一个上游 key（测试里验证 x-api-key 头）。
func (e *testEnv) setSiteUpstreamKey(plain string) {
	e.t.Helper()
	s, err := e.st.GetSite(e.t.Context(), e.siteID)
	if err != nil {
		e.t.Fatalf("读取站点失败: %v", err)
	}
	enc, err := auth.Encrypt(auth.DeriveKey(e.cfg.Security.KeySecret), []byte(plain))
	if err != nil {
		e.t.Fatalf("加密失败: %v", err)
	}
	s.APIKeyEnc = enc
	s.APIKeyHint = auth.MaskKey(plain)
	if err := e.st.UpdateSite(e.t.Context(), s, true); err != nil {
		e.t.Fatalf("更新站点失败: %v", err)
	}
}

// upstreamBody 返回上游最近一次收到的请求体（解析为 map）。
func upstreamBody(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("上游请求体不是合法 JSON: %v (%s)", err, raw)
	}
	return m
}

// ============================ 上游 Anthropic：非流式 ============================

func TestAnthropicUpstreamChatNonStream(t *testing.T) {
	e, up := newAnthropicTestEnv(t)
	e.setSiteUpstreamKey("sk-ant-test-key")

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}

	// 下游拿到的是 OpenAI 形状
	var out struct {
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens        int64 `json:"prompt_tokens"`
			CompletionTokens    int64 `json:"completion_tokens"`
			TotalTokens         int64 `json:"total_tokens"`
			PromptTokensDetails struct {
				CachedTokens int64 `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if out.Object != "chat.completion" || len(out.Choices) != 1 {
		t.Fatalf("响应结构不正确: %s", raw)
	}
	if out.Choices[0].Message.Content != "Hello from claude" || out.Choices[0].FinishReason != "stop" {
		t.Fatalf("消息转换不正确: %s", raw)
	}
	// Anthropic 总输入 = input(60) + cache_read(40)，OpenAI 的 prompt_tokens 含缓存
	if out.Usage.PromptTokens != 100 || out.Usage.CompletionTokens != 25 || out.Usage.TotalTokens != 125 {
		t.Fatalf("usage 转换不正确: %+v", out.Usage)
	}
	if out.Usage.PromptTokensDetails.CachedTokens != 40 {
		t.Fatalf("cached_tokens 应为 40，实际 %d", out.Usage.PromptTokensDetails.CachedTokens)
	}

	// 上游收到的是 Anthropic 形状 + 正确的鉴权头
	up.mu.Lock()
	body := append([]byte(nil), up.lastBody...)
	apiKey, ver, path := up.lastAPIKey, up.lastVer, up.lastPath
	up.mu.Unlock()
	if path != "/v1/messages" {
		t.Fatalf("上游路径应为 /v1/messages，实际 %s", path)
	}
	if apiKey != "sk-ant-test-key" {
		t.Fatalf("上游应收到 x-api-key 头，实际 %q", apiKey)
	}
	if ver != "2023-06-01" {
		t.Fatalf("上游应收到 anthropic-version 头，实际 %q", ver)
	}
	sent := upstreamBody(t, body)
	if sent["model"] != "claude-test-1" {
		t.Fatalf("上游 model 应为上游真实名，实际 %v", sent["model"])
	}
	if numFromAny(sent["max_tokens"]) <= 0 {
		t.Fatalf("Anthropic 要求 max_tokens 必填，实际 %v", sent["max_tokens"])
	}
	msgs, _ := sent["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("应转换出 1 条消息，实际 %v", sent["messages"])
	}
	m0, _ := msgs[0].(map[string]any)
	if m0["role"] != "user" {
		t.Fatalf("消息角色不正确: %v", m0)
	}
	blocks, _ := m0["content"].([]any)
	if len(blocks) != 1 {
		t.Fatalf("user 消息应转成内容块数组: %v", m0["content"])
	}
	b0, _ := blocks[0].(map[string]any)
	if b0["type"] != "text" || b0["text"] != "hi" {
		t.Fatalf("文本块不正确: %v", b0)
	}

	// 计费落库：prompt 100 / completion 25 / cached 40
	logs := e.waitLogs(1)
	l := logs[0]
	if l.PromptTokens != 100 || l.CompletionTokens != 25 || l.CachedTokens != 40 {
		t.Fatalf("usage 记录不正确: %+v", l)
	}
	want := expectedCost(100, 25, 40)
	if l.CostMicro != want {
		t.Fatalf("成本应为 %d，实际 %d", want, l.CostMicro)
	}
	if l.UpstreamModel != "claude-test-1" || l.StatusCode != 200 {
		t.Fatalf("日志字段不正确: %+v", l)
	}
}

func TestAnthropicUpstreamChatStream(t *testing.T) {
	e, _ := newAnthropicTestEnv(t)
	e.setSiteUpstreamKey("sk-ant-test-key")

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"stream":   true,
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	body := string(raw)
	if !strings.Contains(body, "chat.completion.chunk") || !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("流式响应应是 OpenAI chunk 流并以 [DONE] 结尾: %s", body)
	}

	// 解析 chunk：拼内容、找收尾的 finish_reason + usage
	var text strings.Builder
	var finish string
	var usagePrompt, usageCompletion, usageCached int64
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens        int64 `json:"prompt_tokens"`
				CompletionTokens    int64 `json:"completion_tokens"`
				PromptTokensDetails struct {
					CachedTokens int64 `json:"cached_tokens"`
				} `json:"prompt_tokens_details"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			t.Fatalf("chunk 不是合法 JSON: %s", payload)
		}
		if len(chunk.Choices) > 0 {
			text.WriteString(chunk.Choices[0].Delta.Content)
			if chunk.Choices[0].FinishReason != nil {
				finish = *chunk.Choices[0].FinishReason
			}
		}
		if chunk.Usage != nil {
			usagePrompt = chunk.Usage.PromptTokens
			usageCompletion = chunk.Usage.CompletionTokens
			usageCached = chunk.Usage.PromptTokensDetails.CachedTokens
		}
	}
	if text.String() != "Hello from claude" {
		t.Fatalf("流式文本应拼接为 Hello from claude，实际 %q", text.String())
	}
	if finish != "stop" {
		t.Fatalf("finish_reason 应为 stop，实际 %q", finish)
	}
	if usagePrompt != 100 || usageCompletion != 25 || usageCached != 40 {
		t.Fatalf("收尾 chunk 的 usage 不正确: prompt=%d completion=%d cached=%d", usagePrompt, usageCompletion, usageCached)
	}

	logs := e.waitLogs(1)
	l := logs[0]
	if !l.Stream || l.PromptTokens != 100 || l.CompletionTokens != 25 || l.CachedTokens != 40 {
		t.Fatalf("流式 usage 记录不正确: %+v", l)
	}
	if l.CostMicro != expectedCost(100, 25, 40) {
		t.Fatalf("流式成本不正确: %d", l.CostMicro)
	}
}

// ============================ 双协议互转：/v1/messages 下游 + Anthropic 上游 ============================

func TestAnthropicUpstreamMessagesRoundTrip(t *testing.T) {
	e, up := newAnthropicTestEnv(t)
	e.setSiteUpstreamKey("sk-ant-test-key")

	resp, raw := e.postAnthropic("/v1/messages", map[string]any{
		"model":      "my-gpt-4o",
		"max_tokens": 64,
		"system":     "你是助手",
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	var msg map[string]any
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if msg["type"] != "message" || msg["role"] != "assistant" {
		t.Fatalf("应返回 Anthropic message: %s", raw)
	}
	if msg["model"] != "my-gpt-4o" {
		t.Fatalf("响应 model 应为对外模型名，实际 %v", msg["model"])
	}
	if msg["stop_reason"] != "end_turn" {
		t.Fatalf("stop_reason 不正确: %v", msg["stop_reason"])
	}
	content, _ := msg["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("content 不应为空: %s", raw)
	}
	c0, _ := content[0].(map[string]any)
	if c0["type"] != "text" || c0["text"] != "Hello from claude" {
		t.Fatalf("文本块不正确: %v", c0)
	}
	usage, _ := msg["usage"].(map[string]any)
	// Anthropic 口径：input_tokens 不含缓存 → 60；cache_read 40；output 25
	if jsonNum(usage, "input_tokens") != 60 || jsonNum(usage, "output_tokens") != 25 {
		t.Fatalf("usage 不正确: %v", usage)
	}
	if jsonNum(usage, "cache_read_input_tokens") != 40 {
		t.Fatalf("缓存命中应透出为 cache_read_input_tokens: %v", usage)
	}

	// 上游最终收到的仍然是 Anthropic 格式（还带了 system 字段）
	up.mu.Lock()
	sent := upstreamBody(t, append([]byte(nil), up.lastBody...))
	up.mu.Unlock()
	if sent["system"] != "你是助手" {
		t.Fatalf("system 应作为顶层字段传给上游，实际 %v", sent["system"])
	}
	msgs, _ := sent["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("system 不应出现在 messages 里，实际 %v", sent["messages"])
	}

	logs := e.waitLogs(1)
	if logs[0].Endpoint != "messages" || logs[0].PromptTokens != 100 || logs[0].CachedTokens != 40 {
		t.Fatalf("日志不正确: %+v", logs[0])
	}
}

// ============================ 上游 Anthropic：工具调用 ============================

func TestAnthropicUpstreamToolUseNonStream(t *testing.T) {
	e, up := newAnthropicTestEnv(t)
	up.mu.Lock()
	up.toolCall = true
	up.mu.Unlock()

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model": "my-gpt-4o",
		"messages": []any{
			map[string]any{"role": "user", "content": "上海天气"},
		},
		"tools": []any{map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":       "get_weather",
				"parameters": map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}},
			},
		}},
		"tool_choice": "auto",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content   any `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	c0 := out.Choices[0]
	if c0.FinishReason != "tool_calls" {
		t.Fatalf("finish_reason 应为 tool_calls，实际 %q", c0.FinishReason)
	}
	if len(c0.Message.ToolCalls) != 1 {
		t.Fatalf("应有 1 个 tool_call: %s", raw)
	}
	tc := c0.Message.ToolCalls[0]
	if tc.ID != "toolu_1" || tc.Type != "function" || tc.Function.Name != "get_weather" {
		t.Fatalf("tool_call 字段不正确: %+v", tc)
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil || args["city"] != "Paris" {
		t.Fatalf("tool_call arguments 不正确: %s", tc.Function.Arguments)
	}

	// 上游收到的 tools 应是 Anthropic 的 input_schema 格式
	up.mu.Lock()
	sent := upstreamBody(t, append([]byte(nil), up.lastBody...))
	up.mu.Unlock()
	tools, _ := sent["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("上游应收到 1 个 tool: %v", sent["tools"])
	}
	st0, _ := tools[0].(map[string]any)
	if st0["name"] != "get_weather" {
		t.Fatalf("tools 转换不正确: %v", st0)
	}
	if _, ok := st0["input_schema"]; !ok {
		t.Fatalf("parameters 应映射为 input_schema: %v", st0)
	}
	tcChoice, _ := sent["tool_choice"].(map[string]any)
	if tcChoice["type"] != "auto" {
		t.Fatalf("tool_choice 应映射为 {type:auto}: %v", sent["tool_choice"])
	}
}

func TestAnthropicUpstreamToolUseStream(t *testing.T) {
	e, up := newAnthropicTestEnv(t)
	up.mu.Lock()
	up.toolCall = true
	up.mu.Unlock()

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"stream":   true,
		"messages": []any{map[string]any{"role": "user", "content": "上海天气"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}

	var (
		args    strings.Builder
		name    string
		id      string
		finish  string
		toolIdx = -1
	)
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			t.Fatalf("chunk 不是合法 JSON: %s", payload)
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		delta := chunk.Choices[0].Delta
		for _, tc := range delta.ToolCalls {
			toolIdx = tc.Index
			if tc.ID != "" {
				id = tc.ID
			}
			if tc.Function.Name != "" {
				name = tc.Function.Name
			}
			args.WriteString(tc.Function.Arguments)
		}
		if chunk.Choices[0].FinishReason != nil {
			finish = *chunk.Choices[0].FinishReason
		}
	}
	if toolIdx != 0 || id != "toolu_1" || name != "get_weather" {
		t.Fatalf("工具调用增量不正确: idx=%d id=%q name=%q", toolIdx, id, name)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(args.String()), &parsed); err != nil {
		t.Fatalf("arguments 拼接结果不是合法 JSON: %q", args.String())
	}
	if parsed["city"] != "Paris" {
		t.Fatalf("arguments 内容不正确: %v", parsed)
	}
	if finish != "tool_calls" {
		t.Fatalf("finish_reason 应为 tool_calls，实际 %q", finish)
	}

	logs := e.waitLogs(1)
	if logs[0].PromptTokens != 100 || logs[0].CompletionTokens != 25 {
		t.Fatalf("工具调用流式 usage 记录不正确: %+v", logs[0])
	}
}

// ============================ 端点过滤 & 上游错误 ============================

func TestAnthropicUpstreamSkipsUnsupportedEndpoint(t *testing.T) {
	e, up := newAnthropicTestEnv(t)

	// Anthropic 上游只有 /v1/messages，responses 端点不应路由过去
	resp, raw := e.post("/v1/responses", map[string]any{"model": "my-gpt-4o", "input": "hi"})
	if resp.StatusCode != 503 {
		t.Fatalf("responses 端点没有可用上游时应返回 503，实际 %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "no_available_target") {
		t.Fatalf("错误码应为 no_available_target: %s", raw)
	}
	if got := up.callCount.Load(); got != 0 {
		t.Fatalf("不应调用 Anthropic 上游，实际调用 %d 次", got)
	}
	// 被拒的请求不应残留预授权
	if used, reserved := e.countersFor("site", e.siteID, "*"); used != 0 || reserved != 0 {
		t.Fatalf("不应计入用量: used=%d reserved=%d", used, reserved)
	}
}

func TestAnthropicUpstreamErrorPassthrough(t *testing.T) {
	e, up := newAnthropicTestEnv(t)
	up.mu.Lock()
	up.failStatus = 500
	up.mu.Unlock()

	resp, raw := e.post("/v1/chat/completions", map[string]any{
		"model":    "my-gpt-4o",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if resp.StatusCode != 500 {
		t.Fatalf("上游 500 应透传，实际 %d: %s", resp.StatusCode, raw)
	}
	logs := e.waitLogs(1)
	if logs[0].StatusCode != 500 || logs[0].UpstreamStatus != 500 {
		t.Fatalf("失败日志状态不正确: %+v", logs[0])
	}
	if logs[0].ErrorCode == "" {
		t.Fatalf("失败日志应记录 error_code: %+v", logs[0])
	}
	// 失败请求要释放预授权
	waitFor(t, "预授权应被释放", func() bool {
		_, reserved := e.countersFor("site", e.siteID, "*")
		return reserved == 0
	})
}

// ============================ 请求体转换细节 ============================

func TestOpenAIToAnthropicRequest(t *testing.T) {
	in := map[string]any{
		"model":                 "whatever",
		"max_completion_tokens": float64(256),
		"temperature":           float64(0.3),
		"stop":                  []any{"END"},
		"user":                  "u-1",
		"messages": []any{
			map[string]any{"role": "system", "content": "系统提示"},
			map[string]any{"role": "user", "content": "查天气"},
			map[string]any{"role": "assistant", "content": "好的", "tool_calls": []any{
				map[string]any{"id": "call_1", "type": "function", "function": map[string]any{
					"name": "get_weather", "arguments": `{"city":"上海"}`,
				}},
			}},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "晴 25 度"},
		},
		"tools": []any{map[string]any{
			"type": "function",
			"function": map[string]any{
				"name": "get_weather", "description": "查天气",
				"parameters": map[string]any{"type": "object"},
			},
		}},
		"tool_choice": map[string]any{"type": "function", "function": map[string]any{"name": "get_weather"}},
	}
	out, err := openAIToAnthropicRequest(in, "claude-x")
	if err != nil {
		t.Fatalf("转换失败: %v", err)
	}
	if out["model"] != "claude-x" || numFromAny(out["max_tokens"]) != 256 {
		t.Fatalf("model/max_tokens 不正确: %v / %v", out["model"], out["max_tokens"])
	}
	if out["system"] != "系统提示" {
		t.Fatalf("system 消息应提升为顶层字段: %v", out["system"])
	}
	if stop, _ := out["stop_sequences"].([]any); len(stop) != 1 || stop[0] != "END" {
		t.Fatalf("stop 应映射为 stop_sequences: %v", out["stop_sequences"])
	}
	if md, _ := out["metadata"].(map[string]any); md["user_id"] != "u-1" {
		t.Fatalf("user 应映射为 metadata.user_id: %v", out["metadata"])
	}
	msgs, _ := out["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("应转换出 3 条消息（user/assistant/tool_result），实际 %d: %v", len(msgs), msgs)
	}
	// assistant：text + tool_use 两个块
	m1, _ := msgs[1].(map[string]any)
	if m1["role"] != "assistant" {
		t.Fatalf("第 2 条应是 assistant: %v", m1)
	}
	blocks, _ := m1["content"].([]any)
	if len(blocks) != 2 {
		t.Fatalf("assistant 应有 text + tool_use 两个块: %v", blocks)
	}
	tb, _ := blocks[1].(map[string]any)
	if tb["type"] != "tool_use" || tb["id"] != "call_1" || tb["name"] != "get_weather" {
		t.Fatalf("tool_use 块不正确: %v", tb)
	}
	if inp, _ := tb["input"].(map[string]any); inp["city"] != "上海" {
		t.Fatalf("tool_use.input 应是解析后的对象: %v", tb["input"])
	}
	// tool_result 归入 user 消息
	m2, _ := msgs[2].(map[string]any)
	if m2["role"] != "user" {
		t.Fatalf("tool 结果应成为 user 消息: %v", m2)
	}
	trBlocks, _ := m2["content"].([]any)
	tr0, _ := trBlocks[0].(map[string]any)
	if tr0["type"] != "tool_result" || tr0["tool_use_id"] != "call_1" || tr0["content"] != "晴 25 度" {
		t.Fatalf("tool_result 块不正确: %v", tr0)
	}
	// tools / tool_choice
	tools, _ := out["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools 转换不正确: %v", out["tools"])
	}
	at0, _ := tools[0].(map[string]any)
	if at0["name"] != "get_weather" || at0["description"] != "查天气" || at0["input_schema"] == nil {
		t.Fatalf("Anthropic tool 字段不正确: %v", at0)
	}
	tch, _ := out["tool_choice"].(map[string]any)
	if tch["type"] != "tool" || tch["name"] != "get_weather" {
		t.Fatalf("tool_choice 映射不正确: %v", out["tool_choice"])
	}
	// max_tokens 缺省时用默认值，不能为空（Anthropic 必填）
	out2, _ := openAIToAnthropicRequest(map[string]any{
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}, "claude-x")
	if numFromAny(out2["max_tokens"]) != anthropicDefaultMaxTokens {
		t.Fatalf("max_tokens 缺省时应填默认值，实际 %v", out2["max_tokens"])
	}
	// 连续的 tool 消息合并成同一条 user 消息
	out3, _ := openAIToAnthropicRequest(map[string]any{
		"messages": []any{
			map[string]any{"role": "user", "content": "hi"},
			map[string]any{"role": "assistant", "content": "", "tool_calls": []any{
				map[string]any{"id": "a", "function": map[string]any{"name": "f1", "arguments": "{}"}},
				map[string]any{"id": "b", "function": map[string]any{"name": "f2", "arguments": "{}"}},
			}},
			map[string]any{"role": "tool", "tool_call_id": "a", "content": "r1"},
			map[string]any{"role": "tool", "tool_call_id": "b", "content": "r2"},
		},
	}, "claude-x")
	msgs3, _ := out3["messages"].([]any)
	if len(msgs3) != 3 {
		t.Fatalf("连续 tool 消息应合并为一条 user 消息，实际 %d 条: %v", len(msgs3), msgs3)
	}
	last, _ := msgs3[2].(map[string]any)
	lastBlocks, _ := last["content"].([]any)
	if len(lastBlocks) != 2 {
		t.Fatalf("合并后应有 2 个 tool_result 块: %v", lastBlocks)
	}
}

func TestAnthropicToOpenAIResponse(t *testing.T) {
	body := []byte(`{"id":"msg_abc","type":"message","role":"assistant","model":"claude-x",` +
		`"content":[{"type":"thinking","thinking":"先想一下"},{"type":"text","text":"答案"},` +
		`{"type":"tool_use","id":"toolu_9","name":"f","input":{"k":1}}],` +
		`"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}}`)
	out, err := anthropicToOpenAIResponse(body, "claude-x")
	if err != nil {
		t.Fatalf("转换失败: %v", err)
	}
	var m struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens        int64 `json:"prompt_tokens"`
			CompletionTokens    int64 `json:"completion_tokens"`
			TotalTokens         int64 `json:"total_tokens"`
			PromptTokensDetails struct {
				CachedTokens     int64 `json:"cached_tokens"`
				CacheWriteTokens int64 `json:"cache_write_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("输出不是合法 JSON: %v", err)
	}
	if m.ID != "chatcmpl-abc" || m.Object != "chat.completion" {
		t.Fatalf("id/object 不正确: %s / %s", m.ID, m.Object)
	}
	c := m.Choices[0]
	if c.Message.Content != "答案" || c.Message.ReasoningContent != "先想一下" || c.FinishReason != "tool_calls" {
		t.Fatalf("消息/结束原因不正确: %+v", c)
	}
	if len(c.Message.ToolCalls) != 1 || c.Message.ToolCalls[0].Function.Name != "f" || c.Message.ToolCalls[0].Function.Arguments != `{"k":1}` {
		t.Fatalf("tool_calls 不正确: %+v", c.Message.ToolCalls)
	}
	// prompt = input 10 + cache_read 3 + cache_write 2 = 15
	if m.Usage.PromptTokens != 15 || m.Usage.CompletionTokens != 5 || m.Usage.TotalTokens != 20 {
		t.Fatalf("usage 不正确: %+v", m.Usage)
	}
	if m.Usage.PromptTokensDetails.CachedTokens != 3 || m.Usage.PromptTokensDetails.CacheWriteTokens != 2 {
		t.Fatalf("缓存明细不正确: %+v", m.Usage.PromptTokensDetails)
	}
}

// ============================ count_tokens 辅助端点 ============================

func TestCountTokens(t *testing.T) {
	e := newTestEnv(t)

	req, _ := http.NewRequest(http.MethodPost, e.httpServer.URL+"/v1/messages/count_tokens",
		strings.NewReader(`{"model":"my-gpt-4o","messages":[{"role":"user","content":"hello world"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", e.keySecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("期望 200，实际 %d: %s", resp.StatusCode, raw)
	}
	var out struct {
		InputTokens int64 `json:"input_tokens"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if out.InputTokens <= 0 {
		t.Fatalf("input_tokens 应为正数，实际 %d", out.InputTokens)
	}

	// 无 Key → 401（Anthropic 错误结构）
	req2, _ := http.NewRequest(http.MethodPost, e.httpServer.URL+"/v1/messages/count_tokens", strings.NewReader(`{}`))
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp2.Body.Close()
	raw2, _ := io.ReadAll(resp2.Body)
	if resp2.StatusCode != 401 || !strings.Contains(string(raw2), `"type":"error"`) {
		t.Fatalf("无 Key 应返回 401 Anthropic 错误结构，实际 %d: %s", resp2.StatusCode, raw2)
	}
}
