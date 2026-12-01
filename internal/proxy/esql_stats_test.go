package proxy

import (
	"reflect"
	"testing"
)

func TestESQLStatsImplicitSumColumn(t *testing.T) {
	metrics, groups, err := parseESQLStats("SUM(value)")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := buildStatsQuery("*", groups, metrics), `* | stats sum(value) as "SUM(value)"`; got != want {
		t.Fatalf("Stats query = %q, want %q", got, want)
	}
	rows := []map[string]any{{"SUM(value)": "12"}}
	types := prepareESQLStatsRows(rows, metrics, nil)
	if types["SUM(value)"] != "long" || rows[0]["SUM(value)"] != int64(12) {
		t.Fatalf("aggregate type = %v, row = %#v", types, rows[0])
	}
}

func TestESQLStatsUsesDeclaredNumericTypes(t *testing.T) {
	metrics, groups, err := parseESQLStats("total = SUM(weight), COUNT(*), avg_value = AVG(value) BY country")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := buildStatsQuery("*", groups, metrics), `* | stats by (country) sum(weight) as total, count() as "COUNT(*)", avg(value) as avg_value`; got != want {
		t.Fatalf("Stats query = %q, want %q", got, want)
	}
	rows := []map[string]any{{"total": "12", "COUNT(*)": "9007199254740993", "avg_value": "NaN", "country": "UK"}}
	types := prepareESQLStatsRows(rows, metrics, map[string]string{"weight": "double"})
	wantTypes := map[string]string{"total": "double", "COUNT(*)": "long", "avg_value": "double"}
	wantRow := map[string]any{"total": float64(12), "COUNT(*)": int64(9007199254740993), "avg_value": nil, "country": "UK"}
	if !reflect.DeepEqual(types, wantTypes) || !reflect.DeepEqual(rows[0], wantRow) {
		t.Fatalf("aggregate types = %v, row = %#v", types, rows[0])
	}
}
