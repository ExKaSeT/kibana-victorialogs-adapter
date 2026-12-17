package response

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCompositePageExpandsArraysAndCountsEachDocumentOnce(t *testing.T) {
	rows := []AggRow{
		{Fields: map[string]any{"num": "[2,10,2]", "label": `["a","b","a"]`}, Count: 1},
		{Fields: map[string]any{"num": "2", "label": "b"}, Count: 1},
		{Fields: map[string]any{"num": "0"}, Count: 3},
		{Fields: map[string]any{"num": "[]", "label": "a"}, Count: 1},
	}
	spec := AggSpecInfo{
		Size: 3, CompositeTypes: map[string]string{"num": "long", "label": "keyword"},
		Raw: map[string]any{"sources": []any{
			map[string]any{"n": map[string]any{"terms": map[string]any{"field": "num"}}},
			map[string]any{"l": map[string]any{"terms": map[string]any{"field": "label", "order": "desc"}}},
		}},
	}
	first := (&aggFormatter{ctx: t.Context()}).formatCompositePage(rows, spec)
	want := []map[string]any{
		{"key": map[string]any{"n": int64(2), "l": "b"}, "doc_count": int64(2)},
		{"key": map[string]any{"n": int64(2), "l": "a"}, "doc_count": int64(1)},
		{"key": map[string]any{"n": int64(10), "l": "b"}, "doc_count": int64(1)},
	}
	if !reflect.DeepEqual(first["buckets"], want) {
		t.Fatalf("first page = %#v, want %#v", first["buckets"], want)
	}
	spec.Raw["after"] = map[string]any{"n": json.Number("10"), "l": "b"}
	second := (&aggFormatter{ctx: t.Context()}).formatCompositePage(rows, spec)
	want = []map[string]any{{"key": map[string]any{"n": int64(10), "l": "a"}, "doc_count": int64(1)}}
	if !reflect.DeepEqual(second["buckets"], want) {
		t.Fatalf("second page = %#v, want %#v", second["buckets"], want)
	}
}

func TestCompositePagePreservesLongCursorAndMissingOrder(t *testing.T) {
	spec := AggSpecInfo{
		Size: 2, CompositeTypes: map[string]string{"num": "long"},
		Raw: map[string]any{"sources": []any{
			map[string]any{"n": map[string]any{"terms": map[string]any{
				"field": "num", "missing_bucket": true, "missing_order": "last",
			}}},
		}, "after": map[string]any{"n": json.Number("9007199254740992")}},
	}
	page := (&aggFormatter{ctx: t.Context()}).formatCompositePage([]AggRow{
		{Fields: map[string]any{"num": "[9007199254740992,9007199254740993]"}, Count: 2},
		{Fields: map[string]any{}, Count: 3},
	}, spec)
	want := []map[string]any{
		{"key": map[string]any{"n": int64(9007199254740993)}, "doc_count": int64(2)},
		{"key": map[string]any{"n": nil}, "doc_count": int64(3)},
	}
	if !reflect.DeepEqual(page["buckets"], want) {
		t.Fatalf("page = %#v, want %#v", page["buckets"], want)
	}
}
