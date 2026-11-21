package query

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

const timestampField = "@timestamp"

// boolClauseKeys are the boolean-query subfields searched for nested @timestamp ranges.
var boolClauseKeys = []string{"must", "filter"}

// TimeRange holds the inclusive start and exclusive end passed to VictoriaLogs.
type TimeRange struct {
	Start, End time.Time
}

// IsZero reports whether neither bound has been set.
func (t TimeRange) IsZero() bool { return t.Start.IsZero() && t.End.IsZero() }

// ExtractTimeRange walks the parsed query body and removes any @timestamp range
// clauses, returning the resulting time window. Non-@timestamp range clauses stay.
// If no parseable @timestamp clause exists, returns a zero TimeRange and the body unchanged.
func ExtractTimeRange(body []byte) ([]byte, TimeRange, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return body, TimeRange{}, err
	}
	queryRaw, ok := raw["query"]
	if !ok {
		return body, TimeRange{}, nil
	}
	stripped, tr, err := stripTimestampRange(queryRaw)
	if err != nil {
		return body, TimeRange{}, err
	}
	raw["query"] = stripped
	out, err := json.Marshal(raw)
	return out, tr, err
}

func stripTimestampRange(raw json.RawMessage) (json.RawMessage, TimeRange, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return raw, TimeRange{}, err
	}
	if rng, ok := obj["range"]; ok {
		if stripped, tr, ok := stripDirectTimestampRange(obj, rng); ok {
			return stripped, tr, nil
		}
	}
	if boolRaw, ok := obj["bool"]; ok {
		stripped, tr, err := stripBoolTimestamp(boolRaw)
		if err == nil && !tr.IsZero() {
			obj["bool"] = stripped
			return mustMarshal(obj), tr, nil
		}
	}
	return raw, TimeRange{}, nil
}

func stripDirectTimestampRange(obj map[string]json.RawMessage, rng json.RawMessage) (json.RawMessage, TimeRange, bool) {
	var fields map[string]map[string]any
	if err := json.Unmarshal(rng, &fields); err != nil {
		return nil, TimeRange{}, false
	}
	cond, ok := fields[timestampField]
	if !ok {
		return nil, TimeRange{}, false
	}
	tr := parseRangeWindow(cond)
	if tr.IsZero() {
		return nil, TimeRange{}, false
	}
	delete(fields, timestampField)
	if len(fields) == 0 {
		delete(obj, "range")
	} else {
		obj["range"] = mustMarshal(fields)
	}
	return mustMarshal(obj), tr, true
}

func stripBoolTimestamp(raw json.RawMessage) (json.RawMessage, TimeRange, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return raw, TimeRange{}, err
	}
	for _, key := range boolClauseKeys {
		arr, ok := obj[key]
		if !ok {
			continue
		}
		var items []json.RawMessage
		if err := json.Unmarshal(arr, &items); err != nil {
			continue
		}
		kept := make([]json.RawMessage, 0, len(items))
		var found TimeRange
		for _, it := range items {
			// Keep additional ranges inside the query so their original Boolean
			// scope and intersection also apply when the windows do not overlap.
			if !found.IsZero() {
				kept = append(kept, it)
				continue
			}
			sub, tr, _ := stripTimestampRange(it)
			if !tr.IsZero() {
				found = tr
			}
			// Keep the required clause's presence for minimum_should_match
			// after moving its time predicate to the backend window.
			if isEmptyObject(sub) {
				if !tr.IsZero() && (len(obj["should"]) > 0 || len(obj["minimum_should_match"]) > 0 || len(obj["adjust_pure_negative"]) > 0) {
					kept = append(kept, json.RawMessage(`{"match_all":{}}`))
				}
				continue
			}
			kept = append(kept, sub)
		}
		if !found.IsZero() {
			obj[key] = mustMarshal(kept)
			return mustMarshal(obj), found, nil
		}
	}
	return raw, TimeRange{}, nil
}

