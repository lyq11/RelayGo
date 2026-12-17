package ratelimit

import (
	"sync"
	"testing"
	"time"
)

func TestTakeBurstThenReject(t *testing.T) {
	l := New()
	now := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return now }

	// 桶容量 10，速率 1/s：连续 10 次都能过，第 11 次被拒
	for i := 0; i < 10; i++ {
		if !l.Take("k", 1, 1, 10) {
			t.Fatalf("第 %d 次应放行", i+1)
		}
	}
	if l.Take("k", 1, 1, 10) {
		t.Fatal("桶已空，应被限流")
	}

	// 过了 2 秒补充 2 个令牌
	now = now.Add(2 * time.Second)
	if !l.Take("k", 1, 1, 10) {
		t.Fatal("补充令牌后应放行")
	}
	if !l.Take("k", 1, 1, 10) {
		t.Fatal("第二个令牌应放行")
	}
	if l.Take("k", 1, 1, 10) {
		t.Fatal("令牌用尽后应再次限流")
	}
}

func TestTakeRefillCappedAtBurst(t *testing.T) {
	l := New()
	now := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return now }

	if !l.Take("k", 10, 1, 10) {
		t.Fatal("首次应放行")
	}
	now = now.Add(1 * time.Hour) // 补充不能超过桶容量
	if !l.Take("k", 10, 1, 10) {
		t.Fatal("补满后应能再取 10")
	}
	if l.Take("k", 1, 1, 10) {
		t.Fatal("桶应刚好取空")
	}
}

func TestTakeDisabledAndBigCost(t *testing.T) {
	l := New()
	if !l.Take("k", 1, 0, 0) {
		t.Fatal("未配置限流时应直接放行")
	}
	if l.Take("k", 100, 1, 10) {
		t.Fatal("单次成本超过桶容量时应被拒")
	}
}

func TestRefund(t *testing.T) {
	l := New()
	now := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return now }

	// TPM 预扣 800（桶 1000）
	if !l.Take("tpm:key:1", 800, 1000.0/60, 1000) {
		t.Fatal("应放行")
	}
	// 实际只用了 300 → 归还 500
	l.Refund("tpm:key:1", 500, 1000)
	if !l.Take("tpm:key:1", 700, 1000.0/60, 1000) {
		t.Fatal("归还后应还能取 700")
	}
	if l.Take("tpm:key:1", 1, 1000.0/60, 1000) {
		t.Fatal("桶应已空")
	}
	// 不存在的桶 Refund 不应 panic
	l.Refund("nope", 10, 100)
}

func TestConcurrentTake(t *testing.T) {
	l := New()
	now := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return now }

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		pass int
	)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.Take("k", 1, 1, 10) {
				mu.Lock()
				pass++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if pass != 10 {
		t.Fatalf("并发下只能放行 10 个（桶容量），实际 %d", pass)
	}
}

func TestReconcileChargesUsageAboveReservation(t *testing.T) {
	l := New()
	now := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return now }
	if !l.Take("tpm", 50, 1, 60) {
		t.Fatal("reservation should be accepted")
	}
	l.Reconcile("tpm", 50, 75, 60)
	if l.Take("tpm", 1, 1, 60) {
		t.Fatal("usage above the reservation should consume future capacity")
	}
	now = now.Add(16 * time.Second)
	if !l.Take("tpm", 1, 1, 60) || l.Take("tpm", 1, 1, 60) {
		t.Fatal("refill should repay the debt before allowing more requests")
	}
}

func TestSweepKeepsOutstandingDebt(t *testing.T) {
	l := New()
	now := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return now }
	l.Take("tpm", 60, 1, 60)
	l.Reconcile("tpm", 60, 1000, 60)
	l.sweepLocked(now.Add(11 * time.Minute))
	if l.buckets["tpm"] == nil {
		t.Fatal("sweep cleared outstanding debt")
	}
	l.sweepLocked(now.Add(20 * time.Minute))
	if l.buckets["tpm"] != nil {
		t.Fatal("sweep retained an idle bucket that would have fully refilled")
	}
}
func TestCapacityReduction(t *testing.T) {
	l := New()
	l.now = func() time.Time { return time.Unix(100, 0) }
	l.Take("k", 1, 1, 10)
	if l.Take("k", 3, 1, 2) {
		t.Error("accepted more than reduced capacity")
	}
}
