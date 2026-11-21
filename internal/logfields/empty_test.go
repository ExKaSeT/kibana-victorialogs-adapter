package logfields

import (
	"reflect"
	"testing"
)

func TestRestoreEmptyStrings(t *testing.T) {
	source := map[string]any{
		EmptyFields: `["extension.raw","kept",null,7,"@timestamp","_id","_time","_kvl_empty_fields",""]`,
		"kept":      "nonempty",
	}
	RestoreEmptyStrings(source)
	want := map[string]any{"extension.raw": "", "kept": "nonempty"}
	if !reflect.DeepEqual(source, want) {
		t.Fatalf("restored source = %#v, want %#v", source, want)
	}
}
