package query

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// parseDateBound applies the date range endpoint's rounding in its time zone.
func parseDateBound(value, format, op string, loc *time.Location) (time.Time, error) {
	roundUp := op == "gt" || op == "lte"
	bound := time.Time{}
	math := ""
	if strings.HasPrefix(value, "now") {
		bound, math = time.Now().In(loc), strings.TrimPrefix(value, "now")
	} else {
		var base string
		base, math, _ = strings.Cut(value, "||")
		bound = parseAbsoluteDateBound(base, format, roundUp, loc)
	}
	if !bound.IsZero() {
		if resolved, ok := applyDateMath(bound, math, roundUp); ok {
			return resolved.UTC(), nil
		}
	}
	return time.Time{}, &FieldValueError{Type: "parse_exception", Reason: fmt.Sprintf("failed to parse date field [%s]", value)}
}

func parseAbsoluteDateBound(value, format string, roundUp bool, loc *time.Location) time.Time {
	if format == "" {
		format = "strict_date_optional_time||epoch_millis"
	}
	for _, name := range strings.Split(format, "||") {
		var bound time.Time
		switch name {
		case "strict_date_optional_time", "strict_date_optional_time_nanos", "date_optional_time", "date_time", "strict_date_time":
			bound = parseISODateBound(value, roundUp, loc)
		case "date", "strict_date", "yyyy-MM-dd":
			bound = parsePartialDateBound(value, time.DateOnly, roundUp, loc)
		case "yyyy-MM":
			bound = parsePartialDateBound(value, "2006-01", roundUp, loc)
		case "yyyy":
			bound = parsePartialDateBound(value, "2006", roundUp, loc)
		case "epoch_millis", "epoch_second":
			if n, err := strconv.ParseInt(value, 10, 64); err == nil {
				bound = time.UnixMilli(n)
				if name == "epoch_second" {
					bound = time.Unix(n, 0)
				}
			}
		}
		if !bound.IsZero() {
			return bound
		}
	}
	return time.Time{}
}

func parseISODateBound(value string, roundUp bool, loc *time.Location) time.Time {
	if bound, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return bound.In(loc)
	}
	if bound, err := time.ParseInLocation("2006-01-02T15:04:05", value, loc); err == nil {
		return bound
	}
	for _, layout := range []string{time.DateOnly, "2006-01", "2006"} {
		if bound := parsePartialDateBound(value, layout, roundUp, loc); !bound.IsZero() {
			return bound
		}
	}
	return time.Time{}
}

func parsePartialDateBound(value, layout string, roundUp bool, loc *time.Location) time.Time {
	bound, err := time.ParseInLocation(layout, value, loc)
	if err != nil {
		return time.Time{}
	}
	if roundUp {
		bound = bound.AddDate(0, 0, 1).Add(-time.Nanosecond)
	}
	return bound
}

var dateMathOperator = regexp.MustCompile(`^([+/-])([0-9]*)([yMwdhHms])`)

func applyDateMath(bound time.Time, expr string, roundUp bool) (time.Time, bool) {
	for expr != "" {
		parts := dateMathOperator.FindStringSubmatch(expr)
		if parts == nil {
			return time.Time{}, false
		}
		op, digits, unit := parts[1], parts[2], parts[3]
		magnitude := 1
		if digits != "" {
			n, err := strconv.ParseInt(digits, 10, 32)
			if err != nil {
				return time.Time{}, false
			}
			magnitude = int(n)
		}
		if op == "/" {
			if magnitude != 1 {
				return time.Time{}, false
			}
			bound = roundDateMath(bound, unit, roundUp)
		} else {
			if op == "-" {
				magnitude = -magnitude
			}
			var ok bool
			bound, ok = moveDateMath(bound, magnitude, unit)
			if !ok {
				return time.Time{}, false
			}
		}
		expr = expr[len(parts[0]):]
	}
	return bound, true
}

func moveDateMath(t time.Time, n int, unit string) (time.Time, bool) {
	switch unit {
	case "y":
		return t.AddDate(n, 0, 0), true
	case "M":
		return t.AddDate(0, n, 0), true
	case "w":
		return t.AddDate(0, 0, n*7), true
	case "d":
		return t.AddDate(0, 0, n), true
	}
	duration, err := time.ParseDuration(strconv.Itoa(n) + strings.ToLower(unit))
	return t.Add(duration), err == nil
}

func roundDateMath(t time.Time, unit string, roundUp bool) time.Time {
	y, m, d := t.Date()
	hour, minute, second := t.Clock()
	switch unit {
	case "y":
		m, d, hour, minute, second = 1, 1, 0, 0, 0
	case "M":
		d, hour, minute, second = 1, 0, 0, 0
	case "w":
		d -= (int(t.Weekday()) + 6) % 7
		hour, minute, second = 0, 0, 0
	case "d":
		hour, minute, second = 0, 0, 0
	case "h", "H":
		minute, second = 0, 0
	case "m":
		second = 0
	}
	rounded := time.Date(y, m, d, hour, minute, second, 0, t.Location())
	if roundUp {
		end, _ := moveDateMath(rounded, 1, unit)
		return end.Add(-time.Nanosecond)
	}
	return rounded
}
