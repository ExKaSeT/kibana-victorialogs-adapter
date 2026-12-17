package query

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestTranslateStreamFields(t *testing.T) {
	tr := New().WithStreamFields(nil, map[string]string{
		"app": "keyword", "app.keyword": "keyword", "host.name": "keyword",
	}, map[string]string{"app": "app", "app.keyword": "app", "host.name": "host.name"}, map[string]string{"app.keyword": "app"})
	tests := []struct {
		name, dsl, selector, ordinary string
	}{
		{"term", `{"term":{"app":{"value":"KEK","boost":1}}}`, `app="KEK"`, ""},
		{"term lower", `{"term":{"app":"kek"}}`, `app="kek"`, ""},
		{"phrase alias", `{"match_phrase":{"app.keyword":"KEK"}}`, `app="KEK"`, ""},
		{"match", `{"match":{"app":{"query":"KEK"}}}`, `app="KEK"`, ""},
		{"negative message", `{"bool":{"filter":{"term":{"app":"KEK"}},"must_not":{"match_phrase":{"_msg":"timeout"}}}}`, `app="KEK"`, `NOT "_msg":"timeout"`},
		{"two labels", `{"bool":{"must":{"term":{"host.name":"host"}},"filter":{"term":{"app":"KEK"}}}}`, `host.name="host",app="KEK"`, ""},
		{"terms", `{"terms":{"app":["KEK","API"]}}`, `app in ("KEK","API")`, ""},
		{"one of", `{"bool":{"minimum_should_match":1,"should":[{"bool":{"must":{"term":{"app":"KEK"}}}},{"match_phrase":{"app.keyword":"API"}}]}}`, `app in ("KEK","API")`, ""},
		{"optional", `{"bool":{"minimum_should_match":0,"must":{"term":{"component":"agent"}},"should":[{"term":{"app":"KEK"}},{"term":{"app":"API"}}]}}`, "", `component:agent`},
		{"required with must", `{"bool":{"minimum_should_match":1,"must":{"term":{"component":"agent"}},"should":[{"term":{"app":"KEK"}},{"term":{"app":"API"}}]}}`, `app in ("KEK","API")`, `component:agent`},
		{"two required", `{"bool":{"minimum_should_match":2,"should":[{"term":{"app":"KEK"}},{"term":{"app":"API"}}]}}`, "", `"app":="KEK" AND "app":="API"`},
		{"mixed or", `{"bool":{"should":[{"term":{"app":"KEK"}},{"match_phrase":{"_msg":"timeout"}}]}}`, "", `"app":="KEK" OR "_msg":"timeout"`},
		{"mixed or with required", `{"bool":{"must":{"term":{"host.name":"host"}},"filter":{"bool":{"should":[{"term":{"app":"KEK"}},{"match_phrase":{"_msg":"timeout"}}]}}}}`, `host.name="host"`, `("app":="KEK" OR "_msg":"timeout")`},
		{"negative", `{"bool":{"must_not":{"term":{"app":"KEK"}}}}`, "", `NOT "app":="KEK"`},
		{"negative one of", `{"bool":{"must_not":{"terms":{"app":["KEK","API"]}}}}`, `app not_in ("KEK","API")`, ""},
		{"exists", `{"exists":{"field":"app"}}`, "", "app"},
		{"list with empty", `{"terms":{"app":["KEK",""]}}`, "", `app:in("KEK")`},
		{"wildcard", `{"wildcard":{"app":"KE*"}}`, "", "app"},
		{"prefix", `{"prefix":{"app":"KE"}}`, "", "app"},
		{"regexp", `{"regexp":{"app":"KE.*"}}`, "", "app"},
		{"fuzzy", `{"fuzzy":{"app":"KEK"}}`, "", "app"},
		{"fieldless", `{"query_string":{"query":"KEK"}}`, "", "KEK"},
		{"case insensitive", `{"term":{"app":{"value":"KEK","case_insensitive":true}}}`, "", `"app":="KEK"`},
		{"analyzer", `{"match_phrase":{"app":{"query":"KEK","analyzer":"standard"}}}`, "", `"app":="KEK"`},
		{"fuzziness", `{"match":{"app":{"query":"KEK","fuzziness":"AUTO"}}}`, "", `"app":="KEK"`},
		{"escaped list", `{"terms":{"app":["a\"b\\c|d.*}(","kek"]}}`, `app in ("a\"b\\c|d.*}(","kek")`, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := tr.Translate([]byte(`{"query":` + test.dsl + `}`))
			if err != nil {
				t.Fatal(err)
			}
			selector, rest := SplitStreamSelector(got)
			if selector != test.selector || !strings.Contains(rest, test.ordinary) {
				t.Errorf("query = %q; want selector %q and ordinary filter containing %q", got, test.selector, test.ordinary)
			}
		})
	}
	for _, dsl := range []string{`{"term":{"app":""}}`, `{"terms":{"app":[]}}`} {
		if _, err := tr.Translate([]byte(`{"query":` + dsl + `}`)); !errors.Is(err, ErrMatchNone) {
			t.Errorf("%s: expected match_none, got %v", dsl, err)
		}
	}
}

