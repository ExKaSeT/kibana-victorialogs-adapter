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
	if count, terms, ok := p.sharedSamplerChildren(s.SubAggs); ok {
		return p.walkSharedSampler(s, path, count, terms)
	}
	p.draft(path)
	return s, p.walkSubAggs(&s, path)
}

func (p *aggPlanner) sharedSamplerChildren(children []AggSpec) (count, terms int, ok bool) {
	if len(children) != 2 || children[0].Field != children[1].Field {
		return 0, 0, false
	}
	if children[0].Kind == aggKindTerms {
		count, terms = 1, 0
	} else {
		count, terms = 0, 1
	}
	return count, terms, children[count].Kind == aggKindValueCount && children[terms].Kind == aggKindTerms
}

func (p *aggPlanner) walkSharedSampler(s AggSpec, path []string, countIndex, termsIndex int) (AggSpec, error) {
	terms, err := p.walk(s.SubAggs[termsIndex], path)
	if err != nil {
		return s, err
	}
	metric := s.SubAggs[countIndex]
	metric.SourceField = terms.SourceField
	metric.Alias = "__sample_value_count"
	if metric.BackendField() == metric.Alias {
		metric.Alias += "_"
	}
	draft := p.draft(append(path, terms.GroupPart))
	draft.metrics = metricColumns(metric)
	s.SampleGroupPart = terms.GroupPart
	s.SubAggs[countIndex], s.SubAggs[termsIndex] = metric, terms
	return s, nil
}

func isSampledFieldStatistic(s AggSpec) bool {
	if len(s.SubAggs) > 0 || s.Field == "" {
		return false
	}
	return s.Kind == aggKindHistogram || metricKinds[s.Kind] || s.Kind == aggKindTerms && !termsIncludeZeroCounts(s)
}
