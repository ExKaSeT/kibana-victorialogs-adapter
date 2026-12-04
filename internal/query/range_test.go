package query

import (
	"errors"
	"testing"
	"time"
)

func TestTypedRange(t *testing.T) {
	tr := New().WithLogFields(nil, map[string]string{
		"label": "keyword", "stamp": "date_nanos", "count": "long",
	}, nil)
	cases := []struct {
		name, body, want string
	}{
		{"keyword with spaces", `{"query":{"range":{"label":{"lt":"foo baz"}}}}`, `label:<"foo baz"`},
		{"date with format and zone", `{"query":{"range":{"stamp":{"gt":"2010-03-06","format":"strict_date_optional_time","time_zone":"+01:00"}}}}`, `stamp:>"2010-03-06T22:59:59.999999999"`},
		{"precise numeric value", `{"query":{"range":{"count":{"gte":9007199254740993}}}}`, `count:>=9007199254740993`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tr.Translate([]byte(tc.body))
			if err != nil || got != tc.want {
				t.Fatalf("Translate = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestTypedRangeRejectsInvalidBounds(t *testing.T) {
	tr := New().WithLogFields(nil, map[string]string{"count": "integer", "stamp": "date"}, nil)
	for _, tc := range []struct{ body, typ, reason string }{
		{`{"query":{"range":{"count":{"lt":"foo"}}}}`, "number_format_exception", `For input string: "foo"`},
		{`{"query":{"range":{"stamp":{"gte":"now/not-a-unit"}}}}`, "parse_exception", "failed to parse date field [now/not-a-unit]"},
	} {
		_, err := tr.Translate([]byte(tc.body))
		var fieldError *FieldValueError
		if !errors.As(err, &fieldError) || fieldError.Type != tc.typ || fieldError.Reason != tc.reason {
			t.Fatalf("Translate(%s) error = %v, want %s %s", tc.body, err, tc.typ, tc.reason)
		}
	}
}

func TestParseDateBoundMath(t *testing.T) {
	zone := time.FixedZone("test", 7200)
	got, err := parseDateBound("2010-03-06T14:15:00||+1d/d", "", "lte", zone)
	want := time.Date(2010, 3, 7, 21, 59, 59, 999999999, time.UTC)
	if err != nil || !got.Equal(want) {
		t.Fatalf("parseDateBound = %s, %v, want %s", got, err, want)
	}
}
