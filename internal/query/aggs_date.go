package query

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// DateHistogram carries the validated Elasticsearch bucket settings to the formatter.
type DateHistogram struct {
	Field       string
	MinDocCount int64
	Bounds      [2]*int64
	RawGrouping bool
	location    *time.Location
	step        time.Duration
	calendar    string
	offset      time.Duration
	labelLayout string
	epochLabel  bool
}

// CountsAllHits reports whether a single root histogram's visible counts can
// supply the hit total. Native _time grouping gives each log one bucket, and
// min_doc_count: 1 keeps every non-empty bucket.
func (s AggSpec) CountsAllHits() bool {
	settings := s.DateHistogram
	if s.Kind != aggKindDateHistogram || s.Field != "@timestamp" || len(s.SubAggs) != 0 ||
		settings == nil || settings.Field != "_time" || settings.RawGrouping || s.Raw["min_doc_count"] != float64(1) {
		return false
	}
	for key := range s.Raw {
		switch key {
		case "field", "fixed_interval", "calendar_interval", "time_zone", "min_doc_count", "format":
		default:
			return false
		}
	}
	return true
}

func (p *aggPlanner) dateHistogramGroup(s *AggSpec) (string, error) {
	settings, err := parseDateHistogram(*s)
	if err != nil {
		return "", fmt.Errorf("date_histogram %q: %w", s.Name, err)
	}
	s.DateHistogram = settings
	if settings.Field == "_time" && settings.canBucketInVL(p.opts.Start, p.opts.End) {
		return "_time:" + histogramStep(settings.step), nil
	}
	for _, sub := range s.SubAggs {
		if !supportedPipelineKinds[sub.Kind] {
			return "", &UnsupportedFeatureError{Kind: KindAggregation, Feature: s.Kind, Reason: "sub-aggregations require native date bucket grouping"}
		}
	}
	settings.RawGrouping = true
	return strconv.Quote(settings.Field), nil
}

func parseDateHistogram(spec AggSpec) (*DateHistogram, error) {
	settings := &DateHistogram{Field: spec.BackendField()}
	if spec.Field == "" || spec.Field == "@timestamp" {
		settings.Field = "_time"
	}
	if err := settings.setInterval(spec); err != nil {
		return nil, err
	}
	zone, _ := spec.Raw["time_zone"].(string)
	switch zone {
	case "Z", "GMT", "Etc/UTC", "Etc/GMT", "+00:00", "-00:00":
		zone = "UTC"
	}
	location, err := timestampLocation(zone)
	if err != nil {
		return nil, fmt.Errorf("invalid time_zone %q", zone)
	}
	settings.location = location
	if err := settings.setOffset(spec.Raw["offset"]); err != nil {
		return nil, err
	}
	if count, ok := spec.Raw["min_doc_count"].(float64); ok {
		if count < 0 || count >= float64(1<<63) || float64(int64(count)) != count {
			return nil, fmt.Errorf("invalid min_doc_count %v", count)
		}
		settings.MinDocCount = int64(count)
	}
	format, _ := spec.Raw["format"].(string)
	settings.labelLayout = dateHistogramLayout(format)
	settings.epochLabel = strings.SplitN(format, "||", 2)[0] == "epoch_millis"
	if err := settings.setBounds(spec.Raw["extended_bounds"], format); err != nil {
		return nil, err
	}
	return settings, nil
}

func (settings *DateHistogram) setInterval(spec AggSpec) error {
	_, fixed := spec.Raw["fixed_interval"]
	_, calendar := spec.Raw["calendar_interval"]
	_, legacy := spec.Raw["interval"]
	if fixed && calendar {
		return fmt.Errorf("fixed_interval and calendar_interval are mutually exclusive")
	}
	interval := spec.Interval
	if interval == "" {
		if fixed || calendar || legacy {
			return fmt.Errorf("interval must be a non-empty duration")
		}
		interval = defaultHistogramInterval
	}
	unit := calendarHistogramUnits[interval]
	if calendar || (legacy && unit != "") {
		if unit == "" {
			return fmt.Errorf("invalid calendar_interval %q", interval)
		}
		settings.calendar = unit
		settings.step = shortCalendarSteps[unit]
		return nil
	}
	step, err := parseHistogramDuration(interval)
	if err != nil || step < time.Millisecond || step%time.Millisecond != 0 {
		return fmt.Errorf("invalid fixed_interval %q", interval)
	}
	settings.step = step
	return nil
}

