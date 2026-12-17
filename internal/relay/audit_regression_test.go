package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuditHolds(t *testing.T) {
	for _, c := range []struct {
		ep, body string
		want     int64
		ok       bool
	}{
		{endpointChat, `{"max_tokens":1,"max_completion_tokens":100000.0}`, 0, false},
		{endpointChat, `{"max_tokens":4096,"n":50}`, 204800, true},
		{endpointChat, `{"n":129}`, 0, false},
		{endpointCompletions, `{"prompt":["a","b"],"max_tokens":10,"n":2,"best_of":3}`, 60, true},
		{endpointEmbeddings, `{"input":"abc"}`, 0, true},
	} {
		var p map[string]any
		d := json.NewDecoder(strings.NewReader(c.body))
		d.UseNumber()
		if err := d.Decode(&p); err != nil {
			t.Fatal(err)
		}
		got, ok := estimateOutput(p, c.ep, 4096)
		if got != c.want || ok != c.ok || c.ep == endpointEmbeddings && p["max_tokens"] != nil {
			t.Fatalf("%s got %d %t %v", c.body, got, ok, p)
		}
	}
}
func TestAuditInterruptedAnthropic(t *testing.T) {
	data := `data: {"type":"message_start","message":{"usage":{"input_tokens":11,"output_tokens":0}}}
data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"partial content"}}
`
	for _, suffix := range []string{"", strings.Repeat("x", 1024), `data: {"type":"message_stop"}`} {
		stream := anthropicStreamToOpenAI(io.NopCloser(strings.NewReader(data+suffix)), "model", 512)
		b, err := io.ReadAll(stream)
		stream.Close()
		if err == nil || bytes.Contains(b, []byte("[DONE]")) || bytes.Contains(b, []byte(`"stop"`)) {
			t.Fatalf("false completion: %s %v", b, err)
		}
		tr := NewStreamUsageTracker(endpointChat)
		for _, line := range bytes.Split(b, []byte{10}) {
			tr.FeedLine(line)
		}
		if u := tr.Result(10, 4); !u.Estimated || u.Completion == 0 {
			t.Fatal(u)
		}
	}
}
func TestAuditToolUsage(t *testing.T) {
	for _, s := range []string{`data: {"choices":[{},{"delta":{"tool_calls":[{"function":{"name":"query","arguments":"{}"}}]}}]}`, `data: {"type":"response.function_call_arguments.delta","delta":"abc"}`} {
		tr := NewStreamUsageTracker(endpointChat)
		tr.FeedLine([]byte(s))
		if u := tr.Result(1, 4); !u.Estimated || u.Completion == 0 {
			t.Fatal(u)
		}
	}
}
func TestAuditInterleavedTools(t *testing.T) {
	w := httptest.NewRecorder()
	a := newAnthropicStreamWriter(w, w, "m", "req_a", 10, 4)
	for _, i := range []int{0, 1, 0, 1} {
		a.writeToolCallDelta(map[string]any{"index": i, "function": map[string]any{"arguments": "x"}})
	}
	a.Finish()
	if strings.Count(w.Body.String(), `"partial_json":"xx"`) != 2 || strings.Count(w.Body.String(), "event: content_block_stop") != 2 {
		t.Fatal(w.Body.String())
	}
}
func TestAuditMixedUser(t *testing.T) {
	p, err := openAIToAnthropicRequest(map[string]any{"messages": []any{map[string]any{"role": "tool", "content": "ok", "tool_call_id": "x"}, map[string]any{"role": "user", "content": "next"}}}, "m")
	if err != nil {
		t.Fatal(err)
	}
	m := p["messages"].([]any)
	if len(m) != 1 || len(m[0].(map[string]any)["content"].([]any)) != 2 {
		t.Fatal(m)
	}
}

func TestAuditCacheWriteCharge(t *testing.T) {
	for _, stream := range []bool{false, true} {
		e, up := newAnthropicTestEnv(t)
		up.cacheWrite = 20
		resp, raw := e.post("/v1/chat/completions", map[string]any{"model": "my-gpt-4o", "stream": stream, "messages": []any{map[string]any{"role": "user", "content": "hi"}}})
		if resp.StatusCode != 200 {
			t.Fatal(resp.StatusCode, string(raw))
		}
		logs := e.waitLogs(1)
		// 60 ordinary, 40 cache reads, 20 cache writes, 25 output.
		if len(logs) != 1 || logs[0].CostMicro != 60+4+25+50 || logs[0].PromptTokens != 120 {
			t.Fatal(logs)
		}
	}
}
