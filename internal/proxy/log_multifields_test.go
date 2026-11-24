package proxy

import (
	"strings"
	"testing"
)

func TestMaterializeKeywordSubfields(t *testing.T) {
	fields := map[string]keywordSubfield{
		"app.env.keyword": {source: "app.env", limit: 256},
		"app.zone.exact":  {source: "app.zone", limit: -1},
	}
	t.Run("unchanged query without a subfield", func(t *testing.T) {
		const original = `"app.env":i("perf-2-env") | stats count()`
		if got := materializeKeywordSubfields(original, fields, false); got != original {
			t.Fatalf("query = %q, want %q", got, original)
		}
	})
	t.Run("negated filter before stats", func(t *testing.T) {
		const original = `NOT "app.env.keyword":="perf|blue" | stats count()`
		got := materializeKeywordSubfields(original, fields, false)
		if !strings.HasPrefix(got, `* | copy "app.env" as "app.env.keyword"`) ||
			!strings.Contains(got, `:len_range(0,256)`) ||
			!strings.HasSuffix(got, " | filter "+original) {
			t.Fatalf("unexpected LogsQL: %s", got)
		}
	})
	t.Run("aggregations preserve early filter", func(t *testing.T) {
		got := materializeKeywordSubfields(`level:error | stats by ("app.zone.exact") count()`, fields, false)
		const want = `level:error | copy "app.zone" as "app.zone.exact" | stats by ("app.zone.exact") count()`
		if got != want {
			t.Fatalf("query = %q, want %q", got, want)
		}
	})
	t.Run("hit source excludes generated field", func(t *testing.T) {
		got := materializeKeywordSubfields(`"app.zone.exact":="east"`, fields, true)
		if !strings.HasSuffix(got, ` | filter "app.zone.exact":="east" | delete "app.zone.exact"`) {
			t.Fatalf("unexpected LogsQL: %s", got)
		}
	})
}
