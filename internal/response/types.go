package response

import "encoding/json"

type ESSearchResponse struct {
	Took     int            `json:"took"`
	TimedOut bool           `json:"timed_out"`
	Shards   ESShard        `json:"_shards"`
	Hits     ESHits         `json:"hits"`
	Aggs     ESAggregations `json:"aggregations,omitempty"`
	ScrollID string         `json:"_scroll_id,omitempty"`
}

type ESShard struct {
	Total      int `json:"total"`
	Successful int `json:"successful"`
	Skipped    int `json:"skipped"`
	Failed     int `json:"failed"`
}

type ESHits struct {
	Total    ESTotal `json:"total"`
	MaxScore float64 `json:"max_score"`
	Hits     []ESHit `json:"hits"`
}

type ESTotal struct {
	Value    int    `json:"value"`
	Relation string `json:"relation"`
	AsInt    bool   `json:"-"`
}

func (t ESTotal) MarshalJSON() ([]byte, error) {
	if t.AsInt {
		return json.Marshal(t.Value)
	}
	type total ESTotal
	return json.Marshal(total(t))
}

type ESHit struct {
	Index     string              `json:"_index"`
	ID        string              `json:"_id"`
	Score     float64             `json:"_score"`
	Source    map[string]any      `json:"_source"`
	Highlight map[string][]string `json:"highlight,omitempty"`
	Sort      []any               `json:"sort,omitempty"`
	Fields    map[string][]any    `json:"fields,omitempty"`
}
