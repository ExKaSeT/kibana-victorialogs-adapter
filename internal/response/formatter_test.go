package response

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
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

func TestHitIdentityInFormat(t *testing.T) {
	ndjson := `{"_id":"source-007","id":"business-id","event_id":"event-id","_time":"2026-04-14T00:00:00.123456789Z"}` + "\n" +
		`{"id":"business-id","event_id":"event-id"}` + "\n" + `{"event_id":"event-id","id":"business-id"}` + "\n"
	buffered, err := Format(strings.NewReader(ndjson), "logs")
	if err != nil {
		t.Fatal(err)
	}
	hits := buffered.Hits.Hits
	if len(hits) != 3 {
		t.Fatalf("got %d hits, want 3", len(hits))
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
			got := (&aggFormatter{ctx: t.Context()}).applyPipelineSeries(c.spec, series)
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
		got := (&aggFormatter{ctx: t.Context()}).reducePipeline(PipeSpec{Kind: c.kind}, series)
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
