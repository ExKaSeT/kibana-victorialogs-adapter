package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
)

func TestDiscoverTimePageBoundsVictoriaLogsHits(t *testing.T) {
	const search = `{"size":3,"track_total_hits":false,"sort":[{"@timestamp":{"order":"desc","format":"strict_date_optional_time"}},{"_doc":"desc"}]}`
	for _, matches := range []int{50, 500} {
		t.Run(fmt.Sprint(matches), func(t *testing.T) {
			vl := &sizeVL{}
			for i := matches; i > 0; i-- {
				vl.hits = append(vl.hits, fmt.Sprintf(`{"_time":"2026-07-03T00:00:00.%03dZ","_id":"row-%d"}`, i, i))
			}
			p := newSearchProxy(vl)
			request := httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(search))
			out := p.executeSearch(request, []byte(search), "logs")
			if out.status != http.StatusOK || len(out.resp.Hits.Hits) != 3 {
				t.Fatalf("unexpected page: %+v", out)
			}
			for i, hit := range out.resp.Hits.Hits {
				if want := fmt.Sprintf("row-%d", matches-i); hit.ID != want {
					t.Errorf("hit %d = %q, want %q", i, hit.ID, want)
				}
			}
			if len(vl.limits) != 1 || vl.limits[0] != 4 {
				t.Fatalf("VictoriaLogs row limits = %v, want one query for size plus lookahead (4)", vl.limits)
			}
		})
	}
}

func TestDiscoverOldNewBoundsVictoriaLogsHits(t *testing.T) {
	const search = `{"size":3,"track_total_hits":false,"sort":[{"@timestamp":{"order":"asc","format":"strict_date_optional_time"}},{"_doc":"asc"}]}`
	vl := &sizeVL{}
	for i := 1; i <= 500; i++ {
		vl.hits = append(vl.hits, fmt.Sprintf(`{"_time":"2026-07-03T00:00:00.%03dZ","_id":"row-%d"}`, i, i))
	}
	p := newSearchProxy(vl)
	request := httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(search))
	out := p.executeSearch(request, []byte(search), "logs")
	if out.status != http.StatusOK || len(out.resp.Hits.Hits) != 3 {
		t.Fatalf("unexpected page: %+v", out)
	}
	for i, hit := range out.resp.Hits.Hits {
		if want := fmt.Sprintf("row-%d", i+1); hit.ID != want {
			t.Errorf("hit %d = %q, want %q", i, hit.ID, want)
		}
	}
	if len(vl.limits) != 1 || vl.limits[0] != 4 || !strings.Contains(vl.queries[0], "sort by (_time asc)") {
		t.Fatalf("VictoriaLogs requests = %v, limits = %v, want one ascending query with limit 4", vl.queries, vl.limits)
	}
}

func TestDiscoverTimePageKeepsMillisecondTies(t *testing.T) {
	for _, direction := range []string{"desc", "asc"} {
		t.Run(direction, func(t *testing.T) {
			checkDiscoverMillisecondTies(t, direction == "desc")
		})
	}
}

func checkDiscoverMillisecondTies(t *testing.T, desc bool) {
	t.Helper()
	windowStart := time.Date(2026, 7, 3, 0, 0, 0, 0, time.UTC)
	vl := &timePageTestVL{timestamps: []time.Time{
		windowStart.Add(2 * time.Millisecond),
		windowStart.Add(1900 * time.Microsecond),
		windowStart.Add(1800 * time.Microsecond),
		windowStart.Add(1700 * time.Microsecond),
		windowStart.Add(1600 * time.Microsecond),
		windowStart.Add(time.Millisecond),
		windowStart,
	}}
	p := newSearchProxy(vl)
	window := query.TimeRange{Start: windowStart, End: windowStart.Add(3 * time.Millisecond)}
	page := logPage{size: 2, sort: []logSortField{
		{field: "@timestamp", desc: desc, mappingType: "date", format: "strict_date_optional_time"},
		{field: "_doc", desc: desc},
	}}
	seen := map[string]bool{}
	body, err := vl.Query(context.Background(), "*", window.Start, window.End, 0)
	if err != nil {
		t.Fatal(err)
	}
	var rows []response.ESHit
	err = response.ScanHits(body, "logs", func(hit response.ESHit) error {
		rows = append(rows, hit)
		return nil
	})
	body.Close()
	if err != nil {
		t.Fatal(err)
	}
	for {
		want, _, err := orderLogHits(page, scanLogTestHits(rows))
		if err != nil {
			t.Fatal(err)
		}
		selection, err := discoverTimePage(page)
		if err != nil {
			t.Fatal(err)
		}
		got, err := p.fetchDiscoverTimePage(context.Background(), "*", window, page, "logs", selection)
		if err != nil {
			t.Fatal(err)
		}
		if want == nil {
			want = []response.ESHit{}
		}
		wantJSON, _ := json.Marshal(want)
		gotJSON, _ := json.Marshal(got.Hits.Hits)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("page = %s, want %s", gotJSON, wantJSON)
		}
		if len(got.Hits.Hits) == 0 {
			break
		}
		for _, hit := range got.Hits.Hits {
			if seen[hit.ID] {
				t.Fatalf("repeated hit %s", hit.ID)
			}
			seen[hit.ID] = true
		}
		cursor, _ := json.Marshal(got.Hits.Hits[len(got.Hits.Hits)-1].Sort)
		if err := json.Unmarshal(cursor, &page.after); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != len(vl.timestamps) {
		t.Errorf("saw %d hits, want %d", len(seen), len(vl.timestamps))
	}
}

type timePageTestVL struct {
	timestamps []time.Time
}

func (v *timePageTestVL) Query(_ context.Context, logsQL string, start, end time.Time, limit int) (io.ReadCloser, error) {
	var body strings.Builder
	rows := 0
	indices := make([]int, len(v.timestamps))
	for i := range indices {
		indices[i] = i
	}
	if strings.Contains(logsQL, "sort by (_time asc)") {
		slices.Reverse(indices)
	}
	for _, i := range indices {
		ts := v.timestamps[i]
		if ts.Before(start) || (!end.IsZero() && !ts.Before(end)) {
			continue
		}
		if limit > 0 && rows == limit {
			break
		}
		fmt.Fprintf(&body, "{\"_time\":%q,\"_id\":\"row-%d\"}\n", ts.Format(time.RFC3339Nano), i)
		rows++
	}
	return io.NopCloser(strings.NewReader(body.String())), nil
}
