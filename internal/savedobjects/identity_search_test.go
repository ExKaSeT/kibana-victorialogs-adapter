package savedobjects

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSavedObjectOriginLookup(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "objects.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const index = ".kibana"
	if err := store.CreateIndex(index); err != nil {
		t.Fatal(err)
	}
	for id, doc := range map[string]string{
		"search:previous": `{"type":"search","namespaces":["default"],"search":{"title":"previous"}}`,
		"search:target":   `{"type":"search","namespaces":["default"]}`,
		"search:copy":     `{"type":"search","namespaces":["default"],"originId":"target"}`,
		"search:prefix":   `{"type":"search","namespaces":["default"],"originId":"target-copy"}`,
		"search:other":    `{"type":"search","namespaces":["other"],"originId":"target"}`,
		"dashboard:other": `{"type":"dashboard","namespaces":["default"],"originId":"target"}`,
	} {
		if _, err := store.Put(index, id, json.RawMessage(doc)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"unrelated search", `"search:new" | "new"`, nil},
		{"document ID and shared origin", `"search:target" | "target"`, []string{"search:copy", "search:target"}},
		{"invalid expression", `"search:target" |`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query, _ := json.Marshal(tc.query)
			body := `{"query":{"bool":{"filter":[{"term":{"type":"search"}},{"term":{"namespaces":"default"}}],` +
				`"must":[{"simple_query_string":{"fields":["_id","originId"],"query":` + string(query) + `}}]}}}`
			resp, err := store.Search(index, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, hit := range resp.Hits.Hits {
				ids = append(ids, hit.ID)
			}
			if !slices.Equal(ids, tc.want) || resp.Hits.Total.Value != len(tc.want) {
				t.Fatalf("lookup returned %v (total %d), want %v", ids, resp.Hits.Total.Value, tc.want)
			}
		})
	}
}

func TestQuotedIdentityAlternatives(t *testing.T) {
	values := quotedAlternatives(`"search:a\\b\"|c" | "a\\b\"|c"`)
	if len(values) != 2 || !values[`search:a\b"|c`] || !values[`a\b"|c`] {
		t.Fatalf("escaped identity values = %v", values)
	}
}
