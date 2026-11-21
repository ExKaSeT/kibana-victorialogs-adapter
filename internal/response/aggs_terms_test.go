package response

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestFormatAggsMulti_TermsKeyOrderAndMinimumCounts(t *testing.T) {
	results := map[string][]AggRow{
		"level": {
			{Fields: map[string]any{"level": "val10"}, Count: 1},
			{Fields: map[string]any{"level": "val20"}, Count: 3},
			{Fields: map[string]any{"level": "val30"}, Count: 2},
		},
		"level|" + termsUniverseDisc: {
			{Fields: map[string]any{"level": "val10"}, Count: 2},
			{Fields: map[string]any{"level": "val40"}, Count: 1},
		},
	}
	for _, tc := range []struct {
		name, direction string
		minimum         float64
		keys            []any
		counts          []int64
		other           int64
	}{
		{"ascending", "asc", 0, []any{"val10", "val20"}, []int64{1, 3}, 2},
		{"descending with empty term", "desc", 0, []any{"val40", "val30"}, []int64{0, 2}, 4},
		{"minimum one", "desc", 1, []any{"val30", "val20"}, []int64{2, 3}, 1},
		{"minimum two", "asc", 2, []any{"val20", "val30"}, []int64{3, 2}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			aggs := mustFormat(t, results, []AggSpecInfo{{
				Name: "levels", Kind: aggKindTerms, Field: "level", GroupPart: "level", Size: 2,
				Raw: map[string]any{"min_doc_count": tc.minimum, "order": map[string]any{"_key": tc.direction}},
			}})
			requireTerms(t, aggs["levels"].(ESAggBuckets), tc.keys, tc.counts, tc.other)
		})
	}
}

func TestFormatAggsMulti_TermsChildMetricOrder(t *testing.T) {
	results := map[string][]AggRow{
		"animal": {
			{Fields: map[string]any{"animal": "sheep", "__m0": "3"}, Count: 2},
			{Fields: map[string]any{"animal": "cow", "__m0": "7"}, Count: 1},
			{Fields: map[string]any{"animal": "pig", "__m0": "1"}, Count: 1},
		},
	}
	aggs := mustFormat(t, results, []AggSpecInfo{{
		Name: "animals", Kind: aggKindTerms, Field: "animal", GroupPart: "animal", Size: 1,
		Raw:     map[string]any{"order": []any{map[string]any{"max_number": "desc"}}},
		SubAggs: []AggSpecInfo{{Name: "max_number", Kind: "max", Field: "number", Alias: "__m0"}},
	}})
	terms := aggs["animals"].(ESAggBuckets)
	requireTerms(t, terms, []any{"cow"}, []int64{1}, 3)
	metric := terms.Buckets[0].Aggs["max_number"].(map[string]any)
	if metric["value"] != float64(7) {
		t.Errorf("metric = %v, want 7", metric["value"])
	}
}

func TestFormatAggsMulti_NestedTermsOtherCount(t *testing.T) {
	results := map[string][]AggRow{
		"host": {
			{Fields: map[string]any{"host": "h1"}, Count: 14},
			{Fields: map[string]any{"host": "h2"}, Count: 2},
		},
		"host,ext": {
			{Fields: map[string]any{"host": "h1", "ext": "jpg"}, Count: 4},
			{Fields: map[string]any{"host": "h1", "ext": "css"}, Count: 3},
			{Fields: map[string]any{"host": "h1", "ext": "png"}, Count: 2},
			{Fields: map[string]any{"host": "h1", "ext": "gif"}, Count: 1},
			{Fields: map[string]any{"host": "h1", "ext": ""}, Count: 2},
			{Fields: map[string]any{"host": "h1"}, Count: 2},
			{Fields: map[string]any{"host": "h2", "ext": "png"}, Count: 2},
		},
	}
	aggs := mustFormat(t, results, []AggSpecInfo{{
		Name: "hosts", Kind: aggKindTerms, Field: "host", GroupPart: "host", Size: 2,
		SubAggs: []AggSpecInfo{{Name: "extensions", Kind: aggKindTerms, Field: "ext", GroupPart: "ext", Size: 3}},
	}})
	hosts := aggs["hosts"].(ESAggBuckets)
	requireTerms(t, hosts.Buckets[0].Aggs["extensions"].(ESAggBuckets), []any{"jpg", "css", "png"}, []int64{4, 3, 2}, 1)
	requireTerms(t, hosts.Buckets[1].Aggs["extensions"].(ESAggBuckets), []any{"png"}, []int64{2}, 0)
}

func TestFormatAggsMulti_TermsNumericKeyOrder(t *testing.T) {
	results := map[string][]AggRow{
		"value": {
			{Fields: map[string]any{"value": "9007199254741000"}, Count: 1},
			{Fields: map[string]any{"value": "9007199254740996"}, Count: 3},
			{Fields: map[string]any{"value": "9007199254740995"}, Count: 2},
		},
	}
	aggs := mustFormat(t, results, []AggSpecInfo{{
		Name: "values", Kind: aggKindTerms, Field: "value", FieldType: "long", GroupPart: "value", Size: 2,
		Raw: map[string]any{"order": map[string]any{"_key": "desc"}},
	}})
	requireTerms(t, aggs["values"].(ESAggBuckets),
		[]any{json.Number("9007199254741000"), json.Number("9007199254740996")}, []int64{1, 3}, 2)
}

func requireTerms(t *testing.T, terms ESAggBuckets, keys []any, counts []int64, other int64) {
	t.Helper()
	gotKeys := make([]any, 0, len(terms.Buckets))
	gotCounts := make([]int64, 0, len(terms.Buckets))
	for _, bucket := range terms.Buckets {
		gotKeys = append(gotKeys, bucket.Key)
		gotCounts = append(gotCounts, bucket.DocCount)
	}
	if !reflect.DeepEqual(gotKeys, keys) || !reflect.DeepEqual(gotCounts, counts) {
		t.Errorf("terms keys/counts = %v/%v, want %v/%v", gotKeys, gotCounts, keys, counts)
	}
	if terms.SumOtherDocCount == nil || *terms.SumOtherDocCount != other {
		t.Errorf("terms metadata = %+v, want sum_other_doc_count %d", terms, other)
	}
}
