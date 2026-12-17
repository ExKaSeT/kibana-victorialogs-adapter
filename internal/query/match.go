package query

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// MatchNode is the ES "match" query: a full-text term match. Operator "and"
// requires every whitespace-delimited term; any other value ORs them. VL has no
// scoring, so each term becomes a phrase filter.
type MatchNode struct {
	Field, Query, Operator string
	phrase                 bool
	streamExact            bool
}

func (n *MatchNode) NodeType() string { return "match" }

type MatchHandler struct {
	fieldTypes     map[string]string
	unknownAsText  bool
	keywordAliases keywordAliases
}

func (h *MatchHandler) QueryType() string { return "match" }

func (h *MatchHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*MatchNode)
	if !ok {
		return "", fmt.Errorf("match handler: wrong node type")
	}
	if n.Query == "" {
		return "", ErrMatchNone
	}
	field := h.keywordAliases.source(n.Field)
	typ := h.fieldTypes[n.Field]
	switch matchOperation(field, typ, false, h.unknownAsText) {
	case scalarMatch:
		return matchScalar(field, typ, n.Query)
	case nativeMatch:
		return matchText(n.Field, n.Query, n.Operator), nil
	}
	terms := splitTerms(n.Query)
	if len(terms) == 0 {
		return matchAllLogsQL, nil
	}
	if n.phrase {
		return vlPhrase(n.Field, regexp.QuoteMeta(n.Query)), nil
	}
	esc := escapeTerms(terms)
	if n.Operator == "and" {
		parts := make([]string, len(esc))
		for i, t := range esc {
			parts[i] = vlPhrase(field, t)
		}
		return strings.Join(parts, " AND "), nil
	}
	return vlPhrase(n.Field, strings.Join(esc, "|")), nil
}

// MatchPhraseNode represents a phrase query on a text or keyword field.
type MatchPhraseNode struct {
	Field, Query string
	streamExact  bool
}

func (n *MatchPhraseNode) NodeType() string { return "match_phrase" }

type MatchPhraseHandler struct {
	fieldTypes     map[string]string
	keywordAliases keywordAliases
}

func (h *MatchPhraseHandler) QueryType() string { return "match_phrase" }

func (h *MatchPhraseHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*MatchPhraseNode)
	if !ok {
		return "", fmt.Errorf("match_phrase handler: wrong node type")
	}
	if n.Query == "" {
		return "", ErrMatchNone
	}
	field := h.keywordAliases.source(n.Field)
	typ := h.fieldTypes[n.Field]
	switch matchOperation(field, typ, true, false) {
	case scalarMatch:
		return matchScalar(field, typ, n.Query)
	case nativeMatch:
		return strconv.Quote(n.Field) + ":" + strconv.Quote(n.Query), nil
	}
	return exactValue(n.Field, n.Query), nil
}

type matchKind int

const (
	scalarMatch matchKind = iota
	nativeMatch
	regexpMatch
	exactPhraseMatch
)

// matchOperation is shared by the handlers and filter planner. A match on an
// unmapped field can use regexp, while a match_phrase on the same field is exact.
func matchOperation(field, typ string, phrase, unknownAsText bool) matchKind {
	switch {
	case isNumericFieldType(typ), typ == "boolean", typ == "keyword", typ == "constant_keyword", typ == "wildcard", field == "_id":
		return scalarMatch
	case typ == "text", !phrase && typ == "" && unknownAsText:
		return nativeMatch
	case phrase:
		return exactPhraseMatch
	default:
		return regexpMatch
	}
}

func matchScalar(field, typ, value string) (string, error) {
	switch {
	case isNumericFieldType(typ):
		if err := validateNumber(typ, value); err != nil {
			return "", err
		}
		switch typ {
		case "byte", "short", "integer", "long":
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return "", &FieldValueError{Type: "number_format_exception", Reason: fmt.Sprintf("For input string: %q", value)}
			}
			return exactValue(field, strconv.FormatInt(n, 10)), nil
		case "unsigned_long":
			n, err := strconv.ParseUint(value, 10, 64)
			if err != nil {
				return "", &FieldValueError{Type: "number_format_exception", Reason: fmt.Sprintf("For input string: %q", value)}
			}
			return exactValue(field, strconv.FormatUint(n, 10)), nil
		}
		return strconv.Quote(field) + ":range[" + value + "," + value + "]", nil
	case typ == "boolean":
		if value != "true" && value != "false" {
			return "", &FieldValueError{Type: "illegal_argument_exception", Reason: fmt.Sprintf("failed to parse boolean value %q", value)}
		}
		return exactValue(field, value), nil
	default:
		return exactValue(field, value), nil
	}
}

