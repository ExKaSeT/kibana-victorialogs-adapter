package query

type ASTNode interface {
	NodeType() string
}

type MatchAllNode struct{}

func (n *MatchAllNode) NodeType() string { return "match_all" }

type TermNode struct {
	Field       string
	Value       string
	streamExact bool
}

func (n *TermNode) NodeType() string { return "term" }

type RangeCondition struct {
	Op    string
	Value string
}

type RangeNode struct {
	Field      string
	TimeZone   string
	Format     string
	Conditions []RangeCondition
}

func (n *RangeNode) NodeType() string { return "range" }

type BoolNode struct {
	Must                []ASTNode
	Filter              []ASTNode
	Should              []ASTNode
	MustNot             []ASTNode
	MinimumShouldMatch  int
	DisablePureNegative bool
}

func (n *BoolNode) NodeType() string { return "bool" }

type QueryStringNode struct {
	Query  string
	Fields []string
}

func (n *QueryStringNode) NodeType() string { return "query_string" }

type WildcardNode struct {
	Field   string
	Pattern string
}

func (n *WildcardNode) NodeType() string { return "wildcard" }

type ExistsNode struct {
	Field string
}

func (n *ExistsNode) NodeType() string { return "exists" }

type PrefixNode struct {
	Field  string
	Prefix string
}

func (n *PrefixNode) NodeType() string { return "prefix" }
