package query

import (
	"maps"

	"example.com/kibana-victorialogs-adapter/internal/logfields"
)

// Translator wraps a Registry. Build once at startup via New() and inject into proxy.
type Translator struct {
	registry *Registry
	plan     filterPlan
}

// New returns a Translator with all built-in handlers registered.
func New() *Translator {
	return newTranslator(nil, nil, false, nil, nil)
}

// NewESQLFilter uses text matching when a filter field's mapping is unknown.
// The field cache can be cold when ES|QL runs its first query.
func NewESQLFilter(defaultFields []string, fieldTypes map[string]string) *Translator {
	return newTranslator(defaultFields, fieldTypes, true, nil, nil)
}

func newTranslator(defaultFields []string, declaredTypes map[string]string, unknownMatchAsText bool, streamLabels map[string]string, aliases keywordAliases) *Translator {
	fieldTypes := map[string]string{logfields.Message: "text"}
	maps.Copy(fieldTypes, declaredTypes)
	for field := range aliases {
		fieldTypes[field] = "keyword"
	}
	reg := NewRegistry()
	reg.Register(&MatchAllHandler{})
	reg.Register(&TermHandler{keywordAliases: aliases, streamLabels: streamLabels})
	reg.Register(&RangeHandler{FieldTypes: fieldTypes, keywordAliases: aliases})
	plan := filterPlan{fieldTypes: fieldTypes, aliases: aliases, labels: streamLabels, unknownMatchAsText: unknownMatchAsText}
	reg.Register(&BoolHandler{registry: reg, plan: plan})
	reg.Register(&QueryStringHandler{fieldTypes: fieldTypes, keywordAliases: aliases})
	reg.Register(&WildcardHandler{fieldTypes: fieldTypes, keywordAliases: aliases})
	reg.Register(&ExistsHandler{keywordAliases: aliases})
	reg.Register(&PrefixHandler{keywordAliases: aliases})
	reg.Register(&RegexpHandler{keywordAliases: aliases})
	reg.Register(&FuzzyHandler{keywordAliases: aliases})
	reg.Register(&MatchHandler{fieldTypes: fieldTypes, unknownAsText: unknownMatchAsText, keywordAliases: aliases})
	reg.Register(multiMatchHandler{defaultFields: defaultFields, keywordAliases: aliases})
	reg.Register(&MatchPhraseHandler{fieldTypes: fieldTypes, keywordAliases: aliases})
	reg.Register(&MatchPhrasePrefixHandler{keywordAliases: aliases})
	reg.Register(&MatchBoolPrefixHandler{keywordAliases: aliases})
	reg.Register(&TermsHandler{keywordAliases: aliases})
	reg.Register(&MatchNoneHandler{})
	reg.Register(&wrapperHandler{queryType: "constant_score", registry: reg})
	reg.Register(&wrapperHandler{queryType: "function_score", registry: reg})
	reg.Register(&wrapperHandler{queryType: "boosting", registry: reg})
	reg.Register(&DisMaxHandler{registry: reg})
	return &Translator{registry: reg, plan: plan}
}

// WithDefaultFields scopes fieldless multi_match clauses without changing the
// translator shared by concurrent requests.
func (t *Translator) WithDefaultFields(fields []string) *Translator {
	return t.WithLogFields(fields, nil, nil)
}

// WithLogFields scopes translation to the selected log indices.
func (t *Translator) WithLogFields(defaultFields []string, fieldTypes map[string]string, keywordAliases map[string]string) *Translator {
	return t.WithStreamFields(defaultFields, fieldTypes, nil, keywordAliases)
}

// WithStreamFields also enables stream selectors for unambiguous inferred keyword fields.
func (t *Translator) WithStreamFields(defaultFields []string, fieldTypes, streamLabels, keywordAliases map[string]string) *Translator {
	if len(defaultFields) == 0 && len(fieldTypes) == 0 && len(keywordAliases) == 0 && len(streamLabels) == 0 {
		return t
	}
	return newTranslator(defaultFields, fieldTypes, false, streamLabels, keywordAliases)
}

// Translate converts ES Query DSL JSON bytes to a LogsQL query string.
func (t *Translator) Translate(body []byte) (string, error) {
	filter, _, err := t.SearchFilters(body)
	return filter, err
}

// SearchFilters returns equivalent filters for aggregations and bounded pages.
// For a standalone exclusion the last-N search pays the stream selector cost
// repeatedly. The row filter is faster there, while counts can skip streams.
func (t *Translator) SearchFilters(body []byte) (string, string, error) {
	node, err := Parse(body)
	if err != nil {
		return "", "", err
	}
	if hasQueryPipeline(node) {
		return "", "", &UnsupportedFeatureError{Kind: KindQuery, Feature: "query_string", Reason: "fieldless query strings cannot contain LogsQL pipelines"}
	}
	t.plan.mergeExclusions(node)
	var selectors []streamCondition
	if len(t.plan.labels) != 0 {
		node = takeStreamConditions(node, t.plan.labels, &selectors)
	}
	filter, err := t.registry.Translate(node)
	if err != nil {
		return "", "", err
	}
	if HasPipeline(filter) {
		return "", "", &UnsupportedFeatureError{Kind: KindQuery, Feature: "filter", Reason: "query filters cannot contain LogsQL pipelines"}
	}
	full := prependStreamSelector(renderStreamConditions(selectors), filter)
	if filter == matchAllLogsQL && len(selectors) == 1 && selectors[0].negate {
		s := selectors[0]
		// The extracted label is already the physical field name.
		row, err := (&TermsHandler{}).Translate(&TermsNode{Field: s.label, Values: s.values})
		if err != nil {
			return "", "", err
		}
		return full, "NOT " + row, nil
	}
	return full, full, nil
}
