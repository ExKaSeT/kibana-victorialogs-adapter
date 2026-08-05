package query

type Handler interface {
	QueryType() string
	Translate(node ASTNode) (string, error)
}

type Registry struct {
	handlers map[string]Handler
}

func NewRegistry() *Registry {
	return &Registry{handlers: make(map[string]Handler)}
}

func (r *Registry) Register(h Handler) {
	r.handlers[h.QueryType()] = h
}

func (r *Registry) Translate(node ASTNode) (string, error) {
	h, ok := r.handlers[node.NodeType()]
	if !ok {
		return "", &UnsupportedFeatureError{Kind: KindQuery, Feature: node.NodeType(), Reason: "no LogsQL translation"}
	}
	return h.Translate(node)
}
