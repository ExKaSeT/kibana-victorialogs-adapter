package query

// Translator wraps a Registry. Build once at startup via New() and inject into proxy.
type Translator struct {
	registry *Registry
}

// New returns a Translator with all built-in handlers registered.
func New() *Translator {
	return newTranslator(nil, nil)
}

func newTranslator(defaultFields []string, fieldTypes map[string]string) *Translator {
	reg := NewRegistry()
	reg.Register(&MatchAllHandler{})
	reg.Register(&TermHandler{})
	reg.Register(&RangeHandler{FieldTypes: fieldTypes})
	reg.Register(NewBoolHandler(reg))
	reg.Register(&QueryStringHandler{fieldTypes: fieldTypes})
	reg.Register(&WildcardHandler{fieldTypes: fieldTypes})
	reg.Register(&ExistsHandler{})
	reg.Register(&PrefixHandler{})
	reg.Register(&RegexpHandler{})
	reg.Register(&FuzzyHandler{})
	reg.Register(&MatchHandler{fieldTypes: fieldTypes})
	reg.Register(multiMatchHandler{defaultFields: defaultFields})
	reg.Register(&MatchPhraseHandler{fieldTypes: fieldTypes})
	reg.Register(&MatchPhrasePrefixHandler{})
	reg.Register(&MatchBoolPrefixHandler{})
	reg.Register(&TermsHandler{})
	reg.Register(&MatchNoneHandler{})
	reg.Register(&wrapperHandler{queryType: "constant_score", registry: reg})
	reg.Register(&wrapperHandler{queryType: "function_score", registry: reg})
	reg.Register(&wrapperHandler{queryType: "boosting", registry: reg})
	reg.Register(&DisMaxHandler{registry: reg})
	return &Translator{registry: reg}
}

// WithDefaultFields scopes fieldless multi_match clauses without changing the
// translator shared by concurrent requests.
func (t *Translator) WithDefaultFields(fields []string) *Translator {
	return t.WithLogFields(fields, nil)
}

// WithLogFields scopes translation to the selected log indices.
func (t *Translator) WithLogFields(defaultFields []string, fieldTypes map[string]string) *Translator {
	if len(defaultFields) == 0 && len(fieldTypes) == 0 {
		return t
	}
	return newTranslator(defaultFields, fieldTypes)
}

// Translate converts ES Query DSL JSON bytes to a LogsQL query string.
func (t *Translator) Translate(body []byte) (string, error) {
	node, err := Parse(body)
	if err != nil {
		return "", err
	}
	return t.registry.Translate(node)
}
