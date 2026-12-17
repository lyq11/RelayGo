// Package metrics 提供最小化的 Prometheus 文本格式指标导出（无第三方依赖）。
//
// 设计：指标名 + 固定标签集合 → 数值；同一指标名的标签键由调用方保持一致
// （Prometheus 要求同名序列的标签集合一致）。
package metrics

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type desc struct {
	help string
	typ  string // counter | gauge
}

type label struct{ k, v string }

type series struct {
	labels []label
	value  float64
}

type funcGauge struct {
	name   string
	help   string
	labels []label
	fn     func() float64
}

// Registry 指标注册表。
type Registry struct {
	mu     sync.Mutex
	descs  map[string]desc
	values map[string]map[string]*series // name → labelKey → series
	funcs  []funcGauge
	start  time.Time
}

func New() *Registry {
	return &Registry{
		descs:  map[string]desc{},
		values: map[string]map[string]*series{},
		start:  time.Now(),
	}
}

func labelKey(labels []label) string {
	var sb strings.Builder
	for i, l := range labels {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(l.k)
		sb.WriteByte('=')
		sb.WriteString(l.v)
	}
	return sb.String()
}

func sortedLabels(m map[string]string) []label {
	if len(m) == 0 {
		return nil
	}
	out := make([]label, 0, len(m))
	for k, v := range m {
		out = append(out, label{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].k < out[j].k })
	return out
}

func (r *Registry) ensure(name, typ, help string) {
	if d, ok := r.descs[name]; ok {
		_ = d
		return
	}
	r.descs[name] = desc{help: help, typ: typ}
}

func (r *Registry) add(name, typ, help string, labels map[string]string, delta float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensure(name, typ, help)
	ls := sortedLabels(labels)
	key := labelKey(ls)
	m := r.values[name]
	if m == nil {
		m = map[string]*series{}
		r.values[name] = m
	}
	s := m[key]
	if s == nil {
		s = &series{labels: ls}
		m[key] = s
	}
	s.value += delta
	if typ == "counter" && s.value < 0 {
		s.value = 0
	}
}

// IncCounter 计数器 +delta（用于只增不减的量）。
func (r *Registry) IncCounter(name, help string, labels map[string]string, delta float64) {
	if delta == 0 {
		return
	}
	r.add(name, "counter", help, labels, delta)
}

// AddGauge 可增可减的仪表（如 inflight）。
func (r *Registry) AddGauge(name, help string, labels map[string]string, delta float64) {
	if delta == 0 {
		return
	}
	r.add(name, "gauge", help, labels, delta)
}

// SetGauge 直接设置仪表值。
func (r *Registry) SetGauge(name, help string, labels map[string]string, v float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensure(name, "gauge", help)
	ls := sortedLabels(labels)
	key := labelKey(ls)
	m := r.values[name]
	if m == nil {
		m = map[string]*series{}
		r.values[name] = m
	}
	s := m[key]
	if s == nil {
		s = &series{labels: ls}
		m[key] = s
	}
	s.value = v
}

// RegisterFuncGauge 注册采集时计算的仪表（如从数据库读取当前积压量）。
func (r *Registry) RegisterFuncGauge(name, help string, fn func() float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensure(name, "gauge", help)
	r.funcs = append(r.funcs, funcGauge{name: name, help: help, fn: fn})
}

func escapeLabelValue(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return v
}

func formatValue(v float64) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	if math.IsInf(v, 1) {
		return "+Inf"
	}
	if math.IsInf(v, -1) {
		return "-Inf"
	}
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', 6, 64)
}

// Render 输出 Prometheus 文本格式。
func (r *Registry) Render() string {
	r.mu.Lock()
	defer r.mu.Unlock()

	names := make([]string, 0, len(r.descs))
	for name := range r.descs {
		names = append(names, name)
	}
	funcNames := make([]string, 0, len(r.funcs))
	for _, fg := range r.funcs {
		funcNames = append(funcNames, fg.name)
	}
	for _, n := range funcNames {
		if _, ok := r.descs[n]; !ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)

	var sb strings.Builder
	for _, name := range names {
		d := r.descs[name]
		if d.help != "" {
			fmt.Fprintf(&sb, "# HELP %s %s\n", name, d.help)
		}
		if d.typ != "" {
			fmt.Fprintf(&sb, "# TYPE %s %s\n", name, d.typ)
		}
		// 已记录的序列
		if m := r.values[name]; m != nil {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				s := m[k]
				sb.WriteString(name)
				if len(s.labels) > 0 {
					sb.WriteByte('{')
					for i, l := range s.labels {
						if i > 0 {
							sb.WriteByte(',')
						}
						fmt.Fprintf(&sb, `%s="%s"`, l.k, escapeLabelValue(l.v))
					}
					sb.WriteByte('}')
				}
				sb.WriteByte(' ')
				sb.WriteString(formatValue(s.value))
				sb.WriteByte('\n')
			}
		}
		// 采集时计算的序列
		for _, fg := range r.funcs {
			if fg.name != name {
				continue
			}
			v := fg.fn()
			sb.WriteString(name)
			if len(fg.labels) > 0 {
				sb.WriteByte('{')
				for i, l := range fg.labels {
					if i > 0 {
						sb.WriteByte(',')
					}
					fmt.Fprintf(&sb, `%s="%s"`, l.k, escapeLabelValue(l.v))
				}
				sb.WriteByte('}')
			}
			sb.WriteByte(' ')
			sb.WriteString(formatValue(v))
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

// Handler 返回 /metrics 的 HTTP 处理器。
func (r *Registry) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(r.Render()))
	}
}