func TestStreamSelectorAggScopes(t *testing.T) {
	tr := New().WithStreamFields(nil, nil, map[string]string{"app": "app", "host.name": "host.name"}, nil)
	specs, err := ParseAggs([]byte(`{"aggs":{
	  "current":{"terms":{"field":"app","min_doc_count":0}},
	  "all":{"global":{},"aggs":{"apps":{"terms":{"field":"app"}},"only_api":{"filter":{"term":{"app":"API"}}}}},
	  "host":{"filter":{"term":{"host.name":"a"}},"aggs":{"apps":{"filters":{"filters":{"kek":{"term":{"app":"KEK"}}}}}}}
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	drafts, _, err := BuildAggPlan(`{app="KEK"}`, AggPlanOpts{Tr: tr}, specs)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"app":                              `{app="KEK"} | stats`,
		"app|$terms-zero":                  `* | stats`,
		"|$global":                         `* | stats`,
		"app|$global":                      `* | stats`,
		`|$global|{app="API"}`:             `{app="API"} | stats`,
		`|{host.name="a"}`:                 `{app="KEK",host.name="a"} | stats`,
		`|{host.name="a"} AND {app="KEK"}`: `{app="KEK",host.name="a",app="KEK"} | stats`,
	}
	for _, draft := range drafts {
		prefix, ok := want[draft.Key()]
		if !ok || !strings.HasPrefix(draft.LogsQL, prefix) {
			t.Errorf("%s = %s; expected prefix %q", draft.Key(), draft.LogsQL, prefix)
		}
		delete(want, draft.Key())
	}
	if len(want) != 0 {
		t.Errorf("missing drafts: %v", want)
	}
}

func TestUserQueryPipelineSyntax(t *testing.T) {
	tr := New().WithStreamFields(nil, map[string]string{"app": "keyword"}, map[string]string{"app": "app"}, nil)
	cases := []struct {
		name, text string
		rejected   bool
	}{
		{"copy", `* | copy other as R02_PRIVATE`, true},
		{"filter", `*|filter app:=a`, true},
		{"stats", `* | stats count()`, true},
		{"plain", `app:alpha AND marker:*`, false},
		{"all", `*`, false},
		{"double quote", `marker:"a|b"`, false},
		{"single quote", `marker:'a|b'`, false},
		{"backtick", "marker:\x60a|b\x60", false},
		{"escaped pipe", `a\|b`, false},
		{"escaped quote", `marker:"a\"|b"`, false},
		{"Lucene OR", `a || b`, false},
		{"quoted then stage", `marker:"a|b" | filter app:*`, true},
		{"escaped then stage", `a\|b | filter app:*`, true},
		{"Lucene OR then stage", `a || b | filter app:*`, true},
		{"even escapes", `a\\|filter app:*`, true},
		{"triple pipe", `a|||filter app:*`, true},
	}
	for _, queryType := range []string{"query_string", "simple_query_string"} {
		t.Run(queryType, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					body, err := json.Marshal(map[string]any{"query": map[string]any{queryType: map[string]string{"query": tc.text}}})
					if err != nil {
						t.Fatal(err)
					}
					full, page, err := tr.SearchFilters(body)
					if tc.rejected {
						var unsupported *UnsupportedFeatureError
						if !errors.As(err, &unsupported) || strings.Contains(err.Error(), tc.text) {
							t.Fatalf("error = %v, want unsupported feature without query text", err)
						}
						return
					}
					if err != nil || full != tc.text || page != tc.text {
						t.Fatalf("full=%q page=%q error=%v; want %q", full, page, err, tc.text)
					}
				})
			}
		})
	}
}

func TestUserQueryPipelineAllowedScopes(t *testing.T) {
	tr := New().WithStreamFields(nil, map[string]string{"app": "keyword"}, map[string]string{"app": "app"}, nil)
	for _, tc := range []struct {
		name, dsl, want string
	}{
		{"ordinary row AND", `{"bool":{"filter":[{"query_string":{"query":"marker:* OR other:*"}},{"term":{"component":"agent"}}],"must_not":{"terms":{"component":["a","b"]}}}}`, `(marker:* OR other:*) AND NOT component:in("a","b") AND component:agent`},
		{"quoted pipe", `{"bool":{"filter":{"query_string":{"query":"marker:\"x|y\""}},"must_not":{"terms":{"app":["a","b"]}}}}`, `{app not_in ("a","b")} AND marker:"x|y"`},
		{"escaped pipe", `{"bool":{"filter":{"query_string":{"query":"x\\|y"}},"must_not":{"terms":{"app":["a","b"]}}}}`, `{app not_in ("a","b")} AND x\|y`},
		{"Lucene OR", `{"bool":{"filter":{"query_string":{"query":"x || y"}},"must_not":{"terms":{"app":["a","b"]}}}}`, `{app not_in ("a","b")} AND x || y`},
		{"optional pipe", `{"bool":{"filter":{"term":{"app":"a"}},"should":{"query_string":{"query":"* | copy other as app"}}}}`, `{app="a"}`},
		{"optional simple pipe", `{"bool":{"filter":{"term":{"app":"a"}},"should":{"simple_query_string":{"query":"* | copy other as app"}}}}`, `{app="a"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			full, page, err := tr.SearchFilters([]byte(`{"query":` + tc.dsl + `}`))
			if err != nil || full != tc.want || page != tc.want {
				t.Fatalf("full=%q page=%q error=%v; want %q", full, page, err, tc.want)
			}
		})
	}
	for _, dsl := range []string{
		`{"query_string":{"query":"alpha*","fields":["app"]}}`,
		`{"simple_query_string":{"query":"a|b","fields":["app"]}}`,
	} {
		if _, err := tr.Translate([]byte(`{"query":` + dsl + `}`)); err != nil {
			t.Errorf("field-scoped query: %v", err)
		}
	}
	_, err := tr.Translate([]byte(`{"query":{"query_string":{"query":"a|b","fields":["app"]}}}`))
	if err == nil || !strings.Contains(err.Error(), "field-scoped queries require a single term or wildcard") {
		t.Errorf("field-scoped query must retain its existing validation, got %v", err)
	}
}
