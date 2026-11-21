package response

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

// --- Format (formatter.go) ---

func TestFormat(t *testing.T) {
	cases := []struct {
		name      string
		ndjson    string
		index     string
		wantHits  int
		wantErr   bool
		checkFunc func(t *testing.T, resp *ESSearchResponse)
	}{
		{
			name:     "single hit",
			ndjson:   `{"_time":"2026-04-14T00:00:00Z","level":"info","message":"hello"}` + "\n",
			index:    "logs",
			wantHits: 1,
			checkFunc: func(t *testing.T, resp *ESSearchResponse) {
				hit := resp.Hits.Hits[0]
				if hit.Index != "logs" {
					t.Errorf("Index = %q, want logs", hit.Index)
				}
				if ts := hit.Source["@timestamp"]; ts != "2026-04-14T00:00:00Z" {
					t.Errorf("@timestamp = %v, want 2026-04-14T00:00:00Z", ts)
				}
				if _, ok := hit.Source["_time"]; ok {
					t.Error("_time should be removed from source")
				}
				if hit.Score != 1.0 {
					t.Errorf("Score = %f, want 1.0", hit.Score)
				}
				if hit.ID == "" {
					t.Error("ID should not be empty")
				}
				if resp.Hits.MaxScore != 1.0 {
					t.Errorf("MaxScore = %f, want 1.0", resp.Hits.MaxScore)
				}
			},
		},
		{
			name:     "multiple hits",
			ndjson:   `{"_time":"2026-04-14T00:00:00Z","level":"info"}` + "\n" + `{"_time":"2026-04-14T00:01:00Z","level":"error"}` + "\n",
			index:    "logs",
			wantHits: 2,
			checkFunc: func(t *testing.T, resp *ESSearchResponse) {
				if resp.Hits.Hits[0].ID == resp.Hits.Hits[1].ID {
					t.Error("different hits should have different IDs")
				}
			},
		},
		{
			name:     "empty input",
			ndjson:   "",
			index:    "logs",
			wantHits: 0,
			checkFunc: func(t *testing.T, resp *ESSearchResponse) {
				if resp.Hits.MaxScore != 0.0 {
					t.Errorf("MaxScore = %f, want 0.0", resp.Hits.MaxScore)
				}
				if resp.Hits.Total.Relation != "eq" {
					t.Errorf("Relation = %q, want eq", resp.Hits.Total.Relation)
				}
			},
		},
		{
			name:     "custom index",
			ndjson:   `{"_time":"2026-04-14T00:00:00Z","msg":"test"}` + "\n",
			index:    "logs-app-*",
			wantHits: 1,
			checkFunc: func(t *testing.T, resp *ESSearchResponse) {
				if resp.Hits.Hits[0].Index != "logs-app-*" {
					t.Errorf("Index = %q, want logs-app-*", resp.Hits.Hits[0].Index)
				}
			},
		},
		{
			name:     "empty index defaults to logs",
			ndjson:   `{"_time":"2026-04-14T00:00:00Z","msg":"test"}` + "\n",
			index:    "",
			wantHits: 1,
			checkFunc: func(t *testing.T, resp *ESSearchResponse) {
				if resp.Hits.Hits[0].Index != "logs" {
					t.Errorf("Index = %q, want logs", resp.Hits.Hits[0].Index)
				}
			},
		},
		{
			name:     "blank lines skipped",
			ndjson:   "\n" + `{"_time":"2026-04-14T00:00:00Z","msg":"test"}` + "\n\n",
			index:    "logs",
			wantHits: 1,
		},
		{
			name:    "invalid json line returns error",
			ndjson:  "not-json\n",
			index:   "logs",
			wantErr: true,
		},
		{
			name:     "deterministic ids",
			ndjson:   `{"_time":"2026-04-14T00:00:00Z","message":"hello"}` + "\n",
			index:    "logs",
			wantHits: 1,
			checkFunc: func(t *testing.T, resp *ESSearchResponse) {
				// Verify JSON round-trip produces valid ES structure
				out, err := json.Marshal(resp)
				if err != nil {
					t.Fatalf("marshal error: %v", err)
				}
				var m map[string]any
				if err := json.Unmarshal(out, &m); err != nil {
					t.Fatalf("output not valid JSON: %v", err)
				}
				for _, key := range []string{"took", "timed_out", "_shards", "hits"} {
					if _, ok := m[key]; !ok {
						t.Errorf("missing %q field in response", key)
					}
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := Format(strings.NewReader(tc.ndjson), tc.index)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Format() error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if resp.Hits.Total.Value != tc.wantHits {
				t.Errorf("Total.Value = %d, want %d", resp.Hits.Total.Value, tc.wantHits)
			}
			if len(resp.Hits.Hits) != tc.wantHits {
				t.Errorf("len(Hits) = %d, want %d", len(resp.Hits.Hits), tc.wantHits)
			}
			if resp.TimedOut {
				t.Error("TimedOut should be false")
			}
			if resp.Shards.Total != 1 || resp.Shards.Successful != 1 {
				t.Errorf("Shards = %+v, want {Total:1, Successful:1}", resp.Shards)
			}
			if tc.checkFunc != nil {
				tc.checkFunc(t, resp)
			}
		})
	}
}

func TestHitIdentityInFormatAndStream(t *testing.T) {
	ndjson := `{"_id":"source-007","id":"business-id","event_id":"event-id","_time":"2026-04-14T00:00:00.123456789Z"}` + "\n" +
		`{"id":"business-id","event_id":"event-id"}` + "\n" + `{"event_id":"event-id","id":"business-id"}` + "\n"
	buffered, err := Format(strings.NewReader(ndjson), "logs")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	count, err := StreamSearch(&out, strings.NewReader(ndjson), "logs", nil)
	if err != nil || count != 3 {
		t.Fatalf("streamed %d hits, err = %v", count, err)
	}
	var streamed ESSearchResponse
	if err := json.Unmarshal(out.Bytes(), &streamed); err != nil {
		t.Fatal(err)
	}
	hits := buffered.Hits.Hits
	if len(hits) != 3 || !reflect.DeepEqual(hits, streamed.Hits.Hits) {
		t.Fatalf("identity mismatch: buffered = %+v, streamed = %+v", hits, streamed.Hits.Hits)
	}
	if hit := hits[0]; hit.ID != "source-007" || hit.Source["id"] != "business-id" || hit.Source["event_id"] != "event-id" || hit.Source["@timestamp"] != "2026-04-14T00:00:00.123456789Z" {
		t.Fatalf("explicit identity or source changed: %+v", hit)
	}
	if _, exposed := hits[0].Source["_id"]; exposed {
		t.Fatal("reserved _id leaked into _source")
	}
	if hits[1].ID != hits[2].ID || len(hits[1].ID) != idHexLen {
		t.Fatalf("generated IDs are unstable or replaced by a business field: %q and %q", hits[1].ID, hits[2].ID)
	}
}

func TestScanHitsStopsOnVisitorError(t *testing.T) {
	sentinel := errors.New("stop")
	err := ScanHits(strings.NewReader(`{"_id":"first"}`+"\nnot-json\n"), "", func(hit ESHit) error {
		if hit.ID != "first" || hit.Index != "logs" {
			t.Fatalf("unexpected hit: %+v", hit)
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("ScanHits returned %v, want visitor error", err)
	}
}

// --- StreamSearch (stream.go) ---

func TestStreamSearch(t *testing.T) {
	ndjson := `{"_time":"2026-06-26T01:00:00Z","service":"checkout","level":"info"}` + "\n" +
		`{"_time":"2026-06-26T01:00:01Z","service":"payment","level":"error"}` + "\n"

	var buf bytes.Buffer
	total := &ESTotal{Value: 42, Relation: "eq"}
	n, err := StreamSearch(&buf, strings.NewReader(ndjson), "myindex", total)
	if err != nil {
		t.Fatalf("StreamSearch() error = %v", err)
	}
	if n != 2 {
		t.Errorf("StreamSearch() streamed = %d, want 2", n)
	}

	var resp ESSearchResponse
	if err := json.Unmarshal(buf.Bytes(), &resp); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, buf.String())
	}
	if resp.Hits.Total.Value != 42 || resp.Hits.Total.Relation != "eq" {
		t.Errorf("total = %+v, want {42 eq}", resp.Hits.Total)
	}
	if resp.Hits.MaxScore != 1 {
		t.Errorf("max_score = %v, want 1", resp.Hits.MaxScore)
	}
	if len(resp.Hits.Hits) != 2 {
		t.Fatalf("hits = %d, want 2", len(resp.Hits.Hits))
	}
	first := resp.Hits.Hits[0]
	if first.Index != "myindex" {
		t.Errorf("hit index = %q, want myindex", first.Index)
	}
	if first.Source["@timestamp"] != "2026-06-26T01:00:00Z" {
		t.Errorf("@timestamp = %v, want remapped _time", first.Source["@timestamp"])
	}
	if _, ok := first.Source["_time"]; ok {
		t.Error("_time should be remapped to @timestamp, not kept")
	}
	if first.ID == "" {
		t.Error("hit _id must be generated")
	}
	if resp.Shards.Total != 1 || resp.Shards.Successful != 1 {
		t.Errorf("shards = %+v, want total=1 successful=1", resp.Shards)
	}
}

func TestStreamSearchEmpty(t *testing.T) {
	var buf bytes.Buffer
	n, err := StreamSearch(&buf, strings.NewReader(""), "logs", &ESTotal{Value: 0, Relation: "eq"})
	if err != nil {
		t.Fatalf("StreamSearch() error = %v", err)
	}
	if n != 0 {
		t.Errorf("streamed = %d, want 0", n)
	}
	var resp ESSearchResponse
	if err := json.Unmarshal(buf.Bytes(), &resp); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, buf.String())
	}
	if len(resp.Hits.Hits) != 0 {
		t.Errorf("hits = %d, want 0", len(resp.Hits.Hits))
	}
	if resp.Hits.MaxScore != 0 {
		t.Errorf("max_score = %v, want 0 for no hits", resp.Hits.MaxScore)
	}
}

