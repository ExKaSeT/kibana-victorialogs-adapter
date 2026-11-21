package query

import (
	"errors"
	"fmt"
	"testing"
)

func TestBoolMinimumShouldMatch(t *testing.T) {
	tr := New()
	tests := []struct {
		name, body, want string
		empty            bool
	}{
		{
			name: "pure should still requires a match when minimum is zero",
			body: `{"query":{"bool":{"minimum_should_match":0,"should":[{"term":{"a":"x"}},{"term":{"a":"y"}}]}}}`,
			want: "a:x OR a:y",
		},
		{
			name: "required plus optional impossible",
			body: `{"query":{"bool":{"must":[{"term":{"a":"x"}}],"should":[{"bool":{"minimum_should_match":2,"should":[{"term":{"a":"y"}}]}}]}}}`,
			want: "a:x",
		},
		{
			name:  "explicit threshold remains above clause count",
			body:  `{"query":{"bool":{"filter":[{"term":{"a":"x"}}],"minimum_should_match":2,"should":[{"term":{"a":"y"}}]}}}`,
			empty: true,
		},
		{
			name:  "required nested threshold must succeed",
			body:  `{"query":{"bool":{"filter":[{"term":{"a":"x"}},{"bool":{"minimum_should_match":2,"should":[{"term":{"a":"y"}}]}}]}}}`,
			empty: true,
		},
		{
			name:  "all should clauses match no rows",
			body:  `{"query":{"bool":{"should":[{"match_none":{}}]}}}`,
			empty: true,
		},
		{
			name: "false branches still count in threshold calculation",
			body: `{"query":{"bool":{"minimum_should_match":"-1","should":[{"match_none":{}},{"term":{"a":"x"}},{"term":{"a":"y"}}]}}}`,
			want: "a:x AND a:y",
		},
		{
			name: "true branch reduces threshold",
			body: `{"query":{"bool":{"minimum_should_match":2,"should":[{"match_all":{}},{"term":{"a":"x"}},{"term":{"a":"y"}}]}}}`,
			want: "a:x OR a:y",
		},
		{
			name: "at least two of three",
			body: `{"query":{"bool":{"minimum_should_match":2,"should":[{"term":{"a":"x"}},{"term":{"a":"y"}},{"term":{"a":"z"}}]}}}`,
			want: "(a:x AND a:y) OR (a:x AND a:z) OR (a:y AND a:z)",
		},
		{
			name: "a wrapped disjunction binds within required clauses",
			body: `{"query":{"bool":{"must":[{"term":{"b":"z"}},{"constant_score":{"filter":{"bool":{"should":[{"term":{"a":"x"}},{"term":{"a":"y"}}]}}}}]}}}`,
			want: "b:z AND (a:x OR a:y)",
		},
		{
			name: "negation applies to entire threshold",
			body: `{"query":{"bool":{"must_not":[{"bool":{"minimum_should_match":2,"should":[{"term":{"a":"x"}},{"term":{"a":"y"}}]}}]}}}`,
			want: "NOT (a:x AND a:y)",
		},
		{
			name: "pure negative rewrite drops threshold",
			body: `{"query":{"bool":{"minimum_should_match":2,"must_not":[{"term":{"a":"x"}}]}}}`,
			want: "NOT a:x",
		},
		{
			name:  "pure negative without adjustment",
			body:  `{"query":{"bool":{"adjust_pure_negative":false,"must_not":[{"term":{"a":"x"}}]}}}`,
			empty: true,
		},
		{
			name: "dis_max keeps possible alternatives",
			body: `{"query":{"dis_max":{"queries":[{"bool":{"minimum_should_match":2,"should":[{"term":{"a":"x"}}]}},{"term":{"a":"y"}}]}}}`,
			want: "(a:y)",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tr.Translate([]byte(tc.body))
			if tc.empty {
				if !errors.Is(err, ErrMatchNone) {
					t.Fatalf("Translate = %q, %v, want ErrMatchNone", got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("Translate = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestShouldMatchSpec(t *testing.T) {
	for _, tc := range []struct {
		spec      string
		got, want int
	}{
		{"75%", 5, 3},
		{"-25%", 5, 4},
		{"-100%", 5, 0},
		{"2 < -25% 9 < -3", 2, 2},
		{"2<-25% 9<-3", 5, 4},
		{"2<-25% 9<-3", 10, 7},
		{"7", 3, 7},
	} {
		t.Run(tc.spec, func(t *testing.T) {
			got, err := minimumShouldMatch(tc.spec, tc.got)
			if got != tc.want || err != nil {
				t.Fatalf("minimumShouldMatch(%q, %d) = %d, %v, want %d", tc.spec, tc.got, got, err, tc.want)
			}
		})
	}
	_, err := New().Translate([]byte(`{"query":{"bool":{"minimum_should_match":2.5,"should":[{"match_all":{}}]}}}`))
	var fieldErr *FieldValueError
	if !errors.As(err, &fieldErr) || fieldErr.Type != "illegal_argument_exception" {
		t.Fatalf("fractional threshold error = %v", err)
	}
}

func TestShouldMatchExpressionBoundsExpansion(t *testing.T) {
	parts := make([]string, 30)
	for i := range parts {
		parts[i] = fmt.Sprintf("a:%d", i)
	}
	_, err := shouldMatchExpression(parts, 15)
	var unsupported *UnsupportedFeatureError
	if !errors.As(err, &unsupported) || unsupported.Feature != "minimum_should_match" {
		t.Fatalf("large threshold error = %v", err)
	}
}

func TestTimestampExtractionKeepsShouldOptional(t *testing.T) {
	input := []byte(`{"query":{"bool":{"filter":[{"range":{"@timestamp":{"gte":"2026-01-01T00:00:00Z"}}}],"should":[{"term":{"level":"error"}}]}}}`)
	stripped, window, err := ExtractTimeRange(input)
	if err != nil || window.IsZero() {
		t.Fatalf("ExtractTimeRange = %s, %#v, %v", stripped, window, err)
	}
	got, err := New().Translate(stripped)
	if err != nil || got != "*" {
		t.Fatalf("Translate = %q, %v, want match-all within extracted time window", got, err)
	}
}

func TestImpossibleShouldThresholdInFilterAggregation(t *testing.T) {
	specs, err := ParseAggs([]byte(`{"aggs":{"f":{"filter":{"bool":{"minimum_should_match":2,"should":[{"term":{"a":"x"}}]}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	queries, _, err := BuildAggPlan("*", AggPlanOpts{Tr: New()}, specs)
	if err != nil || len(queries) != 1 || queries[0].LogsQL != "(*) AND (NOT *) | stats count() as count" {
		t.Fatalf("BuildAggPlan = %#v, %v, want impossible bucket filter", queries, err)
	}
}
