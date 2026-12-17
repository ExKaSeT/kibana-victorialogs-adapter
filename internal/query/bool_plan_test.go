package query

import (
	"errors"
	"testing"
)

func TestTranslateFilterPlan(t *testing.T) {
	tr := New().WithStreamFields(nil, map[string]string{
		"app": "keyword", "component": "text", "group": "keyword", "size": "long",
	}, map[string]string{"app": "app", "app.keyword": "app"}, map[string]string{
		"app.keyword": "app", "component.keyword": "component",
	})
	for _, tc := range []struct {
		name, clauses, want string
	}{
		{"stable priorities", `"filter":[{"regexp":{"component":"a.*"}},{"term":{"component":"word"}},{"range":{"size":{"gt":2}}},{"match":{"group":"alpha"}}],"must_not":{"term":{"app":"test"}}`,
			`size:>2 AND "group":="alpha" AND NOT "app":="test" AND component:word AND component:~"a.*"`},
		{"merge exact aliases", `"must_not":[{"term":{"component.keyword":"a"}},{"match_phrase":{"component.keyword":"b"}},{"term":{"component.keyword":"a"}},{"term":{"component":"a"}},{"term":{"component":"b"}}]`,
			`NOT component:in("a","b") AND NOT component:a AND NOT component:b`},
		{"deduplicate and escape", `"must_not":[{"match_phrase":{"group":"a\"b"}},{"terms":{"group":["a\"b","c"]}}]`,
			`NOT group:in("a\"b","c")`},
		{"stream with ordinary filter", `"must":{"term":{"component":"word"}},"must_not":[{"term":{"app":"alpha"}},{"match_phrase":{"app.keyword":"beta"}},{"term":{"app":"alpha"}}]`,
			`{app not_in ("alpha","beta")} AND component:word`},
		{"pure negative", `"must_not":[{"term":{"app":"alpha"}},{"term":{"app":"beta"}}]`,
			`{app not_in ("alpha","beta")}`},
		{"required or stays required", `"should":[{"term":{"component":"word"}}],"must_not":{"terms":{"app":["alpha","beta"]}}`,
			`{app not_in ("alpha","beta")} AND component:word`},
		{"no lift from alternatives", `"should":[{"bool":{"must_not":{"terms":{"app":["alpha","beta"]}}}},{"term":{"component":"word"}}]`,
			`NOT app:in("alpha","beta") OR component:word`},
		{"same field different semantics", `"must_not":[{"term":{"app":{"value":"alpha","case_insensitive":true}}},{"term":{"app":"beta"}}]`,
			`NOT "app":="alpha" AND NOT "app":="beta"`},
		{"group boundary", `"filter":[{"term":{"component":"word"}},{"bool":{"must_not":[{"term":{"component.keyword":"z"}}]}},{"match":{"group":"alpha"}}]`,
			`component:word AND NOT "component":="z" AND "group":="alpha"`},
		{"negative stream disjunction", `"must_not":{"bool":{"minimum_should_match":1,"should":[{"match_phrase":{"app":"alpha"}},{"match_phrase":{"app":"beta"}}]}}`,
			`{app not_in ("alpha","beta")}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 2 {
				got, err := tr.Translate([]byte(`{"query":{"bool":{` + tc.clauses + `}}}`))
				if err != nil || got != tc.want {
					t.Fatalf("got %q, %v; want %q", got, err, tc.want)
				}
			}
		})
	}
	_, err := tr.Translate([]byte(`{"query":{"bool":{"adjust_pure_negative":false,"must_not":{"terms":{"app":["alpha","beta"]}}}}}`))
	if !errors.Is(err, ErrMatchNone) {
		t.Fatalf("disabled pure negative adjustment returned %v", err)
	}
}

func TestTranslateFilterOperationPriorities(t *testing.T) {
	tr := New().WithStreamFields(nil, map[string]string{"title": "text", "label": "keyword", "app": "keyword", "size": "long"}, map[string]string{"app": "app"}, nil)
	for _, tc := range []struct {
		name, clauses, want string
	}{
		{"mixed", `"filter":[{"regexp":{"title":"a.*"}},{"match":{"title":{"query":"Foo Bar","operator":"and"}}},{"wildcard":{"label":"x*"}},{"match_phrase":{"title":"Red Blue"}},{"fuzzy":{"title":"end"}},{"match":{"unknown":"legacy"}},{"range":{"size":{"gt":2}}},{"exists":{"field":"title"}},{"term":{"title":"word"}},{"match_phrase":{"unknown":"exact"}}]`,
			`size:>2 AND "unknown":="exact" AND "title":* AND ("title":"Foo" AND "title":"Bar") AND "title":"Red Blue" AND title:word AND title:~"a.*" AND "label":~"^(?:x.*)$" AND title:~"end" AND unknown:~"legacy"`},
		{"permuted", `"filter":[{"fuzzy":{"title":"end"}},{"match_phrase":{"title":"Red Blue"}},{"regexp":{"title":"a.*"}},{"term":{"title":"word"}},{"match_phrase":{"unknown":"exact"}},{"wildcard":{"label":"x*"}},{"match":{"title":{"query":"Foo Bar","operator":"and"}}},{"exists":{"field":"title"}},{"match":{"unknown":"legacy"}},{"range":{"size":{"gt":2}}}]`,
			`"unknown":="exact" AND size:>2 AND "title":* AND "title":"Red Blue" AND title:word AND ("title":"Foo" AND "title":"Bar") AND title:~"end" AND title:~"a.*" AND "label":~"^(?:x.*)$" AND unknown:~"legacy"`},
		{"negative and merged", `"filter":[{"regexp":{"title":"a.*"}},{"match":{"title":"keep"}}],"must_not":[{"fuzzy":{"title":"bad"}},{"match_phrase":{"title":"Bad Word"}},{"match_phrase":{"label":"x"}},{"match":{"title":"No Way"}},{"match_phrase":{"app":"a"}},{"match_phrase":{"label":"y"}},{"match_phrase":{"app":"b"}},{"match":{"unknown":"legacy"}}]`,
			`{app not_in ("a","b")} AND NOT label:in("x","y") AND ("title":"keep") AND NOT "title":"Bad Word" AND NOT ("title":"No" OR "title":"Way") AND title:~"a.*" AND NOT title:~"bad" AND NOT unknown:~"legacy"`},
		{"nested and threshold", `"filter":[{"regexp":{"title":"first.*"}},{"bool":{"filter":[{"regexp":{"title":"inner.*"}},{"match_phrase":{"title":"Inner Word"}}]}},{"regexp":{"title":"last.*"}},{"match":{"title":"Last"}}],"minimum_should_match":2,"should":[{"regexp":{"title":"one.*"}},{"match_phrase":{"title":"Two Words"}},{"match":{"title":"Three"}}],"must_not":[{"regexp":{"title":"bad.*"}},{"match_phrase":{"title":"Bad Word"}}]`,
			`title:~"first.*" AND "title":"Inner Word" AND title:~"inner.*" AND ("title":"Last") AND title:~"last.*" AND ((title:~"one.*" AND "title":"Two Words") OR (title:~"one.*" AND ("title":"Three")) OR ("title":"Two Words" AND ("title":"Three"))) AND NOT "title":"Bad Word" AND NOT title:~"bad.*"`},
		{"unknown match and exact id", `"filter":[{"match":{"unknown":"legacy"}},{"regexp":{"title":"a.*"}},{"match":{"_id":"42"}},{"match":{"title":"Native"}}]`,
			`"_id":="42" AND ("title":"Native") AND unknown:~"legacy" AND title:~"a.*"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 10 {
				got, err := tr.Translate([]byte(`{"query":{"bool":{` + tc.clauses + `}}}`))
				if err != nil || got != tc.want {
					t.Fatalf("got %q, %v; want %q", got, err, tc.want)
				}
			}
		})
	}
	t.Run("ESQL unknown uses native words", func(t *testing.T) {
		got, err := NewESQLFilter(nil, nil).Translate([]byte(`{"query":{"bool":{"filter":[{"regexp":{"title":"a.*"}},{"match":{"title":"Native"}}]}}}`))
		if err != nil || got != `("title":"Native") AND title:~"a.*"` {
			t.Fatalf("got %q, %v", got, err)
		}
	})
}
