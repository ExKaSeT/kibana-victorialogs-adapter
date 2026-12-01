package proxy

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"example.com/kibana-victorialogs-adapter/internal/query"
)

// esqlEval is a parsed `EVAL alias = expression` clause; expr is evaluated per
// row (VictoriaLogs does not compute EVAL, so it runs in-proxy on the result).
type esqlEval struct {
	alias string
	expr  evalExpr
}

type evalExpr interface {
	eval(row map[string]any) any
}

type evalNum struct{ v float64 }

func (e evalNum) eval(_ map[string]any) any { return e.v }

type evalField struct{ name string }

func (e evalField) eval(row map[string]any) any {
	if row == nil {
		return nil
	}
	switch v := row[e.name].(type) {
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return f
		}
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return nil
}

type evalBinary struct {
	op   byte
	l, r evalExpr
}

func (e evalBinary) eval(row map[string]any) any {
	lv := e.l.eval(row)
	rv := e.r.eval(row)
	if lv == nil || rv == nil {
		return nil
	}
	l, r := lv.(float64), rv.(float64)
	switch e.op {
	case '+':
		return l + r
	case '-':
		return l - r
	case '*':
		return l * r
	case '/':
		if r == 0 {
			return nil
		}
		return l / r
	}
	return nil
}

// parseESQLEval parses "alias = <arithmetic expression>" into an esqlEval.
// Supported: numeric literals, field references (incl. @timestamp/_time),
// + - * / with precedence and parentheses. Anything else is unsupported.
func parseESQLEval(rest string) (*esqlEval, error) {
	eq := strings.Index(rest, "=")
	if eq < 0 {
		return nil, esqlUnsupported("eval", "ES|QL EVAL must be 'alias = expression'")
	}
	alias := strings.TrimSpace(rest[:eq])
	expr, err := parseEvalExpr(strings.TrimSpace(rest[eq+1:]))
	if err != nil {
		return nil, err
	}
	if alias == "" {
		return nil, esqlUnsupported("eval", "ES|QL EVAL needs an alias")
	}
	return &esqlEval{alias: alias, expr: expr}, nil
}

// --- minimal Pratt-ish recursive-descent parser for arithmetic ---

type evalTokens struct {
	toks []evalTok
	pos  int
}

type evalTok struct {
	kind string
	val  string
} // "num","field","op","lp","rp"

func parseEvalExpr(s string) (evalExpr, error) {
	toks, err := tokenizeEval(s)
	if err != nil {
		return nil, err
	}
	ps := &evalTokens{toks: toks}
	e, err := ps.parseAdd()
	if err != nil {
		return nil, err
	}
	if ps.pos != len(toks) {
		return nil, esqlUnsupported("eval", "ES|QL EVAL expression has trailing tokens")
	}
	return e, nil
}

func (p *evalTokens) peek() evalTok {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return evalTok{}
}
func (p *evalTokens) next() evalTok { t := p.peek(); p.pos++; return t }

func (p *evalTokens) parseAdd() (evalExpr, error) {
	left, err := p.parseMul()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == "op" && (p.peek().val == "+" || p.peek().val == "-") {
		op := p.next().val[0]
		right, err := p.parseMul()
		if err != nil {
			return nil, err
		}
		left = evalBinary{op: op, l: left, r: right}
	}
	return left, nil
}

func (p *evalTokens) parseMul() (evalExpr, error) {
	left, err := p.parseFactor()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == "op" && (p.peek().val == "*" || p.peek().val == "/") {
		op := p.next().val[0]
		right, err := p.parseFactor()
		if err != nil {
			return nil, err
		}
		left = evalBinary{op: op, l: left, r: right}
	}
	return left, nil
}

func (p *evalTokens) parseFactor() (evalExpr, error) {
	t := p.peek()
	switch t.kind {
	case "num":
		p.next()
		f, _ := strconv.ParseFloat(t.val, 64)
		return evalNum{v: f}, nil
	case "field":
		p.next()
		return evalField{name: t.val}, nil
	case "lp":
		p.next()
		e, err := p.parseAdd()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != "rp" {
			return nil, esqlUnsupported("eval", "ES|QL EVAL expected )")
		}
		p.next()
		return e, nil
	}
	return nil, esqlUnsupported("eval", "ES|QL EVAL expected a field, number, or (")
}

func tokenizeEval(s string) ([]evalTok, error) {
	var toks []evalTok
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case c == '(':
			toks = append(toks, evalTok{"lp", "("})
			i++
		case c == ')':
			toks = append(toks, evalTok{"rp", ")"})
			i++
		case strings.IndexByte("+-*/", c) >= 0:
			toks = append(toks, evalTok{"op", string(c)})
			i++
		case unicode.IsDigit(rune(c)):
			j := i
			for j < len(s) && (unicode.IsDigit(rune(s[j])) || s[j] == '.') {
				j++
			}
			toks = append(toks, evalTok{"num", s[i:j]})
			i = j
		case isIdentStart(c):
			j := i
			for j < len(s) && isIdentPart(s[j]) {
				j++
			}
			word := s[i:j]
			up := strings.ToUpper(word)
			if up == "AND" || up == "OR" || up == "NOT" {
				return nil, &query.UnsupportedFeatureError{Kind: query.KindQuery, Feature: "esql:eval", Reason: "ES|QL EVAL boolean operators are not supported"}
			}
			toks = append(toks, evalTok{"field", esFieldToVL(word)})
			i = j
		default:
			return nil, esqlUnsupported("eval", fmt.Sprintf("ES|QL EVAL unsupported character %q", c))
		}
	}
	return toks, nil
}
