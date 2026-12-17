package cache

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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

func TestFieldCache_Get_servesFromCacheBeforeExpiry(t *testing.T) {
	fc := NewFieldCache(Config{})
	calls := 0
	fc.SetFetchFunc(func(string) ([]FieldMeta, error) {
		calls++
		return []FieldMeta{{Name: "cached", Type: "text"}}, nil
	})

	fields, err := fc.Get(t.Context())
	if err != nil || len(fields) != 1 {
		t.Fatalf("Get() = %v, %v; want one field", fields, err)
	}
	fields[0].Name = "modified by caller"
	assertField(t, fc, "cached")
	if calls != 1 {
		t.Errorf("field discovery calls = %d, want 1", calls)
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

	got, _ := fc.Get(t.Context())
	if len(got) != 2 {
		t.Errorf("expected 2 fields (max_entries=2), got %d", len(got))
	}
}

func TestFieldCache_Invalidate_clearsCache(t *testing.T) {
	fc := NewFieldCache(Config{TTL: 60 * time.Second, MaxEntries: 100})

	calls := 0
	fc.SetFetchFunc(func(_ string) ([]FieldMeta, error) {
		calls++
		return []FieldMeta{{Name: "field1", Type: "text"}}, nil
	})

	_, _ = fc.Get(t.Context())
	fc.Invalidate()
	_, _ = fc.Get(t.Context())

	if calls != 2 {
		t.Errorf("expected 2 fetch calls after invalidation, got %d", calls)
	}
}

func TestNewFieldCache_appliesDefaults(t *testing.T) {
	fc := NewFieldCache(Config{})
	if fc.ttl != 5*time.Minute {
		t.Errorf("expected default TTL 5m, got %v", fc.ttl)
	}
	if fc.maxEntries != 1000 {
		t.Errorf("expected default maxEntries 1000, got %d", fc.maxEntries)
	}
}

func TestFieldCache_Get_returnsStaleFieldsDuringRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fc := NewFieldCache(Config{VLURL: "http://victorialogs", TTL: time.Minute})
		refreshStarted := make(chan struct{})
		releaseRefresh := make(chan struct{})
		var calls atomic.Int32
		fc.httpClient.Transport = fieldNamesTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path != "/select/logsql/field_names" || req.URL.RawQuery != "query=%2A" {
				t.Errorf("unexpected field discovery request: %s", req.URL)
			}
			name := "old"
			if calls.Add(1) == 2 {
				close(refreshStarted)
				<-releaseRefresh
				name = "new"
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
				`{"values":[{"value":"` + name + `"}]}`))}, nil
		})
		assertField(t, fc, "old")
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := calls.Load(); got != 1 {
			t.Errorf("field discovery calls without Get = %d, want 1", got)
		}
		returned := make(chan struct{})
		release := sync.OnceFunc(func() { close(releaseRefresh) })
		defer func() {
			release()
			<-returned
		}()
		go func() {
			defer close(returned)
			assertField(t, fc, "old")
		}()
		<-refreshStarted
		synctest.Wait()
		select {
		case <-returned:
		default:
			t.Fatal("warm Get blocked while /field_names was pending")
		}
		parallelGets(func() { assertField(t, fc, "old") })
		if got := calls.Load(); got != 2 {
			t.Errorf("field discovery calls = %d, want 2", got)
		}
		release()
		synctest.Wait()
		assertField(t, fc, "new")
	})
}

type fieldNamesTransport func(*http.Request) (*http.Response, error)

func (f fieldNamesTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func assertField(t *testing.T, fc *FieldCache, name string) {
	t.Helper()
	fields, err := fc.Get(t.Context())
	if err != nil || len(fields) != 1 || fields[0].Name != name {
		t.Errorf("Get() = %v, %v; want field %q", fields, err, name)
	}
}

func TestFieldCache_Get_sharesInitialLoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fc := NewFieldCache(Config{})
		release := make(chan struct{})
		var calls atomic.Int32
		fc.SetFetchFunc(func(string) ([]FieldMeta, error) {
			calls.Add(1)
			<-release
			return []FieldMeta{{Name: "initial"}}, nil
		})
		finished := make(chan struct{})
		go func() {
			parallelGets(func() { assertField(t, fc, "initial") })
			close(finished)
		}()
		synctest.Wait()
		if got := calls.Load(); got != 1 {
			t.Errorf("initial field discovery calls = %d, want 1", got)
		}
		select {
		case <-finished:
			t.Error("cold Gets returned before the initial discovery finished")
		default:
		}
		close(release)
		<-finished
	})
}

