package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLogTotalWireContract(t *testing.T) {
	for _, route := range []string{"_search", "_async_search", "_msearch"} {
		for _, tc := range []struct {
			name, options, track, url, wantTotal string
			matches, hits, calls                 int
		}{
			{"empty", `"size":2`, `false`, "", "", 0, 0, 1},
			{"full", `"size":2`, `false`, "", "", 5, 2, 1},
			{"size zero", `"size":0`, `false`, "", "", 5, 0, 0},
			{"sorted", `"size":2,"sort":[{"@timestamp":"desc"},{"_doc":"desc"}]`, `false`, "", "", 5, 2, 1},
			{"integer disabled", `"size":2`, `false`, "?rest_total_hits_as_int=true", "-1", 5, 2, 1},
			{"integer disabled size zero", `"size":0`, `false`, "?rest_total_hits_as_int=true", "-1", 5, 0, 0},
			{"integer disabled empty", `"size":2`, `false`, "?rest_total_hits_as_int=true", "-1", 0, 0, 1},
			{"explicit exact", `"size":2`, `true`, "", `{"value":5,"relation":"eq"}`, 5, 2, 2},
			{"numeric threshold", `"size":2`, `1`, "", `{"value":5,"relation":"eq"}`, 5, 2, 2},
			{"default", `"size":2`, "", "", `{"value":5,"relation":"eq"}`, 5, 2, 2},
			{"integer exact", `"size":0`, `true`, "?rest_total_hits_as_int=true", "5", 5, 0, 1},
			{"match none", `"size":2,"query":{"match_none":{}}`, `false`, "", "", 5, 0, 0},
			{"URL disabled", `"size":2`, "", "?track_total_hits=false", "", 5, 2, 1},
			{"URL disabled overrides body", `"size":2`, "true", "?track_total_hits=false", "", 5, 2, 1},
			{"URL exact overrides body", `"size":2`, "false", "?track_total_hits=true", `{"value":5,"relation":"eq"}`, 5, 2, 2},
			{"URL numeric overrides body", `"size":2`, "false", "?track_total_hits=1", `{"value":5,"relation":"eq"}`, 5, 2, 2},
		} {
			if route == "_msearch" && strings.HasPrefix(tc.name, "URL") {
				continue
			}
			t.Run(route+"/"+tc.name, func(t *testing.T) {
				vl := &totalContractVL{}
				for i := tc.matches; i > 0; i-- {
					vl.timestamps = append(vl.timestamps, time.Unix(int64(i), 0).UTC())
				}
				p := newSearchProxy(vl)
				body := "{" + tc.options
				if tc.track != "" {
					body += `,"track_total_hits":` + tc.track
				}
				body += "}"
				got := requestTotalWireHits(t, p, route, tc.url, body)
				if string(got.Total) != tc.wantTotal || len(got.Hits) != tc.hits || vl.calls != tc.calls {
					t.Errorf("total=%s, hits=%d, backend calls=%d; want total=%q, hits=%d, calls=%d", got.Total, len(got.Hits), vl.calls, tc.wantTotal, tc.hits, tc.calls)
				}
				if tc.name == "sorted" && len(got.Hits) == 2 {
					body = strings.TrimSuffix(body, "}") + `,"search_after":` + string(got.Hits[1].Sort) + `}`
					next := requestTotalWireHits(t, p, route, tc.url, body)
					if next.Total != nil || len(next.Hits) != 2 || next.Hits[0].ID != "row-2" || next.Hits[1].ID != "row-3" || vl.calls != 3 {
						t.Errorf("subsequent page: %+v, cumulative calls=%d", next, vl.calls)
					}
				}
			})
		}
	}
}

type totalWireHits struct {
	Total json.RawMessage
	Hits  []struct {
		ID   string `json:"_id"`
		Sort json.RawMessage
	}
}

func requestTotalWireHits(t *testing.T, p *Proxy, route, url, body string) *totalWireHits {
	t.Helper()
	if route == "_msearch" {
		body = "{}\n" + body + "\n"
	}
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/"+route+url, strings.NewReader(body)))
	var envelope struct {
		Hits      *totalWireHits
		Response  struct{ Hits *totalWireHits }
		Responses []struct{ Hits *totalWireHits }
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &envelope) != nil {
		t.Fatalf("response=%d %s", rec.Code, rec.Body)
	}
	hits := envelope.Hits
	switch route {
	case "_async_search":
		hits = envelope.Response.Hits
	case "_msearch":
		if len(envelope.Responses) != 1 {
			t.Fatalf("batch: %s", rec.Body)
		}
		hits = envelope.Responses[0].Hits
	}
	if hits == nil || hits.Hits == nil {
		t.Fatalf("missing hits: %s", rec.Body)
	}
	return hits
}

type totalContractVL struct {
	timePageTestVL
	calls int
}

func (v *totalContractVL) Query(ctx context.Context, logsQL string, start, end time.Time, limit int) (io.ReadCloser, error) {
	v.calls++
	if strings.Contains(logsQL, "stats count() as count") {
		return io.NopCloser(strings.NewReader(fmt.Sprintf(`{"count":"%d"}`, len(v.timestamps)) + "\n")), nil
	}
	return v.timePageTestVL.Query(ctx, logsQL, start, end, limit)
}
