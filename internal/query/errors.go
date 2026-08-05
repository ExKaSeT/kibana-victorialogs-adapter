package query

import (
	"errors"
	"fmt"
)

type FeatureKind string

const (
	KindQuery       FeatureKind = "query"
	KindAggregation FeatureKind = "aggregation"
	KindPipelineAgg FeatureKind = "pipeline-agg"
)

// UnsupportedFeatureError marks an ES feature the VictoriaLogs backend cannot
// execute. Reason states the limitation in one line for operators.
type UnsupportedFeatureError struct {
	Kind    FeatureKind
	Feature string
	Reason  string
}

func (e *UnsupportedFeatureError) Error() string {
	return fmt.Sprintf("unsupported %s: %s (%s)", e.Kind, e.Feature, e.Reason)
}

// ErrMatchNone short-circuits a search: the query matches no documents, so the
// proxy answers with an empty hits response without calling VictoriaLogs.
var ErrMatchNone = errors.New("query matches no documents")
