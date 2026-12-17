package relay

import (
	"modles/internal/store"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSessionIdentifiers(t *testing.T) {
	want, ok := routingSession(nil, map[string]any{"conversation": "abc"}, endpointResponses, 1, 2, 3)
	if !ok {
		t.Fatal("conversation not detected")
	}
	for _, name := range []string{"session-id", "session_id", "x-claude-code-session-id", "thread-id", "x-session-id"} {
		h := http.Header{}
		h.Set(name, "abc")
		got, ok := routingSession(h, nil, endpointChat, 1, 2, 3)
		if !ok || got != want {
			t.Fatal(name)
		}
		for _, scope := range [][3]int64{{9, 2, 3}, {1, 9, 3}, {1, 2, 9}} {
			other, _ := routingSession(h, nil, endpointChat, scope[0], scope[1], scope[2])
			if other == want {
				t.Fatal("cross-scope collision")
			}
		}
	}
	if _, ok := routingSession(nil, map[string]any{"previous_response_id": "abc", "prompt_cache_key": "xyz"}, endpointResponses, 1, 2, 3); ok {
		t.Fatal("unstable identifier")
	}
}

func TestSessionConcurrent(t *testing.T) {
	var s sessionRoutes
	var key sessionKey
	r := &store.Route{Targets: []store.RouteTarget{{TargetID: 1}, {TargetID: 2}}}
	a, b := &r.Targets[0], &r.Targets[1]
	pins := make(chan *sessionPin, 100)
	for i := range 100 {
		go func() {
			options := []*store.RouteTarget{a, b}
			if i%2 == 0 {
				options[0], options[1] = b, a
			}
			p, _ := s.choose(key, r, options)
			pins <- p
		}()
	}
	first := <-pins
	for range 99 {
		if <-pins != first {
			t.Fatal("concurrent first requests split")
		}
	}
	if first.target == b.TargetID {
		a, b = b, a
	}
	if _, tgt := s.choose(key, r, []*store.RouteTarget{b}); tgt != nil {
		t.Fatal("unexpected protocol switch")
	}
	s.disconnected(first)
	next, _ := s.choose(key, r, []*store.RouteTarget{b})
	s.disconnected(first)
	both := []*store.RouteTarget{a, b}
	if p, _ := s.choose(key, r, both); p != next {
		t.Fatal("late failure overwrote replacement")
	}
	next.expires = time.Now().Add(-time.Minute)
	if _, target := s.choose(key, r, both); target != a {
		t.Fatal("expired pin retained")
	}
	if _, target := s.choose(key, &store.Route{Targets: []store.RouteTarget{*b}}, []*store.RouteTarget{b}); target != b {
		t.Fatal("removed target retained")
	}
}

func TestSessionStrictFailover(t *testing.T) {
	e := newTestEnv(t)
	backup := newFakeUpstream(t)
	e.addOpenAISite(t, backup, 1)
	post := func(id string, want int) {
		t.Helper()
		req, err := http.NewRequest("POST", e.httpServer.URL+"/v1/chat/completions", strings.NewReader(`{"model":"my-gpt-4o","messages":[{"role":"user","content":"hello"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+e.keySecret)
		req.Header.Set("Session-Id", id)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("got %d want %d", resp.StatusCode, want)
		}
	}
	post("a", 200)
	for _, code := range []int{429, 503, 401, 403, 408, 200} {
		e.up.mu.Lock()
		e.up.failStatus = code
		if code == 200 {
			e.up.failStatus = 0
		}
		e.up.mu.Unlock()
		post("a", code)
	}
	if backup.callCount.Load() != 0 || e.up.callCount.Load() != 7 {
		t.Fatal("HTTP errors or health changes moved session")
	}
	e.up.srv.Close()
	post("a", 200)
	if backup.callCount.Load() != 1 {
		t.Fatal("dial failure did not fail over")
	}
	e.srv.health.put(e.siteModelID, time.Now(), "ok", "recovered", false)
	e.cfg.Relay.MaxRetries = 0
	post("a", 200)
	if backup.callCount.Load() != 2 {
		t.Fatal("lost backup pin")
	}
}
