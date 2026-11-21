package proxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

type logSortKind uint8

const (
	logSortMissing logSortKind = iota
	logSortNumber
	logSortDate
	logSortString
)

type logSortValue struct {
	kind   logSortKind
	output any
	date   time.Time
	number *big.Rat
	text   string
	nanos  bool
}

func decodeLogSortValue(raw json.RawMessage) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	switch value.(type) {
	case nil, string, json.Number, bool:
		return value, nil
	default:
		return nil, fmt.Errorf("sort values must be scalar")
	}
}

func logNumeric(value string) (*big.Rat, bool) {
	if len(value) > 128 || value == "" || !strings.ContainsRune("-0123456789", rune(value[0])) || !json.Valid([]byte(value)) {
		return nil, false
	}
	if i := strings.IndexAny(value, "eE"); i >= 0 {
		exponent, err := strconv.Atoi(value[i+1:])
		if err != nil || exponent < -324 || exponent > 308 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(value)
}

func sourceLogSortValue(field logSortField, value any) logSortValue {
	if value == nil {
		return logSortValue{}
	}
	text := fmt.Sprint(value)
	switch logSortType(field) {
	case "keyword", "constant_keyword", "wildcard", "text", "ip", "_id":
		return logSortValue{kind: logSortString, output: text, text: text}
	case "boolean":
		b, err := strconv.ParseBool(text)
		if err != nil {
			return logSortValue{}
		}
		if b {
			return logSortValue{kind: logSortNumber, output: true, number: big.NewRat(1, 1)}
		}
		return logSortValue{kind: logSortNumber, output: false, number: big.NewRat(0, 1)}
	}
	if t, ok := parseLogSortDate(text); ok && (logDateSort(field) || logSortType(field) == "") {
		return makeLogSortDate(field, t)
	}
	if number, ok := logNumeric(text); ok {
		if logDateSort(field) {
			// Numeric documents mapped as dates hold milliseconds, including date_nanos.
			if millis, err := strconv.ParseInt(text, 10, 64); err == nil {
				return makeLogSortDate(field, time.UnixMilli(millis))
			}
			return logSortValue{}
		}
		if field.numericType == "long" && !number.IsInt() {
			integer := new(big.Int).Quo(number.Num(), number.Denom())
			return logSortValue{kind: logSortNumber, output: json.Number(integer.String()), number: new(big.Rat).SetInt(integer)}
		}
		return logSortValue{kind: logSortNumber, output: json.Number(text), number: number}
	}
	if logDateSort(field) || isNumericLogSortType(logSortType(field)) {
		return logSortValue{}
	}
	return logSortValue{kind: logSortString, output: text, text: text}
}

func logSortType(field logSortField) string {
	switch field.field {
	case "_id":
		return "_id"
	case "_doc", "_shard_doc":
		return "long"
	case "_score":
		return "double"
	}
	if field.numericType != "" {
		return field.numericType
	}
	if field.mappingType != "" {
		return field.mappingType
	}
	if strings.HasPrefix(field.format, "strict_date_optional_time_nanos") {
		return "date_nanos"
	}
	if field.field == "@timestamp" || field.format != "" {
		return "date"
	}
	return ""
}

func logDateSort(field logSortField) bool {
	typ := logSortType(field)
	return typ == "date" || typ == "date_nanos"
}

func isNumericLogSortType(typ string) bool {
	switch typ {
	case "byte", "short", "integer", "long", "unsigned_long", "float", "half_float", "double", "scaled_float":
		return true
	default:
		return false
	}
}

func parseLogSortDate(value string) (time.Time, bool) {
	if len(value) < len(time.DateOnly) || value[4] != '-' || value[7] != '-' {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02 15:04:05", time.DateOnly} {
		if t, err := time.Parse(layout, value); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func makeLogSortDate(field logSortField, t time.Time) logSortValue {
	typ := logSortType(field)
	inferred := field.mappingType == "" && field.numericType == "" && field.format == ""
	nanos := typ == "date_nanos" || (inferred && t.Nanosecond()%1_000_000 != 0)
	if nanos && !time.Unix(0, t.UnixNano()).Equal(t) {
		return logSortValue{}
	}
	if !nanos {
		t = t.Truncate(time.Millisecond)
	}
	var output any = t.UnixMilli()
	if nanos {
		output = t.UnixNano()
	}
	if field.format != "" {
		output = formatLogSortDate(t, field.format)
	}
	return logSortValue{kind: logSortDate, date: t, output: output, nanos: nanos}
}

func formatLogSortDate(t time.Time, format string) string {
	format, _, _ = strings.Cut(format, "||")
	switch format {
	case "strict_date_optional_time_nanos":
		fraction := strings.TrimRight(fmt.Sprintf("%09d", t.Nanosecond()), "0")
		for len(fraction) < 3 {
			fraction += "0"
		}
		return t.UTC().Format("2006-01-02T15:04:05") + "." + fraction + "Z"
	case "date", "strict_date", "yyyy-MM-dd":
		return t.UTC().Format(time.DateOnly)
	case "epoch_millis":
		return strconv.FormatInt(t.UnixMilli(), 10)
	case "epoch_second":
		return strconv.FormatInt(t.Unix(), 10)
	default:
		return t.UTC().Format("2006-01-02T15:04:05.000Z")
	}
}

func cursorLogSortValue(field logSortField, raw any, hit logSortValue) (logSortValue, error) {
	if raw == nil {
		return logSortValue{}, nil
	}
	if !logDateSort(field) && hit.kind != logSortDate {
		return sourceLogSortValue(field, raw), nil
	}
	text := fmt.Sprint(raw)
	if date, ok := parseLogSortDate(text); ok {
		return makeLogSortDate(field, date), nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return logSortValue{}, fmt.Errorf("invalid date cursor for %q", field.field)
	}
	date := time.UnixMilli(n)
	format, _, _ := strings.Cut(field.format, "||")
	switch {
	case format == "epoch_second":
		date = time.Unix(n, 0)
	case format == "epoch_millis":
	case logSortType(field) == "date_nanos" || (field.mappingType == "" && field.numericType == "" && (hit.nanos || n >= 1e15 || n <= -1e15)):
		date = time.Unix(0, n)
	}
	return logSortValue{kind: logSortDate, date: date}, nil
}
