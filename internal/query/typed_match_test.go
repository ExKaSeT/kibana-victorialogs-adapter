package query

import (
	"errors"
	"testing"
)

func TestTranslateMappedMatch(t *testing.T) {
	trans := New().WithLogFields(nil, map[string]string{
		"active": "boolean",
		"score":  "long",
		"title":  "text",
		"label":  "keyword",
		"_msg":   "keyword",
	}, nil)
	tests := []struct {
		query string
		want  string
	}{
		{`{"match":{"active":false}}`, `"active":="false"`},
		{`{"match":{"score":{"query":2}}}`, `"score":="2"`},
		{`{"match":{"title":"Bar baz"}}`, `("title":i("Bar") OR "title":i("baz"))`},
		{`{"match_phrase":{"title":"Bar baz"}}`, `"title":i("Bar baz")`},
		{`{"match_phrase":{"_msg":"Bar baz"}}`, `"_msg":="Bar baz"`},
		{`{"wildcard":{"label":{"value":"foo ba*"}}}`, `"label":~"^(?:foo ba.*)$"`},
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			got, err := trans.Translate([]byte(`{"query":` + test.query + `}`))
			if err != nil || got != test.want {
				t.Fatalf("Translate() = %q, %v; want %q", got, err, test.want)
			}
		})
	}
	_, err := trans.Translate([]byte(`{"query":{"match":{"score":"nope"}}}`))
	var valueErr *FieldValueError
	if !errors.As(err, &valueErr) || valueErr.Type != "number_format_exception" {
		t.Fatalf("invalid numeric match = %v; want number_format_exception", err)
	}
}

func TestTranslateKeywordSubfieldTermIsExact(t *testing.T) {
	translator := New().WithLogFields(nil, nil, map[string]string{"app.env.keyword": "app.env"})
	got, err := translator.Translate([]byte(`{"query":{"term":{"app.env.keyword":"perf-2-env"}}}`))
	if err != nil || got != `"app.env":="perf-2-env"` {
		t.Fatalf("Translate() = %q, %v; want exact keyword match", got, err)
	}
}

func TestTranslateExactKeywordAliases(t *testing.T) {
	tr := New().WithLogFields(nil, map[string]string{
		"env": "text", "env.keyword": "keyword", "physical.keyword": "keyword",
	}, map[string]string{"env.keyword": "env"})
	for _, tc := range []struct{ query, want string }{
		{`{"term":{"env.keyword":"prod"}}`, `"env":="prod"`},
		{`{"terms":{"env.keyword":["prod","stage"]}}`, `env:in("prod","stage")`},
		{`{"match":{"env.keyword":{"query":"two words"}}}`, `"env":="two words"`},
		{`{"match_phrase":{"env.keyword":"two words"}}`, `"env":="two words"`},
		{`{"bool":{"filter":[{"term":{"env.keyword":"prod"}},{"match_phrase":{"env.keyword":"other"}}]}}`, `"env":="prod" AND "env":="other"`},
		{`{"bool":{"should":[{"term":{"env.keyword":"prod"}},{"match_phrase":{"physical.keyword":"other"}}]}}`, `"env":="prod" OR "physical.keyword":="other"`},
		{`{"bool":{"must_not":{"match":{"env.keyword":"prod"}}}}`, `NOT "env":="prod"`},
		{`{"term":{"env.keyword":{"value":"prod","case_insensitive":true}}}`, `"env":="prod"`},
		{`{"match":{"env.keyword":{"query":"prod","analyzer":"standard"}}}`, `"env":="prod"`},
	} {
		got, err := tr.Translate([]byte(`{"query":` + tc.query + `}`))
		if err != nil || got != tc.want {
			t.Errorf("%s: Translate() = %q, %v; want %q", tc.query, got, err, tc.want)
		}
	}
}
