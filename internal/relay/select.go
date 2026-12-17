package relay

import (
	"context"
	"math/rand/v2"
	"sort"
	"sync"
	"time"

	"modles/internal/store"
)

// routeCache 短 TTL 路由缓存，避免每个请求都去查 4 张表。
type routeCache struct {
	mu  sync.Mutex
	ttl time.Duration
	m   map[string]*routeEntry
}

type routeEntry struct {
	route *store.Route
	err   error
	exp   time.Time
}

func newRouteCache(ttl time.Duration) *routeCache {
	return &routeCache{ttl: ttl, m: map[string]*routeEntry{}}
}

func (c *routeCache) get(ctx context.Context, st *store.Store, publicName string) (*store.Route, error) {
	now := time.Now()
	c.mu.Lock()
	if e, ok := c.m[publicName]; ok && now.Before(e.exp) {
		c.mu.Unlock()
		return e.route, e.err
	}
	c.mu.Unlock()

	r, err := st.LoadRoute(ctx, publicName)
	c.mu.Lock()
	c.m[publicName] = &routeEntry{route: r, err: err, exp: now.Add(c.ttl)}
	if len(c.m) > 20000 {
		c.m = map[string]*routeEntry{}
	}
	c.mu.Unlock()
	return r, err
}

// orderTargets 按 strategy 给出尝试顺序：
//   - priority: 先按 priority 升序，同级内按权重加权随机
//   - weighted: 完全按权重加权随机
//
// 同时按端点能力过滤：不支持流式的不进流式候选；Anthropic 协议上游只能服务 chat 类端点；
// OpenAI 兼容上游的 responses 端点只在 site_model.supports_responses 时可用。
func orderTargets(route *store.Route, needStream bool, endpoint string, unhealthy func(int64) bool) []*store.RouteTarget {
	cands := make([]*store.RouteTarget, 0, len(route.Targets))
	for i := range route.Targets {
		t := &route.Targets[i]
		if t.Priority < 0 {
			continue
		}
		if needStream && !t.SupportsStream {
			continue
		}
		if isAnthropicUpstream(t.SiteProtocol) {
			// Anthropic 上游只有一个 /v1/messages 端点，只能服务 chat 类请求
			if !anthropicUpstreamSupportsEndpoint(endpoint) {
				continue
			}
		} else if endpoint == endpointResponses && !t.SupportsResponses {
			continue
		}
		cands = append(cands, t)
	}
	var groups [4][]*store.RouteTarget
	for _, t := range cands {
		i := 0
		if t.Backup {
			i++
		}
		if unhealthy != nil && unhealthy(t.SiteModelID) {
			i += 2
		}
		groups[i] = append(groups[i], t)
	}
	out := cands[:0]
	for _, g := range groups {
		out = append(out, orderGroup(g, route.Strategy)...)
	}
	return out
}

func orderGroup(cands []*store.RouteTarget, strategy string) []*store.RouteTarget {
	if len(cands) <= 1 {
		return cands
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Priority < cands[j].Priority })

	if strategy == "weighted" {
		return weightedShuffle(cands)
	}
	// priority 策略：同一优先级内加权随机打散
	out := make([]*store.RouteTarget, 0, len(cands))
	for i := 0; i < len(cands); {
		j := i
		for j < len(cands) && cands[j].Priority == cands[i].Priority {
			j++
		}
		group := cands[i:j]
		if len(group) > 1 {
			group = weightedShuffle(group)
		}
		out = append(out, group...)
		i = j
	}
	return out
}

// weightedShuffle 按 weight 做加权随机排列。
func weightedShuffle(in []*store.RouteTarget) []*store.RouteTarget {
	pool := make([]*store.RouteTarget, len(in))
	copy(pool, in)
	out := make([]*store.RouteTarget, 0, len(in))
	for len(pool) > 0 {
		total := 0
		for _, t := range pool {
			w := t.Weight
			if w <= 0 {
				w = 1
			}
			total += w
		}
		pick := rand.IntN(total)
		idx := 0
		acc := 0
		for i, t := range pool {
			w := t.Weight
			if w <= 0 {
				w = 1
			}
			acc += w
			if pick < acc {
				idx = i
				break
			}
		}
		out = append(out, pool[idx])
		pool = append(pool[:idx], pool[idx+1:]...)
	}
	return out
}
