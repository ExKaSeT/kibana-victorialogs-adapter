package query

import (
	"fmt"
	"math"
)

const defaultSampleSize = 100

// walkSampler supports the top-level sampler used by Kibana field statistics.
// VictoriaLogs exposes timestamp ordering instead of Elasticsearch scores, so
// requests over the limit sample the most recent events on the routed backend.
func (p *aggPlanner) walkSampler(s AggSpec, path []string) (AggSpec, error) {
	size := defaultSampleSize
	if raw, ok := s.Raw["shard_size"]; ok {
		value, valid := raw.(float64)
		if !valid || value < 1 || value > math.MaxInt32 || value != math.Trunc(value) {
			return s, fmt.Errorf("sampler %q requires a positive integer shard_size", s.Name)
		}
		size = int(value)
	}
	for _, sub := range s.SubAggs {
		if !isSampledFieldStatistic(sub) {
			return s, &UnsupportedFeatureError{
				Kind: KindAggregation, Feature: s.Kind,
				Reason: "sampler supports only leaf field statistics",
			}
		}
	}
	s.GroupPart = "$sampler:" + s.Name
	p.sampleKey, p.sampleSize = s.GroupPart, size
	defer func() {
		p.sampleKey, p.sampleSize = "", 0
	}()
	p.draft(path)
	return s, p.walkSubAggs(&s, path)
}

func isSampledFieldStatistic(s AggSpec) bool {
	if len(s.SubAggs) > 0 || s.Field == "" {
		return false
	}
	return s.Kind == aggKindHistogram || metricKinds[s.Kind] || s.Kind == aggKindTerms && !termsIncludeZeroCounts(s)
}
