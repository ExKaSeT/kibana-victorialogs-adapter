package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// FieldMeta holds metadata for a single field discovered from VictoriaLogs.
type FieldMeta struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// FieldCache provides a TTL-based cache for field metadata fetched from VictoriaLogs.
type FieldCache struct {
	mu         sync.Mutex
	fields     []FieldMeta // nil until the first successful load
	nextFetch  time.Time
	lastErr    error
	inFlight   *fieldFetch
	ttl        time.Duration
	maxEntries int
	vlURL      string
	httpClient *http.Client

	// fetchFunc is called on cache miss to query VictoriaLogs for fields.
	// Defaults to defaultFetchFields; overridable for testing.
	fetchFunc func(vlURL string) ([]FieldMeta, error)
}

type fieldFetch struct {
	done   chan struct{}
	fields []FieldMeta
	err    error
}

// Config holds configuration for creating a FieldCache.
type Config struct {
	VLURL      string
	TTL        time.Duration
	MaxEntries int
}

// NewFieldCache creates a new field metadata cache.
func NewFieldCache(cfg Config) *FieldCache {
	if cfg.TTL == 0 {
		cfg.TTL = 5 * time.Minute
	}
	if cfg.MaxEntries == 0 {
		cfg.MaxEntries = 1000
	}
	fc := &FieldCache{
		ttl:        cfg.TTL,
		maxEntries: cfg.MaxEntries,
		vlURL:      cfg.VLURL,
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
	fc.fetchFunc = defaultFetchFields(fc.httpClient)
	return fc
}

// Get waits for the initial field list and serves cached fields during refresh.
func (c *FieldCache) Get(ctx context.Context) ([]FieldMeta, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c.mu.Lock()
		fields, lastErr := c.fields, c.lastErr
		if time.Now().Before(c.nextFetch) {
			c.mu.Unlock()
			if fields != nil {
				return cloneFields(fields), nil
			}
			return nil, lastErr
		}

		fetch := c.inFlight
		if fetch != nil {
			c.mu.Unlock()
			if fields != nil {
				return cloneFields(fields), nil
			}
		} else {
			fetch = &fieldFetch{done: make(chan struct{})}
			c.inFlight = fetch
			fn := c.fetchFunc
			c.mu.Unlock()
			// The shared refresh has its own HTTP timeout and outlives any
			// individual waiter, including the first one on a cold cache.
			go c.refresh(fetch, fn)
			if fields != nil {
				return cloneFields(fields), nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-fetch.done:
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if fetch.fields != nil {
			return cloneFields(fetch.fields), nil
		}
		if fetch.err != nil {
			return nil, fetch.err
		}
		// Invalidation discarded this fetch. Use the current cache state.
	}
}

func (c *FieldCache) refresh(fetch *fieldFetch, fn func(string) ([]FieldMeta, error)) {
	fields, err := fn(c.vlURL)

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inFlight != fetch {
		return
	}
	defer close(fetch.done)
	c.inFlight = nil

	if err != nil {
		fetch.err = fmt.Errorf("fetch fields from VictoriaLogs: %w", err)
		c.lastErr = fetch.err
		c.nextFetch = time.Now().Add(min(10*time.Second, c.ttl))
		return
	}

	if len(fields) > c.maxEntries {
		fields = fields[:c.maxEntries]
	}
	fetch.fields = cloneFields(fields)
	c.fields = fetch.fields
	c.lastErr = nil
	c.nextFetch = time.Now().Add(c.ttl)
}

// cloneFields returns a defensive copy so callers cannot mutate cached state.
func cloneFields(fields []FieldMeta) []FieldMeta {
	out := make([]FieldMeta, len(fields))
	copy(out, fields)
	return out
}

// SetFetchFunc overrides the field fetching function. For testing use only.
func (c *FieldCache) SetFetchFunc(fn func(vlURL string) ([]FieldMeta, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fetchFunc = fn
}

// Invalidate clears the cache, forcing a refresh on next Get.
func (c *FieldCache) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fields = nil
	c.nextFetch = time.Time{}
	c.lastErr = nil
	if c.inFlight != nil {
		close(c.inFlight.done)
		c.inFlight = nil
	}
}

func defaultFetchFields(client *http.Client) func(string) ([]FieldMeta, error) {
	return func(vlURL string) ([]FieldMeta, error) {
		// VictoriaLogs lists field names via /select/logsql/field_names.
		req, err := http.NewRequest(http.MethodGet, vlURL+"/select/logsql/field_names", nil)
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}
		q := req.URL.Query()
		q.Set("query", "*")
		req.URL.RawQuery = q.Encode()

		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("execute request: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("VictoriaLogs returned status %d: %s", resp.StatusCode, string(body))
		}

		return parseFieldsResponse(resp.Body)
	}
}

// parseFieldsResponse decodes VictoriaLogs' field_names response
// ({"values":[{"value":"<name>","hits":<n>}]}). VL does not report field types,
// so every field defaults to "text"; the metadata layer special-cases _time.
func parseFieldsResponse(r io.Reader) ([]FieldMeta, error) {
	var raw struct {
		Values []struct {
			Value string `json:"value"`
		} `json:"values"`
	}
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	seen := make(map[string]bool)
	var fields []FieldMeta
	for _, v := range raw.Values {
		if v.Value == "" || seen[v.Value] {
			continue
		}
		seen[v.Value] = true
		fields = append(fields, FieldMeta{Name: v.Value, Type: "text"})
	}
	return fields, nil
}
