package response

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

const scrollIDBytes = 12

// ScrollContext holds an in-memory cursor for a paginated VL query.
//
// VictoriaLogs' /select/logsql/query endpoint has no native row cursor: it takes
// a [start, end] time window and a "limit" that caps the rows returned (the
// backend keeps the rows with the smallest _time within the window — see VL docs
// / issue #526). To page through a result set we therefore narrow the time
// window on each continuation: the cursor stores the maximum _time seen so far
// and the next page is queried with start = cursor + 1ns, preserving the
// original end bound and page size. Rows are returned in arbitrary order, so the
// cursor is the max _time across the whole page (not the last row emitted).
type ScrollContext struct {
	ID        string
	LogsQL    string
	Start     time.Time
	End       time.Time
	Size      int
	Cursor    time.Time
	ExpiresAt time.Time
}

func (c *ScrollContext) isExpired(now time.Time) bool {
	return now.After(c.ExpiresAt)
}

// ScrollStore is an in-memory TTL store keyed by scroll_id.
type ScrollStore struct {
	mu      sync.Mutex
	entries map[string]*ScrollContext
	ttl     time.Duration
}

func NewScrollStore(ttl time.Duration) *ScrollStore {
	return &ScrollStore{entries: make(map[string]*ScrollContext), ttl: ttl}
}

// New registers a scroll context that remembers the original LogsQL, the time
// window it must run within, and the page size so continuations can advance
// through the result set instead of re-reading the first page.
func (s *ScrollStore) New(logsql string, start, end time.Time, size int) *ScrollContext {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := &ScrollContext{
		ID:        newScrollID(),
		LogsQL:    logsql,
		Start:     start,
		End:       end,
		Size:      size,
		ExpiresAt: time.Now().Add(s.ttl),
	}
	s.entries[ctx.ID] = ctx
	s.gc()
	return ctx
}

// SetCursor advances the cursor for a scroll context after a page has been
// emitted, so the next continuation resumes just past the last returned row.
func (s *ScrollStore) SetCursor(id string, t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.entries[id]; ok && t.After(c.Cursor) {
		c.Cursor = t
	}
}

func (s *ScrollStore) Get(id string) *ScrollContext {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.entries[id]
	if !ok || c.isExpired(time.Now()) {
		delete(s.entries, id)
		return nil
	}
	return c
}

func (s *ScrollStore) gc() {
	now := time.Now()
	for id, c := range s.entries {
		if c.isExpired(now) {
			delete(s.entries, id)
		}
	}
}

func newScrollID() string {
	b := make([]byte, scrollIDBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
