package query

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTranslate(t *testing.T) {
	tr := New()
	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{"match_all", `{"query":{"match_all":{}}}`, "*", false},
		{"term string", `{"query":{"term":{"status":"200"}}}`, "status:200", false},
		{"term with spaces is one literal", `{"query":{"term":{"keyword_field":{"value":"foo bar"}}}}`, `"keyword_field":="foo bar"`, false},
		{"term value object (Kibana KQL)", `{"query":{"term":{"log_type":{"value":"istio"}}}}`, "log_type:istio", false},
		{"term numeric", `{"query":{"term":{"code":404}}}`, "code:404", false},
		{"range gte+lte", `{"query":{"range":{"@timestamp":{"gte":"2026-01-01T00:00:00Z","lte":"2026-01-31T00:00:00Z"}}}}`, "(_time:>=2026-01-01T00:00:00Z AND _time:<=2026-01-31T00:00:00Z)", false},
		{"range gt+lt", `{"query":{"range":{"@timestamp":{"gt":"2026-01-01T00:00:00Z","lt":"2026-01-31T00:00:00Z"}}}}`, "(_time:>2026-01-01T00:00:00Z AND _time:<2026-01-31T00:00:00Z)", false},
		{"range gte only", `{"query":{"range":{"@timestamp":{"gte":"2026-01-01"}}}}`, "_time:>=2026-01-01T00:00:00Z", false},
		{"range in named time zone", `{"query":{"range":{"@timestamp":{"gte":"2026-07-01T09:00:00","lt":"2026-07-01T09:30:00Z","time_zone":"Europe/Paris"}}}}`, "(_time:>=2026-07-01T07:00:00Z AND _time:<2026-07-01T09:30:00Z)", false},
		{"bool must", `{"query":{"bool":{"must":[{"term":{"status":"200"}},{"term":{"host":"app1"}}]}}}`, "status:200 AND host:app1", false},
		{"bool filter (Kibana Discover)", `{"query":{"bool":{"filter":[{"term":{"log_type":"istio"}}]}}}`, "log_type:istio", false},
		{"bool filter object (Kibana complex KQL)", `{"query":{"bool":{"filter":{"term":{"log_type":"istio"}},"must_not":{"term":{"path":"/metrics"}}}}}`, "log_type:istio AND NOT path:/metrics", false},
		{"bool must+filter", `{"query":{"bool":{"must":[{"term":{"a":"1"}}],"filter":[{"term":{"b":"2"}}]}}}`, "a:1 AND b:2", false},
		{"empty bool is match-all", `{"query":{"bool":{}}}`, "*", false},
		{"bool with only match_all filter", `{"query":{"bool":{"filter":[{"match_all":{}}]}}}`, "*", false},
		{"bool should", `{"query":{"bool":{"should":[{"term":{"status":"200"}},{"term":{"status":"201"}}]}}}`, "status:200 OR status:201", false},
		{"bool must_not single", `{"query":{"bool":{"must_not":[{"term":{"status":"500"}}]}}}`, "NOT status:500", false},
		{"bool must_not multi", `{"query":{"bool":{"must_not":[{"term":{"status":"500"}},{"term":{"status":"503"}}]}}}`, "NOT status:500 AND NOT status:503", false},
		{"bool combined must+should", `{"query":{"bool":{"must":[{"term":{"level":"error"}}],"should":[{"term":{"host":"app1"}},{"term":{"host":"app2"}}]}}}`, "level:error", false},
		{"bool combined must+should+must_not", `{"query":{"bool":{"must":[{"term":{"level":"error"}}],"should":[{"term":{"host":"app1"}}],"must_not":[{"term":{"env":"test"}}]}}}`, "level:error AND NOT env:test", false},
		{"nested bool", `{"query":{"bool":{"must":[{"term":{"status":"200"}},{"bool":{"should":[{"term":{"host":"app1"}},{"term":{"host":"app2"}}]}}]}}}`, "status:200 AND (host:app1 OR host:app2)", false},
		{"complex Kibana Discover KQL bool", `{"query":{"bool":{"must":[],"filter":[{"bool":{"filter":[{"bool":{"should":[{"term":{"log_type":{"value":"istio"}}}],"minimum_should_match":1}},{"bool":{"should":[{"range":{"response_code":{"gte":"400"}}}],"minimum_should_match":1}},{"bool":{"must_not":{"bool":{"should":[{"term":{"path":{"value":"/metrics"}}}],"minimum_should_match":1}}}},{"bool":{"should":[{"bool":{"should":[{"term":{"service":{"value":"checkout"}}}],"minimum_should_match":1}},{"bool":{"should":[{"term":{"service":{"value":"reviews"}}}],"minimum_should_match":1}}],"minimum_should_match":1}}]}}],"should":[],"must_not":[]}}}`, "log_type:istio AND response_code:>=400 AND NOT path:/metrics AND (service:checkout OR service:reviews)", false},
		{"query_string", `{"query":{"query_string":{"query":"error AND timeout"}}}`, "error AND timeout", false},
		{"wildcard object", `{"query":{"wildcard":{"message":{"value":"error*"}}}}`, "message:error*", false},
		{"wildcard string", `{"query":{"wildcard":{"message":"err*"}}}`, "message:err*", false},
		{"exists", `{"query":{"exists":{"field":"status"}}}`, `"status":*`, false},
		{"terms include empty", `{"query":{"terms":{"label":["","ok"]}}}`, `label:in("ok")`, false},
		{"prefix object", `{"query":{"prefix":{"host":{"value":"app"}}}}`, "host:app*", false},
		{"prefix string", `{"query":{"prefix":{"host":"app"}}}`, "host:app*", false},
		{"regexp", `{"query":{"regexp":{"path":{"value":".*\\.go$"}}}}`, `path:~".*\\.go$"`, false},
		{"fuzzy", `{"query":{"fuzzy":{"user":{"value":"alice"}}}}`, `user:~"alice"`, false},
		{"unsupported type", `{"query":{"nested":{"path":"tags","query":{"term":{"tags.name":"web"}}}}}`, "", true},
		{"missing query defaults to match-all (aggs only)", `{"aggs":{}}`, "*", false},
		{"missing query defaults to match-all (size only)", `{"size":10}`, "*", false},
		{"invalid json", `{invalid`, "", true},
		{"empty query object is match-all", `{"query":{}}`, "*", false},
		{"match or", `{"query":{"match":{"msg":"foo bar"}}}`, `msg:~"foo|bar"`, false},
		{"match and", `{"query":{"match":{"msg":{"query":"foo bar","operator":"and"}}}}`, `msg:~"foo" AND msg:~"bar"`, false},
		{"match empty is match-all", `{"query":{"match":{"msg":"  "}}}`, "*", false},
		{"match phrase on keyword", `{"query":{"match_phrase":{"agent":"Mozilla"}}}`, `"agent":="Mozilla"`, false},
		{"message filter matches a phrase", `{"query":{"bool":{"should":[{"match_phrase":{"_msg":"Bootstrap broker localhost:9092"}}],"minimum_should_match":1}}}`, `"_msg":"Bootstrap broker localhost:9092"`, false},
		{"negated message filter excludes a phrase", `{"query":{"bool":{"must_not":[{"bool":{"should":[{"match_phrase":{"_msg":"Bootstrap broker localhost:9092"}}],"minimum_should_match":1}}]}}}`, `NOT "_msg":"Bootstrap broker localhost:9092"`, false},
		{"match phrase literal punctuation", `{"query":{"match_phrase":{"msg":"a.b(c)"}}}`, `"msg":="a.b(c)"`, false},
		{"match phrase prefix", `{"query":{"match_phrase_prefix":{"msg":"foo ba"}}}`, `msg:~"foo ba[^ \"]*"`, false},
		{"match bool prefix", `{"query":{"match_bool_prefix":{"msg":"foo ba"}}}`, `msg:~"foo" AND msg:~"ba[^ \"]*"`, false},
		{"multi_match", `{"query":{"multi_match":{"query":"foo","fields":["msg","host^2"]}}}`, `msg:~"foo" OR host:~"foo"`, false},
		{"multi_match default fields", `{"query":{"multi_match":{"query":"foo bar","type":"best_fields","lenient":true}}}`, `(*:contains_any("foo", "bar"))`, false},
		{"multi_match phrase", `{"query":{"multi_match":{"query":"foo bar","type":"phrase","fields":["msg"]}}}`, `("msg":"foo bar")`, false},
		{"combined_fields", `{"query":{"combined_fields":{"query":"foo bar","fields":["msg"]}}}`, `msg:~"foo" AND msg:~"bar"`, false},
		{"simple_query_string", `{"query":{"simple_query_string":{"query":"foo +bar -\"baz qux\"","fields":["msg"]}}}`, `msg:~"bar" AND (msg:~"foo") AND NOT msg:~"baz qux"`, false},
		{"terms", `{"query":{"terms":{"level":["info","error"]}}}`, `level:in("info","error")`, false},
		{"constant_score", `{"query":{"constant_score":{"filter":{"term":{"a":"b"}}}}}`, "a:b", false},
		{"function_score", `{"query":{"function_score":{"query":{"term":{"a":"b"}}}}}`, "a:b", false},
		{"boosting", `{"query":{"boosting":{"positive":{"term":{"a":"b"}},"negative":{"term":{"c":"d"}},"negative_boost":0.5}}}`, "a:b", false},
		{"dis_max", `{"query":{"dis_max":{"queries":[{"term":{"a":"b"}},{"term":{"c":"d"}}]}}}`, "(a:b OR c:d)", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tr.Translate([]byte(tc.input))
			if (err != nil) != tc.wantErr {
				t.Errorf("Translate() error = %v, wantErr %v", err, tc.wantErr)
				return
			}
			if got != tc.want {
				t.Errorf("Translate() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestTranslateMatchNone covers the match_none short-circuit: a must clause of
// match_none rejects every document (the proxy answers an empty result without
// calling VL), while a should clause of match_none is simply ignored.
func TestTranslateMatchNone(t *testing.T) {
	tr := New()
	cases := []struct {
		name          string
		input         string
		wantMatchNone bool
		want          string
	}{
		{"empty term", `{"query":{"term":{"label":""}}}`, true, ""},
		{"only empty", `{"query":{"terms":{"label":[""]}}}`, true, ""},
		{"empty list", `{"query":{"terms":{"label":[]}}}`, true, ""},
		{"empty phrase", `{"query":{"match_phrase":{"label":""}}}`, true, ""},
		{"negated empty", `{"query":{"bool":{"must_not":{"term":{"label":""}}}}}`, false, "*"},
		{"must match_none", `{"query":{"bool":{"must":[{"match_none":{}},{"term":{"a":"b"}}]}}}`, true, ""},
		{"should match_none", `{"query":{"bool":{"should":[{"match_none":{}},{"term":{"a":"b"}}]}}}`, false, "a:b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tr.Translate([]byte(tc.input))
			if tc.wantMatchNone {
				if !errors.Is(err, ErrMatchNone) {
					t.Fatalf("want ErrMatchNone, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("Translate() = %q, want %q", got, tc.want)
			}
		})
	}
}

// --- unsupported-feature errors ---

func TestUnsupportedFeatureError(t *testing.T) {
	cases := []struct {
		name         string
		kind         FeatureKind
		feat, reason string
		want         string
	}{
		{"query", KindQuery, "knn", "no vector support in VictoriaLogs", "unsupported query: knn (no vector support in VictoriaLogs)"},
		{"aggregation", KindAggregation, "top_hits", "no row-level fetch in stats queries", "unsupported aggregation: top_hits (no row-level fetch in stats queries)"},
		{"pipeline", KindPipelineAgg, "bucket_script", "no script engine in proxy", "unsupported pipeline-agg: bucket_script (no script engine in proxy)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := &UnsupportedFeatureError{Kind: c.kind, Feature: c.feat, Reason: c.reason}
			if got := e.Error(); got != c.want {
				t.Errorf("got %q want %q", got, c.want)
			}
		})
	}
}

func TestUnsupportedQueryTypeIsTyped(t *testing.T) {
	_, err := New().Translate([]byte(`{"query":{"knn":{"field":"v","k":5,"num_candidates":10}}}`))
	var ufe *UnsupportedFeatureError
	if !errors.As(err, &ufe) {
		t.Fatalf("want UnsupportedFeatureError, got %T (%v)", err, err)
	}
	if ufe.Kind != KindQuery || ufe.Feature != "knn" {
		t.Errorf("got kind=%q feature=%q", ufe.Kind, ufe.Feature)
	}
	if !strings.Contains(err.Error(), "unsupported query: knn") {
		t.Errorf("message %q", err.Error())
	}
}

// --- time-range extraction ---

func TestParseRelative_DateMathUnits(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		in      string
		wantAgo time.Duration
	}{
		{"now-15m", 15 * time.Minute},
		{"now-1h", time.Hour},
		{"now-24h", 24 * time.Hour},
		{"now-1d", 24 * time.Hour},
		{"now-7d", 7 * 24 * time.Hour},
		{"now-1w", 7 * 24 * time.Hour},
		{"now-1M", 30 * 24 * time.Hour},
		{"now-1y", 365 * 24 * time.Hour},
	}
	for _, c := range cases {
		got := parseRelative(c.in)
		ago := now.Sub(got)
		if d := ago - c.wantAgo; d < -time.Minute || d > time.Minute {
			t.Errorf("parseRelative(%q): %v ago, want ~%v ago", c.in, ago, c.wantAgo)
		}
	}
}

func TestExtractTimeRange(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantTRZero  bool
		wantBodyHas string
	}{
		{
			"absolute range",
			`{"query":{"range":{"@timestamp":{"gte":"2026-01-01T00:00:00Z","lte":"2026-01-02T00:00:00Z"}}}}`,
			false, `"query":{}`,
		},
		{
			"bool/must wrapped",
			`{"query":{"bool":{"must":[{"range":{"@timestamp":{"gte":"2026-01-01T00:00:00Z"}}},{"term":{"level":"info"}}]}}}`,
			false, `"term":{"level":"info"}`,
		},
		{
			"no timestamp",
			`{"query":{"term":{"level":"error"}}}`,
			true, `"term":{"level":"error"}`,
		},
		{
			"relative now-1h",
			`{"query":{"range":{"@timestamp":{"gte":"now-1h"}}}}`,
			false, `"query":{}`,
		},
		{
			"unparseable falls through cleanly",
			`{"query":{"range":{"@timestamp":{"gte":"not-a-time"}}}}`,
			true, "@timestamp",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, tr, err := ExtractTimeRange([]byte(tt.body))
			if err != nil {
				t.Fatalf("err: %v", err)
			}
			if tr.IsZero() != tt.wantTRZero {
				t.Fatalf("isZero=%v want %v", tr.IsZero(), tt.wantTRZero)
			}
			if !strings.Contains(string(out), tt.wantBodyHas) {
				t.Fatalf("body %q missing %q", out, tt.wantBodyHas)
			}
		})
	}
}
