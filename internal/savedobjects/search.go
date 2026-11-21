package savedobjects

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	bolt "go.etcd.io/bbolt"
)

const defaultSearchSize = 10

// SearchRequest is the parsed body of a _search call.
type SearchRequest struct {
	Query map[string]any `json:"query"`
	From  int            `json:"from"`
	Size  int            `json:"size"`
}

// SearchResponse mirrors ES _search.
type SearchResponse struct {
	Took         int            `json:"took"`
	TimedOut     bool           `json:"timed_out"`
	Shards       any            `json:"_shards"`
	Hits         Hits           `json:"hits"`
	Aggregations map[string]any `json:"aggregations,omitempty"`
}

type Hits struct {
	Total    Total   `json:"total"`
	MaxScore float64 `json:"max_score"`
	Hits     []Hit   `json:"hits"`
}

type Total struct {
	Value    int    `json:"value"`
	Relation string `json:"relation"`
}

type Hit struct {
	Index       string          `json:"_index"`
	ID          string          `json:"_id"`
	Score       float64         `json:"_score"`
	SeqNo       int64           `json:"_seq_no"`
	PrimaryTerm int64           `json:"_primary_term"`
	Source      json.RawMessage `json:"_source"`
	Sort        []any           `json:"sort,omitempty"`
}

// Search executes the request against the named index.
func (s *Store) Search(index string, body io.Reader) (*SearchResponse, error) {
	var req SearchRequest
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		return nil, fmt.Errorf("parse search: %w", err)
	}
	if req.Size <= 0 {
		req.Size = defaultSearchSize
	}
	matcher, err := compileQuery(req.Query)
	if err != nil {
		return nil, err
	}
	all, err := s.collectHits(index, matcher)
	if err != nil {
		return nil, err
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	page := paginate(all, req.From, req.Size)
	return &SearchResponse{
		Shards: map[string]int{"total": 1, "successful": 1},
		Hits: Hits{
			Total:    Total{Value: len(all), Relation: "eq"},
			MaxScore: scoreOrZero(len(page)),
			Hits:     page,
		},
	}, nil
}

// MatchHits returns every hit matching query (no pagination); used to feed
// aggregations and compute exact totals.
func (s *Store) MatchHits(index string, query map[string]any) ([]Hit, error) {
	matcher, err := compileQuery(query)
	if err != nil {
		return nil, err
	}
	return s.collectHits(index, matcher)
}

func (s *Store) collectHits(index string, matcher matcherFn) ([]Hit, error) {
	var hits []Hit
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(index))
		if b == nil {
			return ErrNotFound
		}
		return b.ForEach(func(_, v []byte) error {
			var rec Record
			// Skip corrupt records rather than failing the whole search.
			if err := json.Unmarshal(v, &rec); err != nil {
				return nil
			}
			if !matcher(rec) {
				return nil
			}
			hits = append(hits, Hit{
				Index: index, ID: rec.ID, Score: 1.0,
				SeqNo: rec.SeqNo, PrimaryTerm: rec.PrimaryTerm,
				Source: rec.Source, Sort: []any{rec.ID},
			})
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return hits, nil
}

func paginate(all []Hit, from, size int) []Hit {
	total := len(all)
	if from >= total {
		return []Hit{}
	}
	end := from + size
	if end > total {
		end = total
	}
	return all[from:end]
}

func scoreOrZero(n int) float64 {
	if n > 0 {
		return 1.0
	}
	return 0
}

type matcherFn func(Record) bool

func compileQuery(q map[string]any) (matcherFn, error) {
	if q == nil {
		return matchAll, nil
	}
	for kind, raw := range q {
		switch kind {
		case "match_all":
			return matchAll, nil
		case "term":
			return compileTerm(raw)
		case "terms":
			return compileTerms(raw)
		case "ids":
			return compileIDs(raw)
		case "bool":
			return compileBool(raw)
		case "range":
			return compileRange(raw)
		case "exists":
			return compileExists(raw)
		case "match", "match_phrase":
			return compileMatch(raw)
		case "simple_query_string":
			return compileIdentitySearch(raw)
		default:
			return nil, &unsupportedQueryError{kind: kind}
		}
	}
	return matchAll, nil
}

func matchAll(Record) bool { return true }

// unsupportedQueryError marks an ES query type the saved-object engine does not
// implement; handlers surface it as an "unsupported_feature" ES error.
type unsupportedQueryError struct{ kind string }

func (e *unsupportedQueryError) Error() string {
	return fmt.Sprintf("unsupported query type for saved objects: %s", e.kind)
}

// firstFieldEntry returns the (field, value) of the first entry in raw, asserted
// as a JSON object. The "single-field" shape is how ES expresses term/terms.
// ok is false when raw is not a map or has no entries.
func firstFieldEntry(raw any) (string, any, bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		return "", nil, false
	}
	for field, v := range m {
		return field, v, true
	}
	return "", nil, false
}

