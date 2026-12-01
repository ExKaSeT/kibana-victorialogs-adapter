package proxy

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	esqlDefaultLimit = 1000
	esqlMaxLimit     = 10000
)

type esqlPlan struct {
	pipes     []string
	types     map[string]string
	stats     []esqlStatMetric
	statInput map[string]string
	evals     []esqlEval
	keep      []string
	empty     bool
}

type esqlStage struct {
	prefix string
	cmd    string
	rest   string
}

type esqlSyntaxError string

func (e esqlSyntaxError) Error() string { return string(e) }

func (s esqlStage) syntax(offset int, reason string) error {
	prefix := s.prefix + s.rest[:offset]
	line := strings.Count(prefix, "\n") + 1
	column := utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:]) + 1
	return esqlSyntaxError(fmt.Sprintf("line %d:%d: %s", line, column, reason))
}

var esqlIndexPattern = regexp.MustCompile(`^[a-zA-Z0-9._?*-]+$`)

func parseESQLSource(statement string) ([]esqlStage, string, error) {
	rawStages := splitTopLevel(statement, '|')
	stages := make([]esqlStage, 0, len(rawStages))
	offset := 0
	for _, raw := range rawStages {
		stage := strings.TrimLeftFunc(raw, unicode.IsSpace)
		start := offset + len(raw) - len(stage)
		cmd := stage
		if i := strings.IndexFunc(stage, unicode.IsSpace); i >= 0 {
			cmd = stage[:i]
		}
		rest := strings.TrimLeftFunc(stage[len(cmd):], unicode.IsSpace)
		stages = append(stages, esqlStage{statement[:start+len(stage)-len(rest)], cmd, strings.TrimSpace(rest)})
		offset += len(raw) + 1
	}
	first := stages[0]
	if !strings.EqualFold(first.cmd, "FROM") {
		switch strings.ToUpper(first.cmd) {
		case "ROW", "SHOW", "EXPLAIN":
			return nil, "", esqlUnsupported("source", "ES|QL supports only FROM as a source")
		}
		at := esqlStage{prefix: statement[:len(statement)-len(strings.TrimLeftFunc(statement, unicode.IsSpace))]}
		return nil, "", at.syntax(0, fmt.Sprintf("mismatched input '%s' expecting a source command", first.cmd))
	}
	if !esqlIndexPattern.MatchString(first.rest) {
		return nil, "", esqlUnsupported("source", "ES|QL FROM expects a single index or index pattern")
	}
	return stages[1:], first.rest, nil
}

func compileESQL(stages []esqlStage, base string, types map[string]string, params map[string]any) (*esqlPlan, error) {
	plan := &esqlPlan{pipes: []string{base}, types: maps.Clone(types)}
	var bucket *esqlDateBucket
	tailLimit := esqlDefaultLimit
	for _, stage := range stages {
		cmd := strings.ToUpper(stage.cmd)
		if bucket != nil && cmd != "STATS" {
			return nil, esqlUnsupported("eval", "ES|QL DATE_TRUNC must be followed by STATS BY its alias")
		}
		if len(plan.evals) != 0 && cmd != "EVAL" && cmd != "LIMIT" && cmd != "KEEP" {
			return nil, esqlUnsupported("eval", "ES|QL arithmetic EVAL supports only EVAL, LIMIT or KEEP afterwards")
		}
		switch cmd {
		case "WHERE":
			filter, err := stage.where(params, plan.types)
			if err != nil {
				return nil, err
			}
			if len(plan.pipes) == 1 {
				plan.pipes[0] = combineESQL(plan.pipes[0], filter)
			} else {
				plan.add("filter " + filter)
			}
		case "LIMIT":
			n, err := stage.limit()
			if err != nil {
				return nil, err
			}
			plan.limit(n)
			tailLimit = 0
		case "SORT":
			if err := plan.sort(stage.rest); err != nil {
				return nil, err
			}
		case "KEEP":
			if err := plan.project(stage.rest); err != nil {
				return nil, err
			}
		case "STATS":
			if err := plan.aggregate(stage.rest, bucket); err != nil {
				return nil, err
			}
			bucket = nil
			tailLimit = esqlDefaultLimit
		case "EVAL":
			var err error
			bucket, err = plan.eval(stage.rest)
			if err != nil {
				return nil, err
			}
		case "":
			return nil, stage.syntax(0, "missing processing command after '|'")
		default:
			return nil, esqlUnsupported(strings.ToLower(stage.cmd), "unsupported ES|QL stage "+stage.cmd)
		}
	}
	if bucket != nil {
		return nil, esqlUnsupported("eval", "ES|QL DATE_TRUNC must be followed by STATS BY its alias")
	}
	if tailLimit > 0 && !plan.empty {
		plan.limit(tailLimit)
	}
	return plan, nil
}

func (p *esqlPlan) add(pipe string) { p.pipes = append(p.pipes, pipe) }

