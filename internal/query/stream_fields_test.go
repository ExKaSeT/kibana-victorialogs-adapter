package query

import (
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
		{"negative message", `{"bool":{"filter":{"term":{"app":"KEK"}},"must_not":{"match_phrase":{"_msg":"timeout"}}}}`, `app="KEK"`, `NOT "_msg":i("timeout")`},
		{"two labels", `{"bool":{"must":{"term":{"host.name":"host"}},"filter":{"term":{"app":"KEK"}}}}`, `host.name="host",app="KEK"`, ""},
		{"terms", `{"terms":{"app":["KEK","API"]}}`, `app in ("KEK","API")`, ""},
		{"one of", `{"bool":{"minimum_should_match":1,"should":[{"bool":{"must":{"term":{"app":"KEK"}}}},{"match_phrase":{"app.keyword":"API"}}]}}`, `app in ("KEK","API")`, ""},
		{"optional", `{"bool":{"minimum_should_match":0,"must":{"term":{"component":"agent"}},"should":[{"term":{"app":"KEK"}},{"term":{"app":"API"}}]}}`, "", `component:agent`},
		{"required with must", `{"bool":{"minimum_should_match":1,"must":{"term":{"component":"agent"}},"should":[{"term":{"app":"KEK"}},{"term":{"app":"API"}}]}}`, `app in ("KEK","API")`, `component:agent`},
		{"two required", `{"bool":{"minimum_should_match":2,"should":[{"term":{"app":"KEK"}},{"term":{"app":"API"}}]}}`, "", `"app":="KEK" AND "app":="API"`},
		{"mixed or", `{"bool":{"should":[{"term":{"app":"KEK"}},{"match_phrase":{"_msg":"timeout"}}]}}`, "", `"app":="KEK" OR "_msg":i("timeout")`},
		{"mixed or with required", `{"bool":{"must":{"term":{"host.name":"host"}},"filter":{"bool":{"should":[{"term":{"app":"KEK"}},{"match_phrase":{"_msg":"timeout"}}]}}}}`, `host.name="host"`, `("app":="KEK" OR "_msg":i("timeout"))`},
		{"negative", `{"bool":{"must_not":{"term":{"app":"KEK"}}}}`, "", `NOT "app":="KEK"`},
		{"negative one of", `{"bool":{"must_not":{"terms":{"app":["KEK","API"]}}}}`, "", `NOT app:in("KEK","API")`},
		{"exists", `{"exists":{"field":"app"}}`, "", "app"},
		{"empty", `{"term":{"app":""}}`, "", `"app"`},
		{"empty list", `{"terms":{"app":[]}}`, "", ""},
		{"list with empty", `{"terms":{"app":["KEK",""]}}`, "", `app:in("KEK") OR `},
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
