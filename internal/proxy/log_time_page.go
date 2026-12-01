package proxy

import (
	"context"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
)

type logTimePage struct {
	precision time.Duration
	cursor    time.Time
	desc      bool
}

func discoverTimePage(page logPage) (logTimePage, bool) {
	if page.size == 0 || page.from != 0 || page.collapse != "" || len(page.sort) != 2 {
		return logTimePage{}, false
	}
	field, secondary := page.sort[0], page.sort[1]
	if field.field != "@timestamp" || secondary.field != "_doc" || len(field.missing) != 0 {
		return logTimePage{}, false
	}
	selection := logTimePage{precision: time.Millisecond, desc: field.desc}
	switch logSortType(field) {
	case "date_nanos":
		selection.precision = time.Nanosecond
	case "date":
	default:
		return logTimePage{}, false
	}
	switch field.format {
	case "", "strict_date_optional_time_nanos":
	case "strict_date_optional_time":
		if selection.precision == time.Nanosecond {
			return logTimePage{}, false
		}
	default:
		return logTimePage{}, false
	}
	if len(page.after) > 0 {
		raw, err := decodeLogSortValue(page.after[0])
		if err != nil {
			return logTimePage{}, false
		}
		cursor, err := cursorLogSortValue(field, raw, logSortValue{})
		if err != nil || cursor.kind != logSortDate || cursor.date.IsZero() {
			return logTimePage{}, false
		}
		selection.cursor = cursor.date.Truncate(selection.precision)
	}
	return selection, true
}

func (p *Proxy) fetchDiscoverTimePage(ctx context.Context, logsQL string, tr query.TimeRange, page logPage, index string, selection logTimePage) (*response.ESSearchResponse, error) {
	scan := func(window query.TimeRange, limit int, visit func(response.ESHit) error) error {
		if !window.End.IsZero() && !window.Start.Before(window.End) {
			return nil
		}
		q := materializeKeywordSubfields(logsQL, keywordSubfields(ctx), true)
		if limit > 0 {
			// A plain filter with an HTTP limit returns newest rows by default.
			// Materialized fields and oldest-first reads use an explicit sort.
			if !selection.desc {
				q += " | sort by (_time asc)"
			} else if _, pipes := splitLogsQLFilter(q); pipes != "" {
				q += " | sort by (_time desc)"
			}
		}
		body, err := p.vl.Query(ctx, q, window.Start, window.End, limit)
		if err != nil {
			return err
		}
		defer body.Close()
		return response.ScanHits(body, index, visit)
	}

	var hits []response.ESHit
	if !selection.cursor.IsZero() {
		cursorWindow := timeGroupWindow(tr, selection.cursor, selection.precision)
		var err error
		hits, _, err = orderLogHits(page, func(visit func(response.ESHit) error) error {
			return scan(cursorWindow, 0, visit)
		})
		if err != nil {
			return nil, err
		}
		if selection.desc {
			tr.End = earlierLogEnd(tr.End, selection.cursor)
		} else if next := selection.cursor.Add(selection.precision); next.After(tr.Start) {
			tr.Start = next
		}
		page.after = nil
		page.size -= len(hits)
	}
	if page.size > 0 {
		remaining, _, err := orderLogHits(page, func(visit func(response.ESHit) error) error {
			return scanDiscoverTopHits(scan, tr, page.size, selection.precision, visit)
		})
		if err != nil {
			return nil, err
		}
		hits = append(hits, remaining...)
	}
	return logPageResponse(hits, len(hits)), nil
}

func scanDiscoverTopHits(
	scan func(query.TimeRange, int, func(response.ESHit) error) error,
	tr query.TimeRange, size int, precision time.Duration, visit func(response.ESHit) error,
) error {
	var candidates []response.ESHit
	if err := scan(tr, size+1, func(hit response.ESHit) error {
		candidates = append(candidates, hit)
		return nil
	}); err != nil {
		return err
	}
	var boundary time.Time
	if len(candidates) > size {
		group := func(hit response.ESHit) time.Time {
			t, _ := parseLogSortDate(logTimestampText(hit))
			return t.Truncate(precision)
		}
		cutoff := group(candidates[size-1])
		tied := cutoff.Equal(group(candidates[size]))
		candidates = candidates[:size]
		if tied && !cutoff.IsZero() {
			boundary = cutoff
			for len(candidates) > 0 && group(candidates[len(candidates)-1]).Equal(cutoff) {
				candidates = candidates[:len(candidates)-1]
			}
		}
	}
	for _, hit := range candidates {
		if err := visit(hit); err != nil {
			return err
		}
	}
	if !boundary.IsZero() {
		return scan(timeGroupWindow(tr, boundary, precision), 0, visit)
	}
	return nil
}

func logTimestampText(hit response.ESHit) string {
	text, _ := hit.Source["@timestamp"].(string)
	return text
}

func timeGroupWindow(tr query.TimeRange, start time.Time, precision time.Duration) query.TimeRange {
	end := earlierLogEnd(tr.End, start.Add(precision))
	if tr.Start.After(start) {
		start = tr.Start
	}
	return query.TimeRange{Start: start, End: end}
}

func earlierLogEnd(end, bound time.Time) time.Time {
	if end.IsZero() || bound.Before(end) {
		return bound
	}
	return end
}
