package savedobjects

// DocResponse is the ES /_doc response shape.
type DocResponse struct {
	Index       string `json:"_index"`
	ID          string `json:"_id"`
	Version     int64  `json:"_version,omitempty"`
	Result      string `json:"result"`
	SeqNo       int64  `json:"_seq_no,omitempty"`
	PrimaryTerm int64  `json:"_primary_term,omitempty"`
}

// ErrInfo is the inner {type, reason} payload shared by error envelopes.
type ErrInfo struct {
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

// ErrResponse is the ES error envelope.
type ErrResponse struct {
	Error  ErrInfo `json:"error"`
	Status int     `json:"status"`
}