func TestStreamSearchOmitsTotalWhenNil(t *testing.T) {
	var buf bytes.Buffer
	if _, err := StreamSearch(&buf, strings.NewReader(`{"msg":"a"}`+"\n"), "logs", nil); err != nil {
		t.Fatalf("StreamSearch() error = %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(buf.Bytes(), &raw); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, buf.String())
	}
	hits, ok := raw["hits"].(map[string]any)
	if !ok {
		t.Fatalf("hits object missing: %s", buf.String())
	}
	if _, present := hits["total"]; present {
		t.Error("total must be omitted when tracking is disabled")
	}
}

func TestStreamSearchInvalidLine(t *testing.T) {
	var buf bytes.Buffer
	_, err := StreamSearch(&buf, strings.NewReader("not-json\n"), "logs", nil)
	if err == nil {
		t.Fatal("StreamSearch() expected error for invalid NDJSON line")
	}
}

// --- ScrollStore (scroll.go) ---

func TestScrollStore(t *testing.T) {
	s := NewScrollStore(50 * time.Millisecond)

	ctx := s.New("foo", time.Time{}, time.Time{}, 0)
	if ctx.ID == "" {
		t.Fatal("missing ID")
	}
	if got := s.Get(ctx.ID); got == nil {
		t.Fatal("Get within TTL failed")
	}

	time.Sleep(70 * time.Millisecond)
	if got := s.Get(ctx.ID); got != nil {
		t.Fatal("Get after TTL should return nil")
	}
}

// --- pipeline aggregations (pipeline.go) ---

func TestPipelineAggs(t *testing.T) {
	series := []float64{10, 20, 15, 30}
	cases := []struct {
		name string
		spec PipeSpec
		want []float64
	}{
		{"derivative", PipeSpec{Kind: "derivative"}, []float64{0, 10, -5, 15}},
		{"cumulative_sum", PipeSpec{Kind: "cumulative_sum"}, []float64{10, 30, 45, 75}},
		{"moving_avg_w2", PipeSpec{Kind: "moving_avg", Window: 2}, []float64{10, 15, 17.5, 22.5}},
		{"serial_diff_lag1", PipeSpec{Kind: "serial_diff", Lag: 1}, []float64{0, 10, -5, 15}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := applyPipelineSeries(c.spec, series)
			if !floatsEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}

	reductions := []struct {
		kind string
		want float64
	}{
		{"avg_bucket", 18.75},
		{"sum_bucket", 75},
		{"min_bucket", 10},
		{"max_bucket", 30},
	}
	for _, c := range reductions {
		got := reducePipeline(PipeSpec{Kind: c.kind}, series)
		if math.Abs(toFloat(got)-c.want) > 1e-9 {
			t.Errorf("%s = %v, want %v", c.kind, got, c.want)
		}
	}
}

func floatsEqual(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Abs(a[i]-b[i]) > 1e-9 {
			return false
		}
	}
	return true
}