func (s esqlStage) where(params map[string]any, types map[string]string) (string, error) {
	if id, ok := strings.CutSuffix(s.rest, "*"); ok && bareESQLStatsName(id) {
		return "", s.syntax(len(id), fmt.Sprintf("no viable alternative at input '%s'", s.rest))
	}
	return translateESQLWhereBound(s.rest, params, types)
}

func (s esqlStage) limit() (int, error) {
	digits := strings.TrimLeft(s.rest, "0123456789")
	if digits != "" {
		token := strings.Fields(digits)[0]
		offset := len(s.rest) - len(strings.TrimLeftFunc(digits, unicode.IsSpace))
		if len(digits) == len(s.rest) {
			return 0, s.syntax(offset, fmt.Sprintf("mismatched input '%s' expecting an integer", token))
		}
		return 0, s.syntax(offset, fmt.Sprintf("extraneous input '%s' expecting end of command", token))
	}
	n, err := strconv.ParseUint(s.rest, 10, 64)
	if err != nil {
		return 0, s.syntax(0, "LIMIT requires a non-negative integer")
	}
	return int(min(n, esqlMaxLimit)), nil
}

func (p *esqlPlan) limit(n int) {
	if n == 0 {
		p.empty = true
		p.add("filter NOT *")
		return
	}
	value := "limit " + strconv.Itoa(n)
	last := len(p.pipes) - 1
	if last > 0 && strings.HasPrefix(p.pipes[last], "sort by (") && strings.HasSuffix(p.pipes[last], ")") {
		p.pipes[last] += " " + value
		return
	}
	p.add(value)
}

func (p *esqlPlan) sort(rest string) error {
	var keys []string
	for _, clause := range splitTopLevel(rest, ',') {
		parts := strings.Fields(clause)
		if len(parts) < 1 || len(parts) > 2 || !bareESQLStatsName(parts[0]) {
			return esqlUnsupported("sort", "ES|QL SORT expects field names with optional ASC or DESC")
		}
		direction := "asc"
		if len(parts) == 2 {
			direction = strings.ToLower(parts[1])
			if direction != "asc" && direction != "desc" {
				return esqlUnsupported("sort", "ES|QL SORT expects ASC or DESC")
			}
		}
		keys = append(keys, esFieldToVL(parts[0])+" "+direction)
	}
	p.add("sort by (" + strings.Join(keys, ", ") + ")")
	return nil
}

func (p *esqlPlan) project(rest string) error {
	fields, types := splitTopLevel(rest, ','), make(map[string]string)
	rawFields := make([]string, 0, len(fields))
	for i, field := range fields {
		field = strings.TrimSpace(field)
		if !bareESQLStatsName(field) {
			return esqlUnsupported("keep", "ES|QL KEEP expects a list of field names")
		}
		fields[i], types[field] = field, p.types[field]
		rawFields = append(rawFields, esFieldToVL(field))
	}
	p.keep, p.types = fields, types
	if len(p.evals) == 0 {
		p.add("fields " + strings.Join(rawFields, ", "))
	}
	return nil
}

func (p *esqlPlan) eval(rest string) (*esqlDateBucket, error) {
	bucket, err := parseESQLDateBucket(rest, p.types)
	if err != nil || bucket != nil {
		return bucket, err
	}
	eval, err := parseESQLEval(rest)
	if err != nil {
		return nil, err
	}
	if !bareESQLStatsName(eval.alias) {
		return nil, esqlUnsupported("eval", "ES|QL EVAL expects a field name for the alias")
	}
	p.types[eval.alias] = "double"
	p.evals = append(p.evals, *eval)
	if len(p.keep) != 0 && !slices.Contains(p.keep, eval.alias) {
		p.keep = append(p.keep, eval.alias)
	}
	return nil, nil
}

func (p *esqlPlan) aggregate(rest string, bucket *esqlDateBucket) error {
	metrics, groups, err := parseESQLStats(rest)
	if err != nil {
		return err
	}
	output := make(map[string]string)
	for _, group := range groups {
		output[esqlOutName(group)] = p.types[esqlOutName(group)]
	}
	if bucket != nil {
		if len(groups) != 1 || groups[0] != esFieldToVL(bucket.alias) {
			return esqlUnsupported("stats", "ES|QL DATE_TRUNC requires grouping by its alias")
		}
		output[bucket.alias] = bucket.fieldType
		groups[0] = bucket.source + ":" + bucket.step
	}
	p.pipes = append(p.pipes, strings.TrimPrefix(buildStatsQuery("", groups, metrics), " | "))
	if bucket != nil && bucket.source != esFieldToVL(bucket.alias) {
		p.add("rename " + bucket.source + " as " + esFieldToVL(bucket.alias))
	}
	p.stats, p.statInput, p.types, p.keep = metrics, p.types, output, nil
	if len(groups) == 0 {
		p.empty = false
	}
	return nil
}