func compileTerm(raw any) (matcherFn, error) {
	if _, ok := raw.(map[string]any); !ok {
		return nil, fmt.Errorf("term: object expected")
	}
	field, v, ok := firstFieldEntry(raw)
	if !ok {
		return matchAll, nil
	}
	want := fmt.Sprint(v)
	return func(rec Record) bool {
		return containsString(docFieldValues(rec.Source, field), want)
	}, nil
}

func compileTerms(raw any) (matcherFn, error) {
	if _, ok := raw.(map[string]any); !ok {
		return nil, fmt.Errorf("terms: object expected")
	}
	field, v, ok := firstFieldEntry(raw)
	if !ok {
		return matchAll, nil
	}
	arr, _ := v.([]any)
	wants := stringSet(arr)
	return func(rec Record) bool {
		for _, val := range docFieldValues(rec.Source, field) {
			if wants[val] {
				return true
			}
		}
		return false
	}, nil
}

func compileIDs(raw any) (matcherFn, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("ids: object expected")
	}
	values, _ := m["values"].([]any)
	wants := stringSet(values)
	return func(rec Record) bool { return wants[rec.ID] }, nil
}

func compileBool(raw any) (matcherFn, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("bool: object expected")
	}
	must, _ := compileArr(m["must"])
	should, _ := compileArr(m["should"])
	mustNot, _ := compileArr(m["must_not"])
	filter, _ := compileArr(m["filter"])
	return func(rec Record) bool {
		if !allMatch(must, rec) || !allMatch(filter, rec) {
			return false
		}
		if anyMatch(mustNot, rec) {
			return false
		}
		if len(should) > 0 && !anyMatch(should, rec) {
			return false
		}
		return true
	}, nil
}

func allMatch(fns []matcherFn, rec Record) bool {
	for _, fn := range fns {
		if !fn(rec) {
			return false
		}
	}
	return true
}

func anyMatch(fns []matcherFn, rec Record) bool {
	for _, fn := range fns {
		if fn(rec) {
			return true
		}
	}
	return false
}

func compileArr(raw any) ([]matcherFn, error) {
	arr, ok := raw.([]any)
	if !ok {
		return nil, nil
	}
	out := make([]matcherFn, 0, len(arr))
	for _, item := range arr {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		fn, err := compileQuery(obj)
		if err != nil {
			return nil, err
		}
		out = append(out, fn)
	}
	return out, nil
}

// docFieldValues returns a field's value(s) as strings. It traverses dotted
// paths (e.g. "task.taskType" -> source.task.taskType) and flattens arrays, so
// a term query matches any member and aggregations can group nested fields.
func docFieldValues(src json.RawMessage, field string) []string {
	var m map[string]any
	if err := json.Unmarshal(src, &m); err != nil {
		return nil
	}
	return valuesAtPath(m, strings.Split(field, "."))
}

func valuesAtPath(v any, parts []string) []string {
	if len(parts) == 0 {
		return flattenValue(v)
	}
	switch t := v.(type) {
	case map[string]any:
		return valuesAtPath(t[parts[0]], parts[1:])
	case []any:
		var out []string
		for _, e := range t {
			out = append(out, valuesAtPath(e, parts)...)
		}
		return out
	default:
		return nil
	}
}

func flattenValue(v any) []string {
	switch t := v.(type) {
	case nil:
		return nil
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			out = append(out, fmt.Sprint(e))
		}
		return out
	default:
		return []string{fmt.Sprint(v)}
	}
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func stringSet(values []any) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		out[fmt.Sprint(v)] = true
	}
	return out
}
