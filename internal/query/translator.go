package query

// Translator wraps a Registry. Build once at startup via New() and inject into proxy.
type Translator struct {
	registry *Registry
}

// New returns a Translator with all built-in handlers registered.
func New() *Translator {
	reg := NewRegistry()
	reg.Register(&MatchAllHandler{})
	reg.Register(&TermHandler{})
	reg.Register(&RangeHandler{})
	reg.Register(NewBoolHandler(reg))
	reg.Register(&QueryStringHandler{})
	reg.Register(&WildcardHandler{})
	reg.Register(&ExistsHandler{})
	reg.Register(&PrefixHandler{})
	reg.Register(&RegexpHandler{})
	reg.Register(&FuzzyHandler{})
	reg.Register(&MatchHandler{})
	reg.Register(&MatchPhraseHandler{})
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

// Translate converts ES Query DSL JSON bytes to a LogsQL query string.
func (t *Translator) Translate(body []byte) (string, error) {
	node, err := Parse(body)
	if err != nil {
		return "", err
	}
	return t.registry.Translate(node)
}
