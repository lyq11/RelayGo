package pricing

import (
	"fmt"
	"math"
	"math/bits"
)

// 金额单位统一为“微美元” int64：1 USD = 1_000_000 micro。
// 价格单位：微美元 / 100 万 token。

type Prices struct {
	In         int64
	Out        int64
	CacheRead  int64
	CacheWrite int64
}

type Usage struct {
	Prompt     int64
	Completion int64
	Cached     int64 // prompt 中命中缓存的部分
	CacheWrite int64 // 写入缓存的部分
}

// Cost 计算一次请求的成本（微美元，向上取整到 1 micro）。
// 约定：
//   - Prompt 包含 Cached 和 CacheWrite；Cached 部分单独按缓存读价计（未配置缓存价时回退到输入价）
//   - CacheWrite 单独按缓存写价计（未配置时回退到输入价）
//   - Completion 按输出价计
func (p Prices) WithCacheDefaults() Prices {
	cacheReadPrice := p.CacheRead
	if cacheReadPrice <= 0 {
		cacheReadPrice = p.In
	}
	cacheWritePrice := p.CacheWrite
	if cacheWritePrice <= 0 {
		cacheWritePrice = p.In
	}

	p.CacheRead, p.CacheWrite = cacheReadPrice, cacheWritePrice
	return p
}

func (u Usage) OrdinaryInput() int64 {
	return max(0, max(0, max(0, u.Prompt)-max(0, u.Cached))-max(0, u.CacheWrite))
}

func Cost(p Prices, u Usage) int64 {
	p = p.WithCacheDefaults()
	cached := max(0, u.Cached)
	billableIn := u.OrdinaryInput()
	var total int64
	for _, part := range [...]int64{micro(billableIn, p.In), micro(cached, p.CacheRead), micro(u.CacheWrite, p.CacheWrite), micro(u.Completion, p.Out)} {
		if part > math.MaxInt64-total {
			return math.MaxInt64
		}
		total += part
	}
	return total
}

func micro(tokens, pricePerMTok int64) int64 {
	if tokens <= 0 || pricePerMTok <= 0 {
		return 0
	}
	// Keep the full product until division, then round up and saturate.
	hi, lo := bits.Mul64(uint64(tokens), uint64(pricePerMTok))
	const scale = 1_000_000
	if hi >= scale {
		return math.MaxInt64
	}
	q, r := bits.Div64(hi, lo, scale)
	if q >= math.MaxInt64 {
		return math.MaxInt64
	}
	if r != 0 {
		q++
	}
	return int64(q)
}

// EstimatePrompt 用字节数粗略估算 prompt tokens。宁可高估也不要低估（低估会超支）。
func EstimatePrompt(bodyBytes int, charsPerToken int) int64 {
	if charsPerToken <= 0 {
		charsPerToken = 4
	}
	est := bodyBytes/charsPerToken + 32
	return int64(est)
}

// EstimateText 用文本长度估算 tokens（用于流式无 usage 的兜底）。
func EstimateText(text string, charsPerToken int) int64 {
	return EstimateOutputBytes(len(text), charsPerToken)
}

func EstimateOutputBytes(size, charsPerToken int) int64 {
	if charsPerToken <= 0 {
		charsPerToken = 4
	}
	if size <= 0 {
		return 0
	}
	return int64(size/charsPerToken + 1)
}

// FormatUSD 把微美元格式化成 "0.123456" 便于展示/调试。
func FormatUSD(microUSD int64) string {

	whole, frac := microUSD/1_000_000, microUSD%1_000_000
	if microUSD < 0 {
		return fmt.Sprintf("-%d.%06d", -whole, -frac)
	}
	return fmt.Sprintf("%d.%06d", whole, frac)
}
