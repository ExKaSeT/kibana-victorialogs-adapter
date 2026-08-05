package cache

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseFieldsResponse_VictoriaLogsShape(t *testing.T) {
	// VictoriaLogs /select/logsql/field_names returns {"values":[{"value","hits"}]}.
	body := strings.NewReader(`{"values":[{"value":"_time","hits":9},{"value":"service","hits":9},{"value":"_msg","hits":9},{"value":"service","hits":9}]}`)
	fields, err := parseFieldsResponse(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	names := map[string]bool{}
	for _, f := range fields {
		names[f.Name] = true
	}
	for _, want := range []string{"_time", "service", "_msg"} {
		if !names[want] {
			t.Errorf("missing field %q in %v", want, fields)
		}
	}
	if len(fields) != 3 {
		t.Errorf("expected 3 deduped fields, got %d: %v", len(fields), fields)
	}
}

func TestFieldCache_Get_returnsCachedFieldsOnHit(t *testing.T) {
	fc := NewFieldCache(Config{TTL: 60 * time.Second, MaxEntries: 100})
	testFields := []FieldMeta{
		{Name: "level", Type: "keyword"},
		{Name: "message", Type: "text"},
	}
	fc.SetFetchFunc(func(_ string) ([]FieldMeta, error) {
		return testFields, nil
	})

	got, err := fc.Get()
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 fields, got %d", len(got))
	}
	if got[0].Name != "level" || got[1].Name != "message" {
		t.Errorf("unexpected fields: %v", got)
	}
}

func TestFieldCache_Get_servesFromCacheBeforeExpiry(t *testing.T) {
	fc := NewFieldCache(Config{TTL: 10 * time.Second, MaxEntries: 100})

	calls := 0
	fc.SetFetchFunc(func(_ string) ([]FieldMeta, error) {
		calls++
		return []FieldMeta{{Name: "field1", Type: "text"}}, nil
	})

	_, _ = fc.Get()
	_, _ = fc.Get()
	_, _ = fc.Get()

	if calls != 1 {
		t.Errorf("expected 1 fetch call, got %d", calls)
	}
}

func TestFieldCache_Get_refreshesAfterTTLExpiry(t *testing.T) {
	fc := NewFieldCache(Config{TTL: 50 * time.Millisecond, MaxEntries: 100})

	calls := 0
	fc.SetFetchFunc(func(_ string) ([]FieldMeta, error) {
		calls++
		return []FieldMeta{{Name: "field1", Type: "text"}}, nil
	})

	_, _ = fc.Get()
	time.Sleep(80 * time.Millisecond)
	_, _ = fc.Get()

	if calls != 2 {
		t.Errorf("expected 2 fetch calls after TTL expiry, got %d", calls)
	}
}

func TestFieldCache_Get_respectsMaxEntries(t *testing.T) {
	fc := NewFieldCache(Config{TTL: 60 * time.Second, MaxEntries: 2})

	fields := []FieldMeta{
		{Name: "a", Type: "text"},
		{Name: "b", Type: "keyword"},
		{Name: "c", Type: "long"},
	}
	fc.SetFetchFunc(func(_ string) ([]FieldMeta, error) {
		return fields, nil
	})

	got, _ := fc.Get()
	if len(got) != 2 {
		t.Errorf("expected 2 fields (max_entries=2), got %d", len(got))
	}
}

func TestFieldCache_Get_returnsStaleDataOnFetchError(t *testing.T) {
	fc := NewFieldCache(Config{TTL: 50 * time.Millisecond, MaxEntries: 100})

	first := true
	fc.SetFetchFunc(func(_ string) ([]FieldMeta, error) {
		if first {
			first = false
			return []FieldMeta{{Name: "stale", Type: "text"}}, nil
		}
		return nil, errors.New("connection refused")
	})

	_, _ = fc.Get()
	time.Sleep(80 * time.Millisecond)

	got, err := fc.Get()
	if err != nil {
		t.Fatalf("expected stale data returned on fetch error, got error: %v", err)
	}
	if len(got) != 1 || got[0].Name != "stale" {
		t.Errorf("expected stale field, got %v", got)
	}
}

func TestFieldCache_Get_returnsErrorWhenNoStaleData(t *testing.T) {
	fc := NewFieldCache(Config{TTL: 60 * time.Second, MaxEntries: 100})

	fc.SetFetchFunc(func(_ string) ([]FieldMeta, error) {
		return nil, errors.New("connection refused")
	})

	_, err := fc.Get()
	if err == nil {
		t.Fatal("expected error when no stale data and fetch fails")
	}
}

func TestFieldCache_Invalidate_clearsCache(t *testing.T) {
	fc := NewFieldCache(Config{TTL: 60 * time.Second, MaxEntries: 100})

	calls := 0
	fc.SetFetchFunc(func(_ string) ([]FieldMeta, error) {
		calls++
		return []FieldMeta{{Name: "field1", Type: "text"}}, nil
	})

	_, _ = fc.Get()
	fc.Invalidate()
	_, _ = fc.Get()

	if calls != 2 {
		t.Errorf("expected 2 fetch calls after invalidation, got %d", calls)
	}
}

func TestFieldCache_concurrentAccess(t *testing.T) {
	fc := NewFieldCache(Config{TTL: 100 * time.Millisecond, MaxEntries: 100})

	fc.SetFetchFunc(func(_ string) ([]FieldMeta, error) {
		return []FieldMeta{{Name: "concurrent", Type: "text"}}, nil
	})

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := fc.Get()
			if err != nil {
				t.Errorf("Get() error: %v", err)
				return
			}
			if len(got) != 1 {
				t.Errorf("expected 1 field, got %d", len(got))
			}
		}()
	}
	wg.Wait()
}

func TestNewFieldCache_appliesDefaults(t *testing.T) {
	fc := NewFieldCache(Config{})
	if fc.ttl != 60*time.Second {
		t.Errorf("expected default TTL 60s, got %v", fc.ttl)
	}
	if fc.maxEntries != 1000 {
		t.Errorf("expected default maxEntries 1000, got %d", fc.maxEntries)
	}
}
