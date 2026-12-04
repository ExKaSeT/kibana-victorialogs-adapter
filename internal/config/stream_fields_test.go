package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestLoadStreamFields(t *testing.T) {
	t.Setenv("PROXY_STREAM_FIELDS", " ")
	if got := mustLoad(t).Search.StreamFields; len(got) != 0 {
		t.Fatalf("empty stream fields: %v", got)
	}
	t.Setenv("PROXY_STREAM_FIELDS", " container.labels.sage_env, app,container.name, host.name, app ")
	want := []string{"container.labels.sage_env", "app", "container.name", "host.name"}
	if got := mustLoad(t).Search.StreamFields; !reflect.DeepEqual(got, want) {
		t.Fatalf("configured stream fields = %v, want %v", got, want)
	}

	for _, raw := range []string{"app,,env", "app, ", ",app", "app*", "app?", "app[ab]", "_msg", "_time", "@timestamp", "_stream", "_stream_id", "_id", "_kvl_empty_fields", "_kvl_keyword_utf16"} {
		t.Setenv("PROXY_STREAM_FIELDS", raw)
		if cfg, err := Load(); cfg != nil || err == nil || !strings.Contains(err.Error(), "PROXY_STREAM_FIELDS") {
			t.Errorf("Load with %q returned (%v, %v), want a configuration error", raw, cfg, err)
		}
	}
}