func parseHistogramDuration(raw string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(raw, "d"); ok {
		count, err := strconv.ParseInt(days, 10, 64)
		const day = 24 * time.Hour
		if err == nil && count <= int64(math.MaxInt64/day) && count >= -int64(math.MaxInt64/day) {
			return time.Duration(count) * day, nil
		}
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	return time.ParseDuration(raw)
}

var calendarHistogramUnits = map[string]string{
	"1m": "minute", "minute": "minute", "1h": "hour", "hour": "hour",
	"1d": "day", "day": "day", "1w": "week", "week": "week",
	"1M": "month", "month": "month", "1q": "quarter", "quarter": "quarter",
	"1y": "year", "year": "year",
}

var shortCalendarSteps = map[string]time.Duration{
	"minute": time.Minute, "hour": time.Hour, "day": 24 * time.Hour,
}

func histogramStep(step time.Duration) string {
	for _, unit := range []struct {
		measure time.Duration
		name    string
	}{{24 * time.Hour, "d"}, {time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}, {time.Millisecond, "ms"}} {
		if step%unit.measure == 0 {
			return strconv.FormatInt(int64(step/unit.measure), 10) + unit.name
		}
	}
	return step.String()
}

func (settings *DateHistogram) setOffset(raw any) error {
	switch value := raw.(type) {
	case nil:
		return nil
	case string:
		if offset, err := parseHistogramDuration(value); err == nil && offset%time.Millisecond == 0 {
			settings.offset = offset
			return nil
		}
	case float64:
		if maxMillis := float64((1<<63 - 1) / time.Millisecond); value >= -maxMillis && value <= maxMillis {
			if float64(int64(value)) == value {
				settings.offset = time.Duration(value) * time.Millisecond
				return nil
			}
		}
	}
	return fmt.Errorf("invalid offset %v", raw)
}

func (settings *DateHistogram) setBounds(value any, format string) error {
	if value == nil {
		return nil
	}
	bounds, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("invalid extended_bounds %v", value)
	}
	var minimum time.Time
	for i, name := range []string{"min", "max"} {
		raw := bounds[name]
		if raw == nil {
			continue
		}
		var value time.Time
		switch bound := raw.(type) {
		case float64:
			if bound < math.MinInt64 || bound >= -float64(math.MinInt64) || float64(int64(bound)) != bound {
				return fmt.Errorf("invalid extended_bounds.%s %v", name, raw)
			}
			value = time.UnixMilli(int64(bound))
		case string:
			var err error
			value, err = parseDateBound(bound, format, "gte", settings.location)
			if err != nil {
				return fmt.Errorf("invalid extended_bounds.%s %q", name, bound)
			}
		default:
			return fmt.Errorf("invalid extended_bounds.%s %v", name, raw)
		}
		if i == 0 {
			minimum = value
		} else if settings.Bounds[0] != nil && minimum.After(value) {
			return fmt.Errorf("extended_bounds.min exceeds max")
		}
		key := settings.Round(value)
		settings.Bounds[i] = &key
	}
	return nil
}

func (settings *DateHistogram) canBucketInVL(start, end time.Time) bool {
	if settings.step == 0 || settings.offset != 0 {
		return false
	}
	if settings.location == time.UTC || time.Second%settings.step == 0 {
		return true
	}
	stepMillis := settings.step.Milliseconds()
	bounded := !start.IsZero() && !end.IsZero()
	if bounded {
		// A transition before the first bucket cannot change the grouping.
		// A transition between its start and the first document still can.
		start = time.UnixMilli(floorHistogramMillis(start.UnixMilli(), stepMillis))
	}
	zone := start.In(settings.location)
	for range 2048 {
		zoneStart, zoneEnd := zone.ZoneBounds()
		_, seconds := zone.Zone()
		if int64(seconds)*1000%stepMillis != 0 {
			return false
		}
		if zoneStart.IsZero() && zoneEnd.IsZero() {
			return true
		}
		if !bounded {
			return false
		}
		if zoneEnd.IsZero() || end.Before(zoneEnd) {
			return true
		}
		if !zoneEnd.After(zone) || zoneEnd.UnixMilli()%stepMillis != 0 {
			return false
		}
		zone = zoneEnd.In(settings.location)
	}
	return false
}

func dateHistogramLayout(format string) string {
	format = strings.SplitN(format, "||", 2)[0]
	switch format {
	case "", "strict_date_optional_time", "date_optional_time", "date_time", "strict_date_time":
		return "2006-01-02T15:04:05.000Z07:00"
	case "strict_date", "date":
		return time.DateOnly
	}
	parts := strings.Split(format, "'")
	for i := 0; i < len(parts); i += 2 {
		parts[i] = dateLayoutTokens.Replace(parts[i])
	}
	return strings.Join(parts, "")
}

var dateLayoutTokens = strings.NewReplacer(
	"yyyy", "2006", "uuuu", "2006", "MMMM", "January", "MMM", "Jan", "MM", "01", "dd", "02",
	"HH", "15", "mm", "04", "ss", "05", "SSS", "000", "XXX", "Z07:00", "XX", "Z0700", "ZZ", "-0700", "Z", "-0700",
)
