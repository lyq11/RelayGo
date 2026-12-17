package relay

import (
	"container/list"
	"crypto/sha256"
	"net/http"
	"strings"
	"sync"
	"time"

	"modles/internal/store"
)

// Hash client-supplied identifiers rather than retaining them in the gateway.
type sessionKey struct {
	account, key, binding int64
	digest                [32]byte
}

func routingSession(h http.Header, payload map[string]any, endpoint string, account, key, binding int64) (sessionKey, bool) {
	if endpoint == endpointEmbeddings {
		return sessionKey{}, false
	}
	id := ""
	for _, name := range []string{"X-Session-Id", "Session-Id", "Session_Id", "X-Claude-Code-Session-Id", "Thread-Id", "Thread_Id"} {
		if id = strings.TrimSpace(h.Get(name)); id != "" {
			break
		}
	}
	if id == "" && endpoint == endpointResponses {
		switch v := payload["conversation"].(type) {
		case string:
			id = v
		case map[string]any:
			id, _ = v["id"].(string)
		}
	}
	// previous_response_id changes on each turn and prompt_cache_key can be
	// shared across conversations. Neither is a session identity.
	id = strings.TrimSpace(id)
	if id == "" {
		return sessionKey{}, false
	}
	return sessionKey{account, key, binding, sha256.Sum256([]byte(id))}, true
}

const sessionIdle = time.Hour
const maxSessions = 65536

type sessionPin struct {
	key     sessionKey
	target  int64
	expires time.Time
}

type sessionRoutes struct {
	mu      sync.Mutex
	entries map[sessionKey]*list.Element
	lru     list.List
}

func (s *sessionRoutes) remove(e *list.Element) {
	delete(s.entries, e.Value.(*sessionPin).key)
	s.lru.Remove(e)
}

// choose is atomic even for simultaneous first turns with different weighted orders.
// A filtered-out but still configured target must not silently move the session.
func (s *sessionRoutes) choose(key sessionKey, route *store.Route, candidates []*store.RouteTarget) (*sessionPin, *store.RouteTarget) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.entries == nil {
		s.entries = make(map[sessionKey]*list.Element)
	}
	if e := s.entries[key]; e != nil {
		pin := e.Value.(*sessionPin)
		if now.Before(pin.expires) {
			for _, t := range candidates {
				if t.TargetID == pin.target {
					pin.expires = now.Add(sessionIdle)
					s.lru.MoveToFront(e)
					return pin, t
				}
			}
			for _, t := range route.Targets {
				if t.TargetID == pin.target && t.Priority >= 0 {
					return nil, nil
				}
			}
		}
		s.remove(e)
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	if len(s.entries) >= maxSessions {
		s.remove(s.lru.Back())
	}
	pin := &sessionPin{key, candidates[0].TargetID, now.Add(sessionIdle)}
	s.entries[key] = s.lru.PushFront(pin)
	return pin, candidates[0]
}

// A late failure on an old connection must not undo a concurrent failover.
func (s *sessionRoutes) disconnected(pin *sessionPin) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.entries[pin.key]; e != nil && e.Value == pin {
		s.remove(e)
	}
}
