package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"modles/internal/domain"
)

const healthInterval = 30 * time.Second
const healthTTL = 2 * time.Minute
const listTimeout = 10 * time.Second

type modelHealth struct {
	mu      sync.RWMutex
	entries map[int64]healthEntry
}

type healthEntry struct {
	request, list observation
}

type observation struct {
	started time.Time
	result  domain.UpstreamHealth
}

func (h *modelHealth) put(id int64, started time.Time, state, detail string, probe bool) {
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entries == nil {
		h.entries = make(map[int64]healthEntry)
	}
	e := h.entries[id]
	dst := &e.request
	if probe {
		dst = &e.list
	}
	if dst.started.After(started) {
		return
	}
	*dst = observation{started, domain.UpstreamHealth{State: state, Detail: detail, CheckedAt: now, LatencyMS: now.Sub(started).Milliseconds()}}
	// A fresh listing after cooldown allows a retry. Later list timeouts
	// must not resurrect a failure that has already cleared.
	if probe && state == "listed" && e.request.result.State == "down" &&
		!started.Before(e.request.result.CheckedAt.Add(healthInterval)) {
		e.request.result = domain.UpstreamHealth{}
	}
	h.entries[id] = e
}

func (e healthEntry) useRequest(now time.Time) bool {
	return now.Sub(e.request.result.CheckedAt) < healthTTL
}

func (h *modelHealth) down(id int64) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	e := h.entries[id]
	return e.request.result.State == "down" && e.useRequest(time.Now())
}

// ModelHealth is consumed only by the authenticated admin endpoint.
func (s *Server) ModelHealth() map[int64]domain.UpstreamHealth {
	s.health.mu.RLock()
	defer s.health.mu.RUnlock()
	out := make(map[int64]domain.UpstreamHealth, len(s.health.entries))
	now := time.Now()
	for id, e := range s.health.entries {
		hasList := now.Sub(e.list.result.CheckedAt) < healthTTL
		if e.useRequest(now) {
			result := e.request.result
			if hasList {
				probe := e.list.result
				result.Probe = &probe
			}
			out[id] = result
		} else if hasList {
			out[id] = e.list.result
		}
	}
	return out
}

func (s *Server) MonitorUpstreams(ctx context.Context) {
	ticker := time.NewTicker(healthInterval)
	defer ticker.Stop()
	for {
		s.probeUpstreams(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) probeUpstreams(ctx context.Context) {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	sites, err := s.st.ListSites(dbCtx)
	if err != nil {
		s.log.Warn("读取探测站点失败", "err", err)
		return
	}
	models, err := s.st.ListSiteModels(dbCtx, 0)
	if err != nil {
		s.log.Warn("读取探测模型失败", "err", err)
		return
	}
	bySite := make(map[int64][]domain.SiteModel)
	for _, m := range models {
		if m.Enabled {
			bySite[m.SiteID] = append(bySite[m.SiteID], m)
		}
	}
	s.health.mu.Lock()
	for id, e := range s.health.entries {
		if time.Since(e.request.result.CheckedAt) >= healthTTL && time.Since(e.list.result.CheckedAt) >= healthTTL {
			delete(s.health.entries, id)
		}
	}
	s.health.mu.Unlock()
	// One list request per site per round; bounded concurrency across sites.
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	defer wg.Wait()
	for _, site := range sites {
		targets := bySite[site.ID]
		if !site.Enabled || len(targets) == 0 {
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			start := time.Now()
			pctx, stop := context.WithTimeout(ctx, listTimeout)
			defer stop()
			ids, state, detail := s.probeModelList(pctx, site)
			if ctx.Err() != nil {
				return
			}
			for _, m := range targets {
				ms, md := state, detail
				if ids[m.UpstreamName] {
					ms, md = "listed", "模型在上游列表中；未执行推理"
				}
				s.health.put(m.ID, start, ms, md, true)
			}
		}()
	}
}

func (s *Server) probeModelList(ctx context.Context, site domain.Site) (map[string]bool, string, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(site.BaseURL, "/")+"/models", nil)
	if err != nil {
		return nil, "unknown", "探测地址无效"
	}
	s.setUpstreamHeaders(req, site.Protocol, site.APIKeyEnc, site.Headers)
	resp, err := s.client.Do(req)
	if err != nil {
		return listProbeError(err)
	}
	defer resp.Body.Close()
	code := resp.StatusCode
	if code != 200 {
		return nil, "unknown", fmt.Sprintf("模型列表返回 HTTP %d", code)
	}
	body, err := readAllLimited(resp.Body, 4<<20)
	if err != nil {
		return listProbeError(err)
	}
	var result struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &result) != nil || result.Data == nil {
		return nil, "unknown", "模型列表格式无法识别"
	}
	ids := make(map[string]bool, len(result.Data))
	for _, m := range result.Data {
		ids[m.ID] = true
	}
	return ids, "unknown", "列表未列出此模型（可能分页或未暴露）"
}

func listProbeError(err error) (map[string]bool, string, string) {
	var timeout interface{ Timeout() bool }
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
		return nil, "timeout", "模型列表探测超时，未验证推理能力"
	}
	return nil, "unknown", "无法获取模型列表，未验证推理能力"
}