func matchText(field, value, operator string) string {
	terms := strings.Fields(value)
	if len(terms) == 0 {
		return matchAllLogsQL
	}
	for i, term := range terms {
		terms[i] = strconv.Quote(field) + ":" + strconv.Quote(term)
	}
	if operator == "and" {
		return "(" + strings.Join(terms, " AND ") + ")"
	}
	return "(" + strings.Join(terms, " OR ") + ")"
}

// MatchPhrasePrefixNode is the ES "match_phrase_prefix" query: the phrase with
// its final token treated as a prefix (matches any continuation).
type MatchPhrasePrefixNode struct {
	Field, Query string
}

func (n *MatchPhrasePrefixNode) NodeType() string { return "match_phrase_prefix" }

type MatchPhrasePrefixHandler struct{ keywordAliases keywordAliases }

func (h *MatchPhrasePrefixHandler) QueryType() string { return "match_phrase_prefix" }

func (h *MatchPhrasePrefixHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*MatchPhrasePrefixNode)
	if !ok {
		return "", fmt.Errorf("match_phrase_prefix handler: wrong node type")
	}
	return vlPhrase(h.keywordAliases.source(n.Field), prefixExpr(n.Query)), nil
}

// MatchBoolPrefixNode is the ES "match_bool_prefix" query: every term but the
// last is an exact match; the last is a prefix. The operator field, when "or",
// joins with OR (default AND).
type MatchBoolPrefixNode struct {
	Field, Query, Operator string
}

func (n *MatchBoolPrefixNode) NodeType() string { return "match_bool_prefix" }

type MatchBoolPrefixHandler struct{ keywordAliases keywordAliases }

func (h *MatchBoolPrefixHandler) QueryType() string { return "match_bool_prefix" }

func (h *MatchBoolPrefixHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*MatchBoolPrefixNode)
	if !ok {
		return "", fmt.Errorf("match_bool_prefix handler: wrong node type")
	}
	terms := splitTerms(n.Query)
	if len(terms) == 0 {
		return matchAllLogsQL, nil
	}
	esc := escapeTerms(terms)
	field := h.keywordAliases.source(n.Field)
	parts := make([]string, len(esc))
	for i, t := range esc {
		if i == len(esc)-1 {
			parts[i] = vlPhrase(field, t+prefixAny)
			continue
		}
		parts[i] = vlPhrase(field, t)
	}
	sep := " AND "
	if n.Operator == "or" {
		sep = " OR "
	}
	return strings.Join(parts, sep), nil
}

// prefixAny matches zero or more non-space, non-quote characters; appended to a
// token to turn it into a prefix inside a VL phrase filter.
const prefixAny = `[^ "]*`

// prefixExpr turns a phrase into a prefix expression: the final token gains the
// prefixAny suffix, earlier tokens stay literal (all regex-escaped).
func prefixExpr(phrase string) string {
	idx := strings.LastIndex(phrase, " ")
	if idx < 0 {
		return regexp.QuoteMeta(phrase) + prefixAny
	}
	return regexp.QuoteMeta(phrase[:idx]) + " " + regexp.QuoteMeta(phrase[idx+1:]) + prefixAny
}

// splitTerms returns the non-empty whitespace-delimited terms of a query string.
func splitTerms(q string) []string {
	return strings.Fields(q)
}

// escapeTerms regex-escapes each term so special characters are matched literally.
func escapeTerms(terms []string) []string {
	esc := make([]string, len(terms))
	for i, t := range terms {
		esc[i] = regexp.QuoteMeta(t)
	}
	return esc
}

// vlPhrase renders the escaped regular expression used for phrase matching.
func vlPhrase(field, s string) string {
	return FormatField(field) + ":~" + strconv.Quote(s)
}