func TestFieldCache_Get_cancelsIndividualWaiters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fc := NewFieldCache(Config{})
		release := make(chan struct{})
		var calls atomic.Int32
		fc.SetFetchFunc(func(string) ([]FieldMeta, error) {
			calls.Add(1)
			<-release
			return []FieldMeta{{Name: "initial"}}, nil
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first := make(chan error, 1)
		go func() {
			_, err := fc.Get(ctx)
			first <- err
		}()
		synctest.Wait()
		waiter, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		second := make(chan error, 1)
		go func() {
			_, err := fc.Get(waiter)
			second <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Errorf("first waiter error = %v", err)
		}
		if err := <-second; !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("second waiter error = %v", err)
		}
		if calls.Load() != 1 {
			t.Errorf("field discovery calls = %d, want 1", calls.Load())
		}
		close(release)
		assertField(t, fc, "initial")
		if calls.Load() != 1 {
			t.Errorf("refresh was repeated: %d calls", calls.Load())
		}
	})
}

func TestFieldCache_Get_retriesAfterBackoff(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ttl   time.Duration
		delay time.Duration
		value []FieldMeta
	}{
		{"cold", time.Minute, 10 * time.Second, nil},
		{"empty success", 5 * time.Second, 5 * time.Second, []FieldMeta{}},
		{"stale fields", time.Minute, 10 * time.Second, []FieldMeta{{Name: "old"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fc := NewFieldCache(Config{TTL: tc.ttl})
				fetchErr := errors.New("connection refused")
				calls := 0
				fc.SetFetchFunc(func(string) ([]FieldMeta, error) {
					calls++
					if tc.value != nil && calls == 1 {
						return tc.value, nil
					}
					return nil, fetchErr
				})

				wantCalls, wantErr := 1, fetchErr
				if tc.value != nil {
					wantCalls, wantErr = 2, nil
				}
				check := func() {
					fields, err := fc.Get(t.Context())
					if !slices.Equal(fields, tc.value) || !errors.Is(err, wantErr) {
						t.Errorf("Get() = %v, %v; want %v, %v", fields, err, tc.value, wantErr)
					}
				}
				if tc.value != nil {
					check()
					check()
					if calls != 1 {
						t.Errorf("fresh cache fetched %d times, want 1", calls)
					}
					time.Sleep(tc.ttl)
				}
				check()
				synctest.Wait()
				time.Sleep(tc.delay - time.Nanosecond)
				check()
				synctest.Wait()
				time.Sleep(time.Nanosecond)
				synctest.Wait()
				if calls != wantCalls {
					t.Errorf("calls before retry = %d, want %d", calls, wantCalls)
				}
				check()
				synctest.Wait()
				if calls != wantCalls+1 {
					t.Errorf("calls after backoff = %d, want %d", calls, wantCalls+1)
				}
			})
		})
	}
}

func TestFieldCache_Invalidate_discardsInFlightRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fc := NewFieldCache(Config{TTL: time.Minute})
		started := make(chan struct{})
		release := make(chan struct{})
		defer close(release)
		var calls atomic.Int32
		fc.SetFetchFunc(func(string) ([]FieldMeta, error) {
			switch calls.Add(1) {
			case 1:
				return []FieldMeta{{Name: "initial"}}, nil
			case 2:
				close(started)
				<-release
				return []FieldMeta{{Name: "invalidated"}}, nil
			default:
				return []FieldMeta{{Name: "current"}}, nil
			}
		})

		assertField(t, fc, "initial")
		time.Sleep(time.Minute)
		assertField(t, fc, "initial")
		<-started
		fc.Invalidate()
		assertField(t, fc, "current")

		release <- struct{}{}
		synctest.Wait()
		assertField(t, fc, "current")
		if got := calls.Load(); got != 3 {
			t.Errorf("field discovery calls = %d, want 3", got)
		}
	})
}

func parallelGets(get func()) {
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(get)
	}
	wg.Wait()
}
