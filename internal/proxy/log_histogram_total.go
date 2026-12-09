package proxy

import (
	"math"

	"example.com/kibana-victorialogs-adapter/internal/response"
)

func histogramHitTotal(aggregation any) (int, bool) {
	histogram, ok := aggregation.(response.ESAggBuckets)
	if !ok {
		return 0, false
	}
	var total int
	for _, bucket := range histogram.Buckets {
		if bucket.DocCount < 0 || bucket.DocCount > int64(math.MaxInt-total) {
			return 0, false
		}
		total += int(bucket.DocCount)
	}
	return total, true
}
