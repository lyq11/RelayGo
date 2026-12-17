package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"modles/internal/domain"
	"modles/internal/store"
)

func TestBackupGroupPriority(t *testing.T) {
	primary := &store.RouteTarget{SiteModelID: 1, Weight: 1, Priority: 20}
	backup := &store.RouteTarget{SiteModelID: 2, Weight: 100, Priority: 0, Backup: true}
	for _, strategy := range []string{"priority", "weighted"} {
		route := &store.Route{Targets: []store.RouteTarget{*backup, *primary}, Strategy: strategy}
		got := orderTargets(route, false, endpointChat, nil)
		if len(got) != 2 || got[0].SiteModelID != primary.SiteModelID {
			t.Fatalf("%s: 主用必须排在备用前: %v", strategy, got)
		}
		got = orderTargets(route, false, endpointChat, func(id int64) bool { return id == 1 })
		if len(got) != 2 || got[0].SiteModelID != backup.SiteModelID {
			t.Fatalf("%s: 故障主用应排在可用备用后: %v", strategy, got)
		}
	}
}

func TestProbeAndBackupRecovery(t *testing.T) {
	var unhealthy atomic.Bool
	var requests atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			if unhealthy.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"upstream-gpt-4o"}]}`))
		case "/v1/chat/completions":
			requests.Add(1)
			if unhealthy.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	ctx := context.Background()
	e := newTestEnvBase(t, upstream.URL+"/v1", "upstream-gpt-4o", domain.ProtocolOpenAI)
	backup := newFakeUpstream(t)
	_, bid := e.addOpenAISite(t, backup, 0)
	targets, err := e.st.ListBindingTargets(ctx, e.bindingID)
	if err != nil {
		t.Fatal(err)
	}
	b := true
	for i := range targets {
		if targets[i].SiteModelID == bid {
			if err = e.st.UpdateBindingTarget(ctx, &targets[i], &b); err != nil {
				t.Fatal(err)
			}
		}
	}
	post := func() {
		t.Helper()
		r, body := e.post("/v1/chat/completions", map[string]any{"model": "my-gpt-4o", "messages": []map[string]any{{"role": "user", "content": "hi"}}})
		if r.StatusCode != 200 {
			t.Fatalf("status %d: %s", r.StatusCode, body)
		}
	}
	e.srv.probeUpstreams(ctx)
	if got := e.srv.ModelHealth()[e.siteModelID].State; got != "listed" {
		t.Fatalf("initial health: %s", got)
	}
	unhealthy.Store(true)
	post()
	if requests.Load() != 1 || backup.callCount.Load() != 1 {
		t.Fatal("same request should fail over")
	}
	e.srv.probeUpstreams(ctx)
	if !e.srv.health.down(e.siteModelID) {
		t.Fatal("failed listing must not clear a real request failure")
	}
	post()
	if requests.Load() != 1 || backup.callCount.Load() != 2 {
		t.Fatal("known-down primary should not be tried first")
	}
	unhealthy.Store(false)
	// Simulate the cooldown without sleeping through a probe interval.
	h := &e.srv.health
	h.mu.Lock()
	entry := h.entries[e.siteModelID]
	entry.request.result.CheckedAt = time.Now().Add(-healthInterval)
	h.entries[e.siteModelID] = entry
	h.mu.Unlock()
	e.srv.probeUpstreams(ctx)
	post()
	if requests.Load() != 2 || backup.callCount.Load() != 2 {
		t.Fatal("primary should resume after recovery")
	}
}

func TestListTimeoutWithWorkingChat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
	}))
	defer server.Close()
	e := newTestEnvBase(t, server.URL+"/v1", "upstream-gpt-4o", domain.ProtocolOpenAI)
	backup := newFakeUpstream(t)
	e.addOpenAISite(t, backup, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, state, detail := e.srv.probeModelList(ctx, domain.Site{BaseURL: server.URL + "/v1"})
	if state != "timeout" {
		t.Fatalf("probe: %s %s", state, detail)
	}
	id := e.siteModelID
	e.srv.health.put(id, start, state, detail, true)
	if e.srv.health.down(id) {
		t.Fatal("timeout demoted untested primary")
	}
	for range 2 {
		r, b := e.post("/v1/chat/completions", map[string]any{"model": "my-gpt-4o", "messages": []map[string]any{{"role": "user", "content": "hi"}}})
		if r.StatusCode != 200 || backup.callCount.Load() != 0 {
			t.Fatalf("primary skipped: %d %s", r.StatusCode, b)
		}
		e.srv.health.put(id, time.Now(), state, detail, true)
		got := e.srv.ModelHealth()[id]
		if got.State != "ok" || got.Probe == nil || got.Probe.State != "timeout" || e.srv.health.down(id) {
			t.Fatalf("mixed observations: %+v", got)
		}
	}
}

func TestListProbeDoesNotImmediatelyClearRequestFailure(t *testing.T) {
	var h modelHealth
	h.put(1, time.Now(), "down", "request failed", false)
	h.put(1, time.Now(), "listed", "model listed", true)
	if !h.down(1) {
		t.Fatal("model listing should not clear a recent real failure")
	}
}
