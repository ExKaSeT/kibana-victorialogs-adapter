package proxy

import (
	"context"
	"encoding/json"
	"html"
	"path"

	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
)

type highlightRequest struct {
	Fields   map[string]json.RawMessage `json:"fields"`
	PreTags  []string                   `json:"pre_tags"`
	PostTags []string                   `json:"post_tags"`
	Encoder  string                     `json:"encoder"`
}

func readHighlight(body []byte) *highlightRequest {
	var req struct {
		Highlight *highlightRequest `json:"highlight"`
	}
	if json.Unmarshal(body, &req) != nil || req.Highlight == nil || len(req.Highlight.Fields) == 0 {
		return nil
	}
	return req.Highlight
}

func applyHighlights(ctx context.Context, hits []response.ESHit, body []byte) error {
	if err := searchBudgetError(ctx); err != nil {
		return err
	}
	if len(hits) == 0 {
		return nil
	}
	req := readHighlight(body)
	if req == nil {
		return nil
	}
	node, err := query.Parse(body)
	if err != nil {
		return nil
	}
	phrases := keywordPhrases(node)
	pre, post := "<em>", "</em>"
	if len(req.PreTags) > 0 && len(req.PostTags) > 0 {
		pre, post = req.PreTags[0], req.PostTags[0]
	}
	for i := range hits {
		if i%256 == 0 {
			if err := searchBudgetError(ctx); err != nil {
				return err
			}
		}
		hit := &hits[i]
		for _, phrase := range phrases {
			value, ok := hit.Source[phrase.Field].(string)
			if !ok || value != phrase.Query || !req.includes(phrase.Field) {
				continue
			}
			if req.Encoder == "html" {
				value = html.EscapeString(value)
			}
			if hit.Highlight == nil {
				hit.Highlight = make(map[string][]string)
			}
			hit.Highlight[phrase.Field] = []string{pre + value + post}
		}
	}
	return searchBudgetError(ctx)
}

func keywordPhrases(node query.ASTNode) []*query.MatchPhraseNode {
	switch node := node.(type) {
	case *query.MatchPhraseNode:
		return []*query.MatchPhraseNode{node}
	case *query.BoolNode:
		var phrases []*query.MatchPhraseNode
		for _, clauses := range [][]query.ASTNode{node.Must, node.Filter, node.Should} {
			for _, child := range clauses {
				phrases = append(phrases, keywordPhrases(child)...)
			}
		}
		return phrases
	}
	return nil
}

func (r *highlightRequest) includes(field string) bool {
	for pattern := range r.Fields {
		if ok, _ := path.Match(pattern, field); pattern == field || pattern == "*" || ok {
			return true
		}
	}
	return false
}
