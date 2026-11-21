package response

import (
	"errors"
	"slices"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/query"
)

func planDateHistogram(t *testing.T, body string, rows []AggRow) (AggSpecInfo, map[string][]AggRow) {
	t.Helper()
	specs, err := query.ParseAggs([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	plans, annotated, err := query.BuildAggPlan("*", query.AggPlanOpts{}, specs)
	if err != nil {
		t.Fatal(err)
	}
	spec := annotated[0]
	return AggSpecInfo{Name: spec.Name, Kind: spec.Kind, Field: spec.Field, GroupPart: spec.GroupPart, DateHistogram: spec.DateHistogram},
		map[string][]AggRow{plans[0].Key(): rows}
}

func TestDateHistogramCustomFieldAndTimeZone(t *testing.T) {
	spec, results := planDateHistogram(t, `{"aggs":{"date":{"date_histogram":{
		"field":"date","fixed_interval":"30s","min_doc_count":1,"time_zone":"Europe/Berlin"}}}}`, []AggRow{
		{Fields: map[string]any{"date": "2015-01-01", "_time": "2026-01-02T00:00:00Z"}, Count: 1},
		{Fields: map[string]any{"date": "2015-01-01T12:10:30.123456789Z"}, Count: 1},
		{Fields: map[string]any{"date": "1420070400"}, Count: 1},
	})
	if spec.GroupPart != `"date"` || !spec.DateHistogram.RawGrouping {
		t.Fatalf("expected raw group by date, got %q", spec.GroupPart)
	}
	want := []ESAggBucket{
		{Key: int64(1420050000), KeyAsString: "1970-01-17T11:27:30.000+01:00", DocCount: 1},
		{Key: int64(1420070400000), KeyAsString: "2015-01-01T01:00:00.000+01:00", DocCount: 1},
		{Key: int64(1420114230000), KeyAsString: "2015-01-01T13:10:30.000+01:00", DocCount: 1},
	}
	requireDateHistogramBuckets(t, spec, results, want)
}

func TestDateHistogramCalendarDSTWithOffset(t *testing.T) {
	settings := `{"aggs":{"date":{"date_histogram":{
		"field":"date","calendar_interval":"1d","time_zone":"America/New_York","offset":"+1h"}}}}`
	var rows []AggRow
	for _, timeStamp := range []string{"03", "04", "05", "06", "07", "08"} {
		rows = append(rows, AggRow{Fields: map[string]any{"date": "2020-03-09T" + timeStamp + ":00:00Z"}, Count: 1})
	}
	spec, results := planDateHistogram(t, settings, rows)
	want := []ESAggBucket{
		{Key: int64(1583647200000), KeyAsString: "2020-03-08T01:00:00.000-05:00", DocCount: 2},
		{Key: int64(1583730000000), KeyAsString: "2020-03-09T01:00:00.000-04:00", DocCount: 4},
	}
	requireDateHistogramBuckets(t, spec, results, want)
}

func TestDateHistogramExtendedBoundsAndCount(t *testing.T) {
	body := `{"aggs":{"dates":{"date_histogram":{"field":"date","fixed_interval":"1d", "format":"yyyy-MM-dd",
		"extended_bounds":{"min":"2022-01-01","max":"2022-01-03"}}}}}`
	for _, tc := range []struct {
		name string
		rows []AggRow
		want int64
	}{
		{name: "empty"},
		{name: "multiple dates in same document counted once", rows: []AggRow{
			{Fields: map[string]any{"date": `["2022-01-02T00:00:00Z","2022-01-02T01:00:00Z"]`}, Count: 2},
		}, want: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, results := planDateHistogram(t, body, tc.rows)
			want := []ESAggBucket{
				{Key: int64(1640995200000), KeyAsString: "2022-01-01"},
				{Key: int64(1641081600000), KeyAsString: "2022-01-02", DocCount: tc.want},
				{Key: int64(1641168000000), KeyAsString: "2022-01-03"},
			}
			requireDateHistogramBuckets(t, spec, results, want)
		})
	}
}

func requireDateHistogramBuckets(t *testing.T, spec AggSpecInfo, results map[string][]AggRow, want []ESAggBucket) {
	t.Helper()
	got := mustFormat(t, results, []AggSpecInfo{spec})[spec.Name].(ESAggBuckets).Buckets
	if !slices.EqualFunc(got, want, func(a, b ESAggBucket) bool {
		return a.Key == b.Key && a.KeyAsString == b.KeyAsString && a.DocCount == b.DocCount && len(a.Aggs) == 0
	}) {
		t.Fatalf("buckets = %+v, want %+v", got, want)
	}
}

func TestDateHistogramBucketLimit(t *testing.T) {
	spec, results := planDateHistogram(t, `{"aggs":{"dates":{"date_histogram":{
		"field":"@timestamp","fixed_interval":"1ms","extended_bounds":{"min":0,"max":65536}}}}}`, nil)
	if _, err := FormatAggsMulti(results, []AggSpecInfo{spec}); !errors.Is(err, ErrDateHistogramBucketLimit) {
		t.Fatalf("bucket limit error = %v, want %v", err, ErrDateHistogramBucketLimit)
	}
}
