package metrics

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCounterAndGaugeRendering(t *testing.T) {
	r := New()
	r.IncCounter("modles_requests_total", "请求数", map[string]string{"endpoint": "chat.completions", "result": "ok"}, 1)
	r.IncCounter("modles_requests_total", "请求数", map[string]string{"result": "ok", "endpoint": "chat.completions"}, 2)
	r.SetGauge("modles_build_info", "构建信息", map[string]string{"env": "dev"}, 1)
	r.AddGauge("modles_inflight", "处理中", nil, 3)
	r.AddGauge("modles_inflight", "处理中", nil, -1)

	out := r.Render()
	for _, want := range []string{
		"# HELP modles_requests_total 请求数",
		"# TYPE modles_requests_total counter",
		`modles_requests_total{endpoint="chat.completions",result="ok"} 3`,
		`# TYPE modles_build_info gauge`,
		`modles_build_info{env="dev"} 1`,
		"modles_inflight 2",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("渲染结果应包含 %q\n%s", want, out)
		}
	}
	// 标签顺序不影响累计（同一序列）
	if strings.Count(out, "modles_requests_total{") != 1 {
		t.Errorf("相同标签集合应合并为一条序列:\n%s", out)
	}
}

func TestFuncGaugeAndSpecialValues(t *testing.T) {
	r := New()
	r.RegisterFuncGauge("modles_pending", "积压", func() float64 { return 7 })
	r.SetGauge("modles_ratio", "比例", nil, math.NaN())
	r.SetGauge("modles_inf", "无穷", nil, math.Inf(1))
	out := r.Render()
	for _, want := range []string{"modles_pending 7", "modles_ratio NaN", "modles_inf +Inf"} {
		if !strings.Contains(out, want) {
			t.Errorf("应包含 %q\n%s", want, out)
		}
	}
}

func TestLabelEscaping(t *testing.T) {
	r := New()
	r.IncCounter("m", "h", map[string]string{"err": `a"b\c` + "\nd"}, 1)
	out := r.Render()
	want := `m{err="a\"b\\c\nd"} 1`
	if !strings.Contains(out, want) {
		t.Errorf("标签值应转义，期望包含 %q\n%s", want, out)
	}
}

func TestHandler(t *testing.T) {
	r := New()
	r.IncCounter("modles_x_total", "x", nil, 5)
	rec := httptest.NewRecorder()
	r.Handler()(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != 200 {
		t.Fatalf("状态码应为 200，实际 %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("Content-Type 应为 Prometheus 文本格式，实际 %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "modles_x_total 5") {
		t.Fatalf("响应体不正确: %s", rec.Body.String())
	}
}
