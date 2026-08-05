package query

// matchAllLogsQL matches every log line in LogsQL.
const matchAllLogsQL = "*"

type MatchAllHandler struct{}

func (h *MatchAllHandler) QueryType() string { return "match_all" }

func (h *MatchAllHandler) Translate(_ ASTNode) (string, error) {
	return matchAllLogsQL, nil
}
