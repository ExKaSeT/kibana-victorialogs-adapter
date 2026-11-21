package response

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"example.com/kibana-victorialogs-adapter/internal/query"
)

const maxDateHistogramBuckets = 65_536

// ErrDateHistogramBucketLimit reports excessive date histogram expansion.
var ErrDateHistogramBucketLimit = fmt.Errorf("date_histogram exceeds %d buckets", maxDateHistogramBuckets)

func dateHistogramError(value any) error {
	switch child := value.(type) {
	case error:
		return child
	case ESAggregations:
		return dateHistogramError(map[string]any(child))
	case map[string]any:
		for _, nested := range child {
			if err := dateHistogramError(nested); err != nil {
				return err
			}
		}
	case ESAggBuckets:
		for _, bucket := range child.Buckets {
			if err := dateHistogramError(bucket.Aggs); err != nil {
				return err
			}
		}
	case []map[string]any:
		for _, bucket := range child {
			if err := dateHistogramError(bucket); err != nil {
				return err
			}
		}
	}
	return nil
}

func formatDateHistogram(results map[string][]AggRow, spec AggSpecInfo, parts []string, disc string, filter map[string]string, rows []AggRow) any {
	settings := spec.DateHistogram
	groups := make(map[int64]*aggBucketGroup)
	for _, row := range rows {
		raw := row.Fields[settings.Field]
		for _, key := range dateHistogramKeys(settings, raw) {
			group := groups[key]
			if group == nil {
				if len(groups) == maxDateHistogramBuckets {
					return ErrDateHistogramBucketLimit
				}
				group = &aggBucketGroup{raw: fmt.Sprint(raw), first: row.Fields}
				groups[key] = group
			}
			group.count += row.Count
		}
	}
	keys, err := dateHistogramOutputKeys(settings, groups)
	if err != nil {
		return err
	}
	out := ESAggBuckets{Buckets: make([]ESAggBucket, 0, len(keys))}
	for _, key := range keys {
		group := groups[key]
		if group == nil {
			group = &aggBucketGroup{}
		}
		bucket := ESAggBucket{Key: key, KeyAsString: settings.Label(key), DocCount: group.count}
		if len(spec.SubAggs) > 0 {
			bucket.Aggs = childAggs(results, spec, parts, disc, filter, settings.Field, group)
		}
		out.Buckets = append(out.Buckets, bucket)
	}
	return out
}

func dateHistogramKeys(settings *query.DateHistogram, raw any) []int64 {
	encoded, ok := raw.(string)
	if !ok || !strings.HasPrefix(encoded, "[") {
		if key, ok := dateHistogramKey(settings, raw); ok {
			return []int64{key}
		}
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(encoded))
	decoder.UseNumber()
	var values []any
	if decoder.Decode(&values) != nil {
		return nil
	}
	keys := make([]int64, 0, min(len(values), maxDateHistogramBuckets+1))
	seen := make(map[int64]bool)
	for _, value := range values {
		if key, ok := dateHistogramKey(settings, value); ok && !seen[key] {
			seen[key] = true
			keys = append(keys, key)
			if len(keys) > maxDateHistogramBuckets {
				break
			}
		}
	}
	return keys
}

func dateHistogramKey(settings *query.DateHistogram, raw any) (int64, bool) {
	stamp, ok := query.DateHistogramValue(fmt.Sprint(raw))
	if !ok {
		return 0, false
	}
	if settings.RawGrouping {
		return settings.Round(stamp), true
	}
	return stamp.UnixMilli(), true
}

func dateHistogramOutputKeys(settings *query.DateHistogram, groups map[int64]*aggBucketGroup) ([]int64, error) {
	keys := make([]int64, 0, len(groups))
	for key, group := range groups {
		if group.count >= settings.MinDocCount {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	if settings.MinDocCount > 0 {
		return keys, nil
	}
	minimum, maximum := settings.Bounds[0], settings.Bounds[1]
	if len(keys) > 0 {
		if minimum == nil || keys[0] < *minimum {
			minimum = &keys[0]
		}
		if maximum == nil || keys[len(keys)-1] > *maximum {
			maximum = &keys[len(keys)-1]
		}
	}
	if minimum == nil || maximum == nil {
		return keys, nil
	}
	filled := make([]int64, 0, len(keys))
	for key := *minimum; key <= *maximum; {
		if len(filled) == maxDateHistogramBuckets {
			return nil, ErrDateHistogramBucketLimit
		}
		filled = append(filled, key)
		if key == *maximum {
			break
		}
		next := settings.Next(key)
		if next <= key {
			return nil, ErrDateHistogramBucketLimit
		}
		key = next
	}
	return filled, nil
}