func parseRangeWindow(cond map[string]any) TimeRange {
	zone, ok := cond["time_zone"].(string)
	if cond["time_zone"] != nil && !ok {
		return TimeRange{}
	}
	loc, err := timestampLocation(zone)
	if err != nil {
		return TimeRange{}
	}
	var tr TimeRange
	for op, v := range cond {
		if op == "format" || op == "time_zone" {
			continue
		}
		t := parseTimeValue(fmt.Sprint(v), op, loc)
		if t.IsZero() {
			return TimeRange{}
		}
		switch op {
		case "gte", "gt":
			if op == "gt" {
				t = t.Add(time.Nanosecond)
			}
			if t.After(tr.Start) {
				tr.Start = t
			}
		case "lte", "lt":
			if op == "lte" {
				t = t.Add(time.Nanosecond)
			}
			if tr.End.IsZero() || t.Before(tr.End) {
				tr.End = t
			}
		default:
			return TimeRange{}
		}
	}
	if !tr.End.IsZero() && !tr.Start.Before(tr.End) {
		return TimeRange{}
	}
	return tr
}

func timestampLocation(zone string) (*time.Location, error) {
	if zone == "" {
		return time.UTC, nil
	}
	if len(zone) == 6 && (zone[0] == '+' || zone[0] == '-') {
		if t, err := time.Parse(time.RFC3339, "2000-01-01T00:00:00"+zone); err == nil {
			_, seconds := t.Zone()
			return time.FixedZone(zone, seconds), nil
		}
	}
	return time.LoadLocation(zone)
}

func parseTimeValue(s, op string, loc *time.Location) time.Time {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	if strings.HasPrefix(s, "now") {
		return parseRelative(s)
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04:05", s, loc); err == nil {
		return t
	}
	if t, err := time.ParseInLocation(time.DateOnly, s, loc); err == nil {
		if op == "gt" || op == "lte" {
			return t.AddDate(0, 0, 1).Add(-time.Nanosecond)
		}
		return t
	}
	return time.Time{}
}

func parseRelative(s string) time.Time {
	now := time.Now().UTC()
	if s == "now" {
		return now
	}
	expr := strings.TrimPrefix(s, "now")
	// Ignore any rounding suffix such as "now-1d/d".
	if i := strings.IndexByte(expr, '/'); i >= 0 {
		expr = expr[:i]
	}
	sign := time.Duration(1)
	switch {
	case strings.HasPrefix(expr, "-"):
		sign = -1
		expr = expr[1:]
	case strings.HasPrefix(expr, "+"):
		expr = expr[1:]
	default:
		return now
	}
	d, ok := parseESDuration(expr)
	if !ok {
		return now
	}
	return now.Add(sign * d)
}

// parseESDuration parses an Elasticsearch date-math magnitude like "15m", "1d",
// "1w", "1M" or "1y". Go's time.ParseDuration only understands up to hours, so
// day/week/month/year units (which Kibana's time picker emits) are handled here.
func parseESDuration(expr string) (time.Duration, bool) {
	if expr == "" {
		return 0, false
	}
	unit := expr[len(expr)-1]
	n, err := strconv.Atoi(expr[:len(expr)-1])
	if err != nil {
		// Fall back to Go's parser for compound values like "1h30m".
		d, perr := time.ParseDuration(expr)
		return d, perr == nil
	}
	day := 24 * time.Hour
	switch unit {
	case 's':
		return time.Duration(n) * time.Second, true
	case 'm':
		return time.Duration(n) * time.Minute, true
	case 'h', 'H':
		return time.Duration(n) * time.Hour, true
	case 'd':
		return time.Duration(n) * day, true
	case 'w':
		return time.Duration(n) * 7 * day, true
	case 'M':
		return time.Duration(n) * 30 * day, true
	case 'y':
		return time.Duration(n) * 365 * day, true
	default:
		return 0, false
	}
}

// isEmptyObject reports whether raw is the JSON object {} (no keys).
func isEmptyObject(raw json.RawMessage) bool {
	var obj map[string]json.RawMessage
	return json.Unmarshal(raw, &obj) == nil && len(obj) == 0
}

// mustMarshal marshals v, discarding the error since input shapes are always serializable.
func mustMarshal(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
