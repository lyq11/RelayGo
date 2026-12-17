package pricing

import "testing"

func TestCost(t *testing.T) {
	// 单价：$1/Mtok 输入, $2/Mtok 输出, $0.1/Mtok 缓存读, $1.25/Mtok 缓存写
	p := Prices{In: 1_000_000, Out: 2_000_000, CacheRead: 100_000, CacheWrite: 1_250_000}

	cases := []struct {
		name string
		u    Usage
		want int64
	}{
		{"纯输入输出", Usage{Prompt: 100, Completion: 20}, 100 + 40},
		// 缓存命中部分按缓存读价计，剩余 prompt 按输入价：60 输入 + 40 缓存读 + 20 输出
		{"带缓存命中", Usage{Prompt: 100, Completion: 20, Cached: 40}, 60 + 4 + 40},
		{"全部命中缓存", Usage{Prompt: 100, Cached: 100}, 10},
		{"缓存写入单独计价", Usage{Prompt: 1000, CacheWrite: 500}, 500 + 625},
		{"零用量", Usage{}, 0},
		{"只有输出", Usage{Completion: 1000}, 2000},
		// 1 token × $0.000001/Mtok 也会向上取整到 1 micro，绝不出现 0 成本
		{"向上取整", Usage{Prompt: 1}, 1},
	}
	for _, c := range cases {
		if got := Cost(p, c.u); got != c.want {
			t.Errorf("%s: Cost=%d, want %d", c.name, got, c.want)
		}
	}
}

func TestCostFallbacks(t *testing.T) {
	// 没配缓存价时回退到输入价
	p := Prices{In: 1_000_000, Out: 2_000_000}
	got := Cost(p, Usage{Prompt: 100, Completion: 20, Cached: 40})
	want := Cost(Prices{In: 1_000_000, Out: 2_000_000, CacheRead: 1_000_000}, Usage{Prompt: 100, Completion: 20, Cached: 40})
	if got != want {
		t.Fatalf("未配缓存价时应回退输入价: got %d want %d", got, want)
	}
	// 价格为 0（未定价模型）→ 成本 0，不 panic
	if got := Cost(Prices{}, Usage{Prompt: 1000, Completion: 1000}); got != 0 {
		t.Fatalf("未定价模型成本应为 0，实际 %d", got)
	}
	// Cached > Prompt（上游字段异常）不应产生负数
	if got := Cost(Prices{In: 1_000_000, CacheRead: 100_000}, Usage{Prompt: 10, Cached: 100}); got < 0 {
		t.Fatalf("Cached 大于 Prompt 时成本不能为负: %d", got)
	}
}

func TestEstimate(t *testing.T) {
	if got := EstimatePrompt(1000, 4); got != 282 {
		t.Fatalf("EstimatePrompt(1000,4)=%d, want 282", got)
	}
	if got := EstimatePrompt(1000, 0); got != 282 {
		t.Fatalf("charsPerToken<=0 时应回退 4: %d", got)
	}
	if got := EstimateText("hello world", 4); got != 3 {
		t.Fatalf("EstimateText=%d, want 3", got)
	}
	if got := EstimateText("", 4); got != 0 {
		t.Fatalf("空文本估算应为 0: %d", got)
	}
}

func TestFormatUSD(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0.000000"},
		{104, "0.000104"},
		{1_500_000, "1.500000"},
		{-2_000_000, "-2.000000"},
		{999_999, "0.999999"},
	}
	for _, c := range cases {
		if got := FormatUSD(c.in); got != c.want {
			t.Errorf("FormatUSD(%d)=%q, want %q", c.in, got, c.want)
		}
	}
}
func TestCostBoundaries(t *testing.T) {
	const limit = 1<<63 - 1
	for _, c := range []struct {
		p    Prices
		u    Usage
		want int64
	}{
		{Prices{In: 10_000_000_001}, Usage{Prompt: 1_000_000_001}, 10_000_000_011_001},
		{Prices{In: limit}, Usage{Prompt: 2_000_000}, limit},
		{Prices{In: 1_000_000, Out: 1_000_000}, Usage{Prompt: limit, Completion: 2}, limit},
		{Prices{In: 1_000_000}, Usage{Prompt: 10, Cached: -2}, 10},
	} {
		if got := Cost(c.p, c.u); got != c.want {
			t.Errorf("Cost=%d, want %d", got, c.want)
		}
	}
	if got := FormatUSD(-1 << 63); got != "-9223372036854.775808" {
		t.Errorf("minimum amount: %s", got)
	}
}
