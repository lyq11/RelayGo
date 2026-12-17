package ratelimit

import (
	"sync"
	"time"
)

type bucket struct {
	tokens     float64
	last       time.Time
	debtRefill float64
	debtBurst  float64
}

// Limiter 内存令牌桶：按 key 维度限流，进程内有效（单实例）。
// 键形如 "rpm:key:12" / "tpm:key:12" / "rpm:binding:3"。
type Limiter struct {
	mu        sync.Mutex
	buckets   map[string]*bucket
	now       func() time.Time
	sweepAt   int
	nextSweep time.Time
}

func New() *Limiter {
	return &Limiter{
		buckets: map[string]*bucket{},
		now:     time.Now,
		sweepAt: 10000,
	}
}

// Take 尝试从桶里取走 cost 个令牌。
// ratePerSec 为每秒补充速率，burst 为桶容量（初始满桶）。
// 返回 false 表示额度不足，本次应被限流。
func (l *Limiter) Take(key string, cost, ratePerSec, burst float64) bool {
	if ratePerSec <= 0 || burst <= 0 {
		return true // 未配置限流
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.sweepAt && !now.Before(l.nextSweep) {
			l.sweepLocked(now)
			l.nextSweep = now.Add(time.Minute)
		}
		if len(l.buckets) >= 100000 {
			return false
		}
		b = &bucket{tokens: burst, last: now}
		l.buckets[key] = b
	}
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * ratePerSec
		b.last = now
	}
	b.tokens = min(b.tokens, burst)
	if b.tokens < cost {
		if b.tokens < 0 {
			b.debtRefill, b.debtBurst = ratePerSec, burst
		}
		return false
	}
	b.tokens -= cost
	return true
}

// Refund 归还令牌（例如预扣的 TPM 预估与实际不符时回补）。
func (l *Limiter) Refund(key string, amount, burst float64) {
	if amount > 0 {
		l.Reconcile(key, amount, 0, burst)
	}
}

// Reconcile 按实际 TPM 用量调整预扣；少扣时允许余额为负，后续补充先偿还差额。
func (l *Limiter) Reconcile(key string, reserved, actual, burst float64) {
	if reserved < 0 || actual < 0 || reserved == actual || burst <= 0 {
		return
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		return
	}
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens = min(burst, b.tokens+elapsed*(burst/60.0))
		b.last = now
	}
	b.tokens = min(burst, b.tokens+reserved-actual)
	if b.tokens < 0 {
		b.debtRefill, b.debtBurst = burst/60.0, burst
	}
}

// sweepLocked 清理 10 分钟无活动的桶，避免 map 无限增长。
func (l *Limiter) sweepLocked(now time.Time) {
	for k, b := range l.buckets {
		idle := now.Sub(b.last)
		// 对负余额，记录结算时的补充速率，避免清理直接免除欠扣额度。
		if idle > 10*time.Minute && (b.tokens >= 0 || b.tokens+idle.Seconds()*b.debtRefill >= b.debtBurst) {
			delete(l.buckets, k)
		}
	}
}
