package response

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/query"
)

func TestLeafHistogramPipelinePreservesBuckets(t *testing.T) {
	for _, buckets := range [][]ESAggBucket{
		{},
		{{Key: int64(0), DocCount: 2}, {Key: int64(1000), DocCount: 0}},
	} {
		out := ESAggregations{"chart": ESAggBuckets{Buckets: buckets}}
		before, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		f := aggFormatter{ctx: t.Context()}
		f.applyPipelineAggs(out, []AggSpecInfo{{Name: "chart", Kind: "date_histogram"}})
		after, err := json.Marshal(out)
		if err != nil || string(before) != string(after) {
			t.Fatalf("before=%s after=%s err=%v", before, after, err)
		}
		for i, bucket := range buckets {
			if bucket.Aggs != nil {
				t.Errorf("leaf bucket %d allocated an unnecessary aggregation map", i)
			}
		}
	}
}

func TestNestedPipelineCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	checking := &cancelAfterChecks{Context: ctx, cancel: cancel}
	buckets := make([]ESAggBucket, 1024)
	for i := range buckets {
		buckets[i] = ESAggBucket{Key: i, Aggs: ESAggregations{"metric": map[string]any{"value": float64(i)}}}
	}
	out := ESAggregations{"chart": ESAggBuckets{Buckets: buckets}}
	specs := []AggSpecInfo{{Name: "chart", Kind: "date_histogram", SubAggs: []AggSpecInfo{
		{Name: "metric", Kind: "avg"},
		{Name: "diff", Kind: "derivative", Raw: map[string]any{"buckets_path": "metric"}},
	}}}
	f := aggFormatter{ctx: checking}
	f.applyPipelineAggs(out, specs)
	if !errors.Is(f.err, context.Canceled) {
		t.Fatalf("pipeline context error=%v, checks=%d", f.err, checking.checks)
	}
	for i, bucket := range buckets {
		if _, ok := bucket.Aggs["diff"]; ok {
			t.Fatalf("pipeline wrote bucket %d after cancellation", i)
		}
	}
}

func BenchmarkLeafHistogramPipeline(b *testing.B) {
	for _, size := range []int{100, 1000, 10000, 65536} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			buckets := make([]ESAggBucket, size)
			for i := range buckets {
				buckets[i] = ESAggBucket{Key: int64(i) * 1000, DocCount: int64(i % 3)}
			}
			out := ESAggregations{"chart": ESAggBuckets{Buckets: buckets}}
			specs := []AggSpecInfo{{Name: "chart", Kind: "date_histogram"}}
			b.ReportAllocs()
			for b.Loop() {
				f := aggFormatter{ctx: b.Context()}
				f.applyPipelineAggs(out, specs)
				b.StopTimer()
				for i := range buckets {
					buckets[i].Aggs = nil
				}
				b.StartTimer()
			}
		})
	}
}

func BenchmarkLeafHistogramFormat(b *testing.B) {
	const body = `{"aggs":{"chart":{"date_histogram":{"field":"@timestamp","fixed_interval":"1s","min_doc_count":1}}}}`
	specs, err := query.ParseAggs([]byte(body))
	if err != nil {
		b.Fatal(err)
	}
	plans, annotated, err := query.BuildAggPlan("*", query.AggPlanOpts{}, specs)
	if err != nil {
		b.Fatal(err)
	}
	spec := annotated[0]
	info := []AggSpecInfo{{Name: spec.Name, Kind: spec.Kind, Field: spec.Field, GroupPart: spec.GroupPart, DateHistogram: spec.DateHistogram}}
	for _, size := range []int{100, 1000, 10000, 65536} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			rows := make([]AggRow, size)
			start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			for i := range rows {
				rows[i] = AggRow{Fields: map[string]any{"_time": start.Add(time.Duration(i) * time.Second).Format(time.RFC3339)}, Count: 1}
			}
			results := map[string][]AggRow{plans[0].Key(): rows}
			b.ReportAllocs()
			for b.Loop() {
				out, err := FormatAggsMulti(b.Context(), results, info)
				if err != nil || len(out[spec.Name].(ESAggBuckets).Buckets) != size {
					b.Fatalf("formatting %d buckets: %v", size, err)
				}
			}
		})
	}
}
