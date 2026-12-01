package proxy

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"example.com/kibana-victorialogs-adapter/internal/query"
)

// translateESQLWhere parses an ES|QL WHERE condition (a bounded subset) and
// returns its LogsQL equivalent. Supported: field OP value joined by AND/OR with
// optional NOT; scalar literals; operators ==, !=, >, >=, <, <=, LIKE and IN.
func translateESQLWhere(expr string) (string, error) {
	return translateESQLWhereBound(expr, nil, nil)
}

func translateESQLWhereBound(expr string, params map[string]any, dateFields map[string]string) (string, error) {
	toks, err := tokenizeESQL(expr)
	if err != nil {
		return "", err
	}
	ps := &esqlParser{toks: toks, params: params, dateFields: dateFields}
	out, err := ps.parseOr()
	if err != nil {
		return "", err
	}
	if ps.pos != len(toks) {
		return "", esqlUnsupported("where", "ES|QL WHERE has unsupported syntax (trailing tokens)")
	}
	return out, nil
}

// combineESQL ANDs a WHERE clause into the base query. A "*" base is replaced.
func combineESQL(base, where string) string {
	if base == "*" || base == "" {
		return where
	}
	return fmt.Sprintf("(%s) AND (%s)", base, where)
}

func esqlUnsupported(feature, reason string) error {
	return &query.UnsupportedFeatureError{Kind: query.KindQuery, Feature: "esql:" + feature, Reason: reason}
}

type esqlTok struct{ kind, val string }

func tokenizeESQL(s string) ([]esqlTok, error) {
	var toks []esqlTok
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '"':
			val, end, err := esqlStringToken(s, i)
			if err != nil {
				return nil, err
			}
			toks = append(toks, esqlTok{"str", val})
			i = end
		case c == '?':
			start := i + 1
			if start >= len(s) || !isNamedParamStart(s[start]) {
				return nil, esqlUnsupported("where", "ES|QL WHERE expects a named parameter after ?")
			}
			i = start + 1
			for i < len(s) && (isNamedParamStart(s[i]) || s[i] >= '0' && s[i] <= '9') {
				i++
			}
			toks = append(toks, esqlTok{"param", s[start:i]})
		case c == '(':
			toks = append(toks, esqlTok{"lp", "("})
			i++
		case c == ')':
			toks = append(toks, esqlTok{"rp", ")"})
			i++
		case c == ',':
			toks = append(toks, esqlTok{"comma", ","})
			i++
		case strings.IndexByte("=!<>", c) >= 0:
			op := string(c)
			if i+1 < len(s) && s[i+1] == '=' {
				op += "="
				i++
			}
			toks = append(toks, esqlTok{"op", op})
			i++
		case unicode.IsDigit(rune(c)) || (c == '-' && i+1 < len(s) && unicode.IsDigit(rune(s[i+1]))):
			j := i
			if s[j] == '-' {
				j++
			}
			for j < len(s) && (unicode.IsDigit(rune(s[j])) || s[j] == '.') {
				j++
			}
			toks = append(toks, esqlTok{"num", s[i:j]})
			i = j
		case isIdentStart(c):
			j := i
			for j < len(s) && isIdentPart(s[j]) {
				j++
			}
			word := s[i:j]
			i = j
			switch strings.ToUpper(word) {
			case "AND":
				toks = append(toks, esqlTok{"and", "AND"})
			case "OR":
				toks = append(toks, esqlTok{"or", "OR"})
			case "NOT":
				toks = append(toks, esqlTok{"not", "NOT"})
			case "TRUE":
				toks = append(toks, esqlTok{"bool", "true"})
			case "FALSE":
				toks = append(toks, esqlTok{"bool", "false"})
			case "LIKE":
				toks = append(toks, esqlTok{"like", "LIKE"})
			case "IN":
				toks = append(toks, esqlTok{"in", "IN"})
			case "NULL":
				return nil, esqlUnsupported(strings.ToLower(word), "ES|QL "+strings.ToUpper(word)+" is not supported in WHERE")
			default:
				toks = append(toks, esqlTok{"id", word})
			}
		default:
			return nil, esqlUnsupported("where", fmt.Sprintf("ES|QL WHERE unsupported character %q", c))
		}
	}
	return toks, nil
}

func esqlStringToken(s string, start int) (string, int, error) {
	for i := start + 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			value, err := strconv.Unquote(s[start : i+1])
			if err != nil {
				return "", 0, esqlUnsupported("where", "ES|QL WHERE has an invalid string literal")
			}
			return value, i + 1, nil
		}
	}
	return "", 0, esqlUnsupported("where", "ES|QL WHERE has an unterminated string")
}

func isNamedParamStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isIdentStart(c byte) bool {
	return c == '@' || c == '.' || isNamedParamStart(c)
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

type esqlParser struct {
	toks       []esqlTok
	pos        int
	params     map[string]any
	dateFields map[string]string
}

func (p *esqlParser) peek() esqlTok {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return esqlTok{}
}

func (p *esqlParser) next() esqlTok {
	t := p.peek()
	p.pos++
	return t
}

func (p *esqlParser) parseOr() (string, error) {
	left, err := p.parseAnd()
	if err != nil {
		return "", err
	}
	for p.peek().kind == "or" {
		p.next()
		right, err := p.parseAnd()
		if err != nil {
			return "", err
		}
		left = fmt.Sprintf("(%s) OR (%s)", left, right)
	}
	return left, nil
}

func (p *esqlParser) parseAnd() (string, error) {
	left, err := p.parseNot()
	if err != nil {
		return "", err
	}
	for p.peek().kind == "and" {
		p.next()
		right, err := p.parseNot()
		if err != nil {
			return "", err
		}
		left = fmt.Sprintf("(%s) AND (%s)", left, right)
	}
	return left, nil
}

func (p *esqlParser) parseNot() (string, error) {
	if p.peek().kind == "not" {
		p.next()
		inner, err := p.parseNot()
		if err != nil {
			return "", err
		}
		return "NOT (" + inner + ")", nil
	}
	return p.parseComparison()
}

func (p *esqlParser) parseComparison() (string, error) {
	if p.peek().kind != "id" {
		return "", esqlUnsupported("where", "ES|QL WHERE expected a field name")
	}
	field := p.next().val
	dateType := p.dateFields[field]
	if field == "@timestamp" && dateType == "" {
		dateType = "date"
	}
	if p.peek().kind == "like" {
		p.next()
		vt, err := p.valueToken()
		if err != nil {
			return "", err
		}
		if vt.kind != "str" {
			return "", esqlUnsupported("where", "ES|QL LIKE expects a string")
		}
		return field + ":~" + strconv.Quote(likeToRegex(vt.val)), nil
	}
	if p.peek().kind == "in" {
		p.next()
		if p.peek().kind != "lp" {
			return "", esqlUnsupported("where", "ES|QL IN expects ( values )")
		}
		p.next()
		var vals []string
		for {
			tok, err := p.valueToken()
			if err != nil {
				return "", err
			}
			v, err := esqlValue(tok)
			if err != nil {
				return "", err
			}
			vals = append(vals, v)
			switch p.peek().kind {
			case "rp":
				p.next()
				return fmt.Sprintf("%s:in(%s)", field, strings.Join(vals, ", ")), nil
			case "comma":
				p.next()
			default:
				return "", esqlUnsupported("where", "ES|QL IN expects , or )")
			}
		}
	}
	if p.peek().kind != "op" {
		return "", esqlUnsupported("where", "ES|QL WHERE expected an operator")
	}
	op := p.next().val
	tok, err := p.valueToken()
	if err != nil {
		return "", err
	}
	if dateType == "date" || dateType == "date_nanos" || dateType == "datetime" {
		return esqlDateComparison(field, dateType, op, tok)
	}
	val, err := esqlValue(tok)
	if err != nil {
		return "", err
	}
	switch op {
	case "==":
		return field + ":" + val, nil
	case "!=":
		return "NOT " + field + ":" + val, nil
	case ">", ">=", "<", "<=":
		return field + ":" + op + val, nil
	default:
		return "", esqlUnsupported("where", "ES|QL WHERE unsupported operator "+op)
	}
}

func (p *esqlParser) valueToken() (esqlTok, error) {
	tok := p.next()
	if tok.kind != "param" {
		return tok, nil
	}
	value, ok := p.params[tok.val]
	if !ok {
		return esqlTok{}, esqlUnsupported("where", fmt.Sprintf("ES|QL WHERE parameter %q is not defined", tok.val))
	}
	switch v := value.(type) {
	case string:
		return esqlTok{"str", v}, nil
	case bool:
		return esqlTok{"bool", strconv.FormatBool(v)}, nil
	case json.Number, float64, float32, int, int64, uint64:
		raw := fmt.Sprint(v)
		if json.Valid([]byte(raw)) {
			return esqlTok{"num", raw}, nil
		}
	}
	return esqlTok{}, esqlUnsupported("where", fmt.Sprintf("ES|QL WHERE parameter %q must be a string, number or boolean", tok.val))
}

// likeToRegex converts an ES|QL/SQL LIKE pattern to a LogsQL regex: % → .*, _ → .,
// every other regex metacharacter escaped.
func likeToRegex(pattern string) string {
	var b strings.Builder
	for _, r := range pattern {
		switch r {
		case '%':
			b.WriteString(".*")
		case '_':
			b.WriteByte('.')
		default:
			if strings.ContainsRune(`\.+*?()|[]{}^$`, r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

// esqlValue renders a WHERE literal as the LogsQL value fragment.
func esqlValue(t esqlTok) (string, error) {
	switch t.kind {
	case "str":
		return strconv.Quote(t.val), nil
	case "num", "bool":
		return t.val, nil
	default:
		return "", esqlUnsupported("where", "ES|QL WHERE expected a string, number, or boolean literal")
	}
}
