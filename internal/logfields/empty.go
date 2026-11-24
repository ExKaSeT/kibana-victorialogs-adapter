package logfields

import "encoding/json"

// Message is the VictoriaLogs field that holds the log message.
const Message = "_msg"

// EmptyFields records explicit empty strings that VictoriaLogs drops on ingestion.
const EmptyFields = "_kvl_empty_fields"

func CanBeEmpty(field string) bool {
	switch field {
	case "", EmptyFields, "_id", "_time", "@timestamp", "_stream", "_stream_id":
		return false
	default:
		return true
	}
}

// RestoreEmptyStrings decodes VictoriaLogs' string representation of the JSON
// array and removes the ingestion metadata from the hit.
func RestoreEmptyStrings(source map[string]any) {
	raw, present := source[EmptyFields]
	if !present {
		return
	}
	delete(source, EmptyFields)
	encoded, _ := raw.(string)
	var names []any
	if json.Unmarshal([]byte(encoded), &names) != nil {
		return
	}
	for _, item := range names {
		name, ok := item.(string)
		if _, present := source[name]; ok && !present && CanBeEmpty(name) {
			source[name] = ""
		}
	}
}
