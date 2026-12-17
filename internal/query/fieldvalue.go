package query

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// FormatField renders a field name as a single LogsQL token.
func FormatField(field string) string {
	if bareTerm.MatchString(field) && !strings.HasPrefix(field, "-") {
		return field
	}
	return strconv.Quote(field)
}

// FieldValueError is a value rejected by the Elasticsearch field's mapping.
type FieldValueError struct {
	Type, Reason string
}

func (e *FieldValueError) Error() string { return e.Reason }

func isNumericFieldType(fieldType string) bool {
	switch fieldType {
	case "byte", "short", "integer", "long", "unsigned_long", "float", "half_float", "double", "scaled_float":
		return true
	default:
		return false
	}
}

var decimalNumber = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func validateNumber(fieldType, value string) error {
	bits := 64
	if fieldType == "float" || fieldType == "half_float" {
		bits = 32
	}
	if decimalNumber.MatchString(value) {
		if _, err := strconv.ParseFloat(value, bits); err == nil {
			return nil
		}
	}
	return &FieldValueError{Type: "number_format_exception", Reason: fmt.Sprintf("For input string: %q", value)}
}

func isDateFieldType(fieldType string) bool {
	return fieldType == "date" || fieldType == "date_nanos"
}
