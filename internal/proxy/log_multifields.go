package proxy

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/metadata"
)

type keywordSubfieldsKey struct{}

const keywordLengthScratch = "_kvl_keyword_utf16"

type keywordSubfield struct {
	source string
	limit  int
}

func withKeywordSubfields(ctx context.Context, fieldsByIndex map[string]map[string]metadata.MappingField) context.Context {
	fields := make(map[string]keywordSubfield)
	counts := make(map[string]int)
	for _, definitions := range fieldsByIndex {
		for name, field := range definitions {
			if field.Type != "keyword" || field.SourceField == "" {
				continue
			}
			subfield := keywordSubfield{source: field.SourceField, limit: -1}
			if field.IgnoreAbove != nil && *field.IgnoreAbove >= 0 {
				subfield.limit = *field.IgnoreAbove
			}
			if previous, ok := fields[name]; !ok || previous == subfield {
				fields[name] = subfield
				counts[name]++
			}
		}
	}
	for name := range fields {
		if counts[name] != len(fieldsByIndex) {
			delete(fields, name)
		}
	}
	if len(fields) == 0 {
		return ctx
	}
	return context.WithValue(ctx, keywordSubfieldsKey{}, fields)
}

func keywordSubfields(ctx context.Context) map[string]keywordSubfield {
	fields, _ := ctx.Value(keywordSubfieldsKey{}).(map[string]keywordSubfield)
	return fields
}

func keywordSubfieldNames(ctx context.Context) []string {
	return slices.Collect(maps.Keys(keywordSubfields(ctx)))
}

func (p *Proxy) queryLogs(ctx context.Context, logsQL string, start, end time.Time, limit int, returnHits bool) (io.ReadCloser, error) {
	logsQL = materializeKeywordSubfields(logsQL, keywordSubfields(ctx), returnHits)
	return p.vl.Query(ctx, logsQL, start, end, limit)
}

func materializeKeywordSubfields(logsQL string, fields map[string]keywordSubfield, returnHits bool) string {
	if len(fields) == 0 {
		return logsQL
	}
	var names []string
	for name := range fields {
		if mentionsLogField(logsQL, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return logsQL
	}
	slices.Sort(names)
	var copies, quotedNames []string
	var limits strings.Builder
	filter, pipes := splitLogsQLFilter(logsQL)
	postFilter := false
	for _, name := range names {
		field := fields[name]
		quoted := strconv.Quote(name)
		quotedNames = append(quotedNames, quoted)
		copies = append(copies, strconv.Quote(field.source)+" as "+quoted)
		postFilter = postFilter || mentionsLogField(filter, name)
		if field.limit >= 0 {
			appendKeywordLengthLimit(&limits, quoted, field.limit)
		}
	}
	result := filter
	if postFilter {
		result = "*"
	}
	result += " | copy " + strings.Join(copies, ", ") + limits.String()
	if postFilter {
		result += " | filter " + filter
	}
	result += pipes
	if returnHits {
		result += " | delete " + strings.Join(quotedNames, ", ")
	}
	return result
}

func appendKeywordLengthLimit(query *strings.Builder, field string, limit int) {
	// Elasticsearch counts UTF-16 code units, while len_range counts runes.
	// Expand supplementary runes in a scratch field before comparing lengths.
	fmt.Fprintf(query, " | copy %s as %s | replace_regexp (%s, %s) at %s",
		field, keywordLengthScratch, strconv.Quote(`[\x{10000}-\x{10FFFF}]`), strconv.Quote("xx"), keywordLengthScratch)
	fmt.Fprintf(query, ` | format if (NOT %s:len_range(0,%d)) "" as %s | delete %s`,
		keywordLengthScratch, limit, field, keywordLengthScratch)
}

func mentionsLogField(logsQL, name string) bool {
	return strings.Contains(logsQL, name) || strings.Contains(logsQL, strconv.Quote(name))
}

func splitLogsQLFilter(logsQL string) (string, string) {
	var quote byte
	for i := 0; i < len(logsQL); i++ {
		ch := logsQL[i]
		if quote != 0 {
			if ch == '\\' && quote != '`' {
				i++
			} else if ch == quote {
				quote = 0
			}
		} else if ch == '"' || ch == '\'' || ch == '`' {
			quote = ch
		} else if ch == '|' {
			return strings.TrimSpace(logsQL[:i]), " " + logsQL[i:]
		}
	}
	return logsQL, ""
}
