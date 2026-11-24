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
	})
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
	translator := New().WithLogFields(nil, nil, "app.env.keyword")
	got, err := translator.Translate([]byte(`{"query":{"term":{"app.env.keyword":"perf-2-env"}}}`))
	if err != nil || got != `"app.env.keyword":="perf-2-env"` {
		t.Fatalf("Translate() = %q, %v; want exact keyword match", got, err)
	}
}
