package cache

import (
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
	mu         sync.RWMutex
	fields     []FieldMeta
	expiry     time.Time
	ttl        time.Duration
	maxEntries int
	vlURL      string
	httpClient *http.Client

	// fetchFunc is called on cache miss to query VictoriaLogs for fields.
	// Defaults to defaultFetchFields; overridable for testing.
	fetchFunc func(vlURL string) ([]FieldMeta, error)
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
		cfg.TTL = 60 * time.Second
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

// Get returns cached field metadata, refreshing from VictoriaLogs on miss or expiry.
func (c *FieldCache) Get() ([]FieldMeta, error) {
	c.mu.RLock()
	if c.isFresh() {
		result := cloneFields(c.fields)
		c.mu.RUnlock()
		return result, nil
	}
	c.mu.RUnlock()

	return c.refresh()
}

// refresh fetches fields from VictoriaLogs and updates the cache.
func (c *FieldCache) refresh() ([]FieldMeta, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Double-check after acquiring write lock.
	if c.isFresh() {
		return cloneFields(c.fields), nil
	}

	fields, err := c.fetchFunc(c.vlURL)
	if err != nil {
		// Return stale data if available rather than failing.
		if len(c.fields) > 0 {
			return cloneFields(c.fields), nil
		}
		return nil, fmt.Errorf("fetch fields from VictoriaLogs: %w", err)
	}

	if len(fields) > c.maxEntries {
		fields = fields[:c.maxEntries]
	}

	c.fields = fields
	c.expiry = time.Now().Add(c.ttl)

	return cloneFields(fields), nil
}

// isFresh reports whether the cache contains unexpired fields. Caller must hold the lock.
func (c *FieldCache) isFresh() bool {
	return len(c.fields) > 0 && time.Now().Before(c.expiry)
}

// cloneFields returns a defensive copy so callers cannot mutate cached state.
func cloneFields(fields []FieldMeta) []FieldMeta {
	out := make([]FieldMeta, len(fields))
	copy(out, fields)
	return out
}

// SetFetchFunc overrides the field fetching function. For testing use only.
func (c *FieldCache) SetFetchFunc(fn func(vlURL string) ([]FieldMeta, error)) {
	c.fetchFunc = fn
}

// Invalidate clears the cache, forcing a refresh on next Get.
func (c *FieldCache) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fields = nil
	c.expiry = time.Time{}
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
