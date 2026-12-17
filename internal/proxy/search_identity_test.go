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
)

// Exercise real formatting and the JSON cursor boundary together. The expected
// IDs and their order are pinned independently of the current hash functions.
func TestSearchAfterMixedIdentitiesAtSameTimestamp(t *testing.T) {
	ts := time.Date(2026, 7, 3, 0, 0, 0, 0, time.UTC)
	rows := []pagingRow{
		{ts, `{"_time":"2026-07-03T00:00:00Z","title":"alpha"}`},
		{ts, `{"_time":"2026-07-03T00:00:00Z","_id":"assigned-b","title":"alpha"}`},
		{ts, `{"title":"gamma","_time":"2026-07-03T00:00:00Z"}`},
		{ts, `{"_time":"2026-07-03T00:00:00Z","_id":"assigned-a","title":"alpha"}`},
		{ts, `{"title":"beta","_time":"2026-07-03T00:00:00Z"}`},
	}
	for _, direction := range []string{"asc", "desc"} {
		t.Run(direction, func(t *testing.T) {
			want := []string{"4b15401224dfed60", "c8171b496e914e01", "3968bd72563b8362", "assigned-a", "assigned-b"}
			if direction == "desc" {
				slices.Reverse(want)
			}
			vl := &pagingVL{rows: slices.Clone(rows)}
			p, _ := newTestProxy(t)
			p.vl = vl
			cursor := ""
			for _, size := range []int{2, 2, 1, 0} {
				slices.Reverse(vl.rows) // Backend ordering of tied documents is unspecified.
				page := mixedIdentityPage(t, p, direction, cursor)
				if len(page) != size {
					t.Fatalf("got %d hits, want %d", len(page), size)
				}
				for _, hit := range page {
					if hit.ID != want[0] || len(hit.Sort) == 0 {
						t.Fatalf("got %+v, want %s and a cursor", hit, want[0])
					}
					cursor = `,"search_after":` + string(hit.Sort)
					want = want[1:]
				}
			}
		})
	}
}

type identityHit struct {
	ID   string          `json:"_id"`
	Sort json.RawMessage `json:"sort"`
}

func mixedIdentityPage(t *testing.T, p *Proxy, direction, cursor string) []identityHit {
	t.Helper()
	body := fmt.Sprintf(`{"size":2,"track_total_hits":false,"sort":[{"@timestamp":{"order":%q,"format":"strict_date_optional_time"}},{"_doc":%q}]%s}`, direction, direction, cursor)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
	var result struct{ Hits struct{ Hits []identityHit } }
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil {
		t.Fatalf("page %d: %s", rec.Code, rec.Body)
	}
	return result.Hits.Hits
}

// The fixture applies VictoriaLogs time bounds and the requested limit.
type pagingVL struct {
	rows []pagingRow
}

type pagingRow struct {
	t      time.Time
	ndjson string
}

func (m *pagingVL) Query(_ context.Context, logsql string, start, end time.Time, limit int) (io.ReadCloser, error) {
	var selected []string
	for _, row := range m.rows {
		if !start.IsZero() && row.t.Before(start) {
			continue
		}
		if !end.IsZero() && !row.t.Before(end) {
			continue
		}
		selected = append(selected, row.ndjson)
		if limit > 0 && len(selected) >= limit {
			break
		}
	}
	if len(selected) == 0 {
		return io.NopCloser(strings.NewReader("")), nil
	}
	if strings.HasSuffix(logsql, " | stats count() as count") {
		return io.NopCloser(strings.NewReader(fmt.Sprintf(`{"count":%d}`, len(selected)))), nil
	}
	return io.NopCloser(strings.NewReader(strings.Join(selected, "\n") + "\n")), nil
}
