package proxy

import (
	"encoding/json"
	"reflect"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/response"
)

func TestLogOrderingPreservesNanosecondCursor(t *testing.T) {
	rows := []response.ESHit{
		{ID: "older", Source: map[string]any{"ts": "2018-10-29T12:12:12.123456788Z", "priority": "10"}},
		{ID: "small", Source: map[string]any{"ts": "2018-10-29T12:12:12.123456789Z", "priority": "2"}},
		{ID: "large", Source: map[string]any{"ts": "2018-10-29T12:12:12.123456789Z", "priority": "10"}},
	}
	page := logPage{
		size: 2,
		sort: []logSortField{{field: "ts", mappingType: "date_nanos", desc: true}, {field: "priority", mappingType: "long"}},
	}
	for _, cursor := range []json.RawMessage{[]byte(`1540815132123456789`), []byte(`"2018-10-29T12:12:12.123456789Z"`)} {
		page.after = []json.RawMessage{cursor, []byte(`2`)}
		hits, total, err := orderLogHits(page, scanLogTestHits(rows))
		if err != nil || total != 3 || len(hits) != 2 || hits[0].ID != "large" || hits[1].ID != "older" {
			t.Fatalf("cursor %s: got %+v total=%d err=%v", cursor, hits, total, err)
		}
		if want := []any{int64(1540815132123456789), json.Number("10")}; !reflect.DeepEqual(hits[0].Sort, want) {
			t.Errorf("cursor %s: sort=%v want=%v", cursor, hits[0].Sort, want)
		}
	}
}

func TestLogOrderingCollapseLimitsAfterChoosingGroupWinner(t *testing.T) {
	rows := []response.ESHit{
		{ID: "replaced", Source: map[string]any{"rank": "3", "group": "5"}},
		{ID: "offset", Source: map[string]any{"rank": "10", "group": "7"}},
		{ID: "other", Source: map[string]any{"rank": "5", "group": "8"}},
		{ID: "winner", Source: map[string]any{"rank": "8", "group": "5"}},
	}
	page := logPage{from: 1, size: 1, sort: []logSortField{{field: "rank", desc: true}}, collapse: "group", collapseType: "long"}
	hits, total, err := orderLogHits(page, scanLogTestHits(rows))
	if err != nil || total != 4 || len(hits) != 1 || hits[0].ID != "winner" {
		t.Fatalf("got %+v total=%d err=%v", hits, total, err)
	}
	if want := []any{json.Number("5")}; !reflect.DeepEqual(hits[0].Fields["group"], want) {
		t.Errorf("collapse fields=%v want=%v", hits[0].Fields, want)
	}
}

func TestLogOrderingDiscoveryCursorUsesStableDocumentKey(t *testing.T) {
	rows := []response.ESHit{
		{Index: "logs", ID: "a", Source: map[string]any{"@timestamp": "2026-01-04T00:00:03Z"}},
		{Index: "logs", ID: "b", Source: map[string]any{"@timestamp": "2026-01-04T00:00:03Z"}},
	}
	page := logPage{size: 1, sort: []logSortField{{field: "@timestamp", desc: true, format: "strict_date_optional_time"}, {field: "_doc", desc: true}}}
	first, total, err := orderLogHits(page, scanLogTestHits(rows))
	if err != nil || total != 2 || len(first) != 1 || first[0].Sort[0] != "2026-01-04T00:00:03.000Z" {
		t.Fatalf("first=%+v total=%d err=%v", first, total, err)
	}
	for _, key := range first[0].Sort {
		value, err := json.Marshal(key)
		if err != nil {
			t.Fatal(err)
		}
		page.after = append(page.after, value)
	}
	second, total, err := orderLogHits(page, scanLogTestHits([]response.ESHit{rows[1], rows[0]}))
	if err != nil || total != 2 || len(second) != 1 || second[0].ID == first[0].ID {
		t.Fatalf("second=%+v total=%d err=%v after=%v", second, total, err, page.after)
	}
}

func scanLogTestHits(rows []response.ESHit) func(func(response.ESHit) error) error {
	return func(visit func(response.ESHit) error) error {
		for _, row := range rows {
			if err := visit(row); err != nil {
				return err
			}
		}
		return nil
	}
}
