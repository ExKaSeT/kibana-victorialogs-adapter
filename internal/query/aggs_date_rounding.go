package query

import (
	"strconv"
	"time"
)

// DateHistogramValue decodes a mapped timestamp as stored by VictoriaLogs.
func DateHistogramValue(raw string) (time.Time, bool) {
	if instant, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.UnixMilli(instant), true
	}
	value := parseISODateBound(raw, false, time.UTC)
	return value, !value.IsZero()
}

// Round returns the bucket's start as an epoch-millisecond key.
func (settings *DateHistogram) Round(value time.Time) int64 {
	local := value.Add(-settings.offset).In(settings.location)
	year, month, day := local.Date()
	hour, minute, second := local.Clock()
	wall := time.Date(year, month, day, hour, minute, second, local.Nanosecond(), time.UTC)
	var start time.Time
	switch settings.calendar {
	case "":
		start = time.UnixMilli(floorHistogramMillis(wall.UnixMilli(), settings.step.Milliseconds())).UTC()
	case "minute":
		start = wall.Truncate(time.Minute)
	case "hour":
		start = wall.Truncate(time.Hour)
	case "day", "week", "month", "quarter", "year":
		start = calendarDateStart(wall, settings.calendar)
	}
	return histogramWallInstant(start, local).Add(settings.offset).UnixMilli()
}

func floorHistogramMillis(value, step int64) int64 {
	remainder := value % step
	if remainder < 0 {
		remainder += step
	}
	return value - remainder
}

func calendarDateStart(wall time.Time, unit string) time.Time {
	year, month, day := wall.Date()
	switch unit {
	case "week":
		day -= (int(wall.Weekday()) + 6) % 7 // Monday
	case "month":
		day = 1
	case "quarter":
		month, day = 1+((month-1)/3)*3, 1
	case "year":
		month, day = time.January, 1
	}
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func histogramWallInstant(wall, local time.Time) time.Time {
	// The input offset disambiguates the repeated clock hour at the fall transition.
	_, seconds := local.Zone()
	candidate := wall.Add(-time.Duration(seconds) * time.Second).In(local.Location())
	_, actual := candidate.Zone()
	if actual == seconds {
		return candidate
	}
	year, month, day := wall.Date()
	hour, minute, second := wall.Clock()
	start := time.Date(year, month, day, hour, minute, second, wall.Nanosecond(), local.Location())
	// A skipped wall time is clipped to the first valid instant at the transition.
	if wallClock := time.Date(start.Year(), start.Month(), start.Day(), start.Hour(), start.Minute(), start.Second(), start.Nanosecond(), time.UTC); wallClock.Before(wall) {
		if _, next := start.ZoneBounds(); !next.IsZero() && !next.After(local) {
			return next
		}
	}
	return start
}

// Next advances to the next bucket start, accounting for local calendar boundaries.
func (settings *DateHistogram) Next(key int64) int64 {
	value := time.UnixMilli(key).Add(-settings.offset).In(settings.location)
	var next time.Time
	switch settings.calendar {
	case "day":
		next = value.AddDate(0, 0, 1)
	case "week":
		next = value.AddDate(0, 0, 7)
	case "month":
		next = value.AddDate(0, 1, 0)
	case "quarter":
		next = value.AddDate(0, 3, 0)
	case "year":
		next = value.AddDate(1, 0, 0)
	default:
		next = value.Add(settings.step)
		if _, transition := value.ZoneBounds(); !transition.IsZero() && transition.Before(next) {
			if rounded := settings.Round(transition.Add(settings.offset)); rounded > key {
				return rounded
			}
		}
	}
	return settings.Round(next.Add(settings.offset))
}

// Label applies the requested Elasticsearch date format in the histogram timezone.
func (settings *DateHistogram) Label(key int64) string {
	if settings.epochLabel {
		return strconv.FormatInt(key, 10)
	}
	return time.UnixMilli(key).In(settings.location).Format(settings.labelLayout)
}
