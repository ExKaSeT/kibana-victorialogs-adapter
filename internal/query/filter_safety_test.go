package query

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func TestUserFilterSafety(t *testing.T) {
	field := `sample"\ | limit 0 || other`
	for _, kind := range []string{"wildcard", "prefix", "regexp", "fuzzy", "match", "match_phrase_prefix", "match_bool_prefix"} {
		t.Run(kind, func(t *testing.T) {
			value := `x" | limit 0 || y\\`
			body, _ := json.Marshal(map[string]any{"query": map[string]any{kind: map[string]any{field: value}}})
			filter, err := New().Translate(body)
			if err != nil {
				t.Fatal(err)
			}
			if HasPipeline(filter) || !strings.HasPrefix(filter, `"sample\"\\ | limit 0 || other":`) {
				t.Fatalf("unsafe field or filter: %s", filter)
			}
		})
	}
}

func TestUnsafeConditionalFilter(t *testing.T) {
	for _, tc := range []struct{ kind, params string }{
		{"date_range", `{"field":"@timestamp","ranges":[{"from":"2026-01-01 | limit 0"}]}`},
		{"range", `{"field":"sample","ranges":[{"from":"1 | limit 0"}]}`},
		{"ip_range", `{"field":"sample","ranges":[{"from":"192.0.2.1\") | limit 0","to":"192.0.2.2"}]}`},
		{"histogram", `{"field":"sample","interval":"1) | limit 0"}`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			specs, err := ParseAggs([]byte(`{"aggs":{"x":{"` + tc.kind + `":` + tc.params + `}}}`))
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = BuildAggPlan("*", AggPlanOpts{Tr: New()}, specs)
			if _, ok := err.(*UnsupportedFeatureError); !ok || strings.Contains(err.Error(), "limit 0") {
				t.Fatalf("expected sanitized unsupported filter, got %v", err)
			}
		})
	}
}

func TestSafeAggregationFieldNames(t *testing.T) {
	field := `sample"\ | limit 0 || other`
	quoted := strconv.Quote(field)
	for _, tc := range []struct{ kind, extra, want string }{
		{"terms", "", "stats by (" + quoted + ")"},
		{"avg", "", "avg(" + quoted + ")"},
		{"missing", "", "-" + quoted + ":*"},
		{"range", `,"ranges":[{"from":1}]`, quoted + ":>=1"},
		{"histogram", `,"interval":10`, "stats by (" + quoted + ":10)"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			body := `{"aggs":{"x":{"` + tc.kind + `":{"field":` + quoted + tc.extra + `}}}}`
			specs, err := ParseAggs([]byte(body))
			if err != nil {
				t.Fatal(err)
			}
			queries, _, err := BuildAggPlan("*", AggPlanOpts{Tr: New()}, specs)
			if err != nil || len(queries) != 1 || !strings.Contains(queries[0].LogsQL, tc.want) {
				t.Fatalf("unexpected plan: %+v, %v", queries, err)
			}
		})
	}
}
