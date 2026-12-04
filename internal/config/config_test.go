package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("PROXY_VL_URL", "")
	t.Setenv("PROXY_FIELD_CACHE_TTL", "")
	cfg := mustLoad(t)
	if cfg.Listen.Port != 9200 {
		t.Errorf("default port = %d, want 9200", cfg.Listen.Port)
	}
	if cfg.Backends.VictoriaLogs.URL != defaultVLURL {
		t.Errorf("default VL URL = %q", cfg.Backends.VictoriaLogs.URL)
	}
	if cfg.FieldCache.TTL != 5*time.Minute {
		t.Errorf("default TTL = %v, want 5m", cfg.FieldCache.TTL)
	}
	if cfg.SavedObjects.BoltPath != defaultBoltPath {
		t.Errorf("default bolt_path = %q", cfg.SavedObjects.BoltPath)
	}
}

func TestFieldCacheTTLFromEnv(t *testing.T) {
	t.Setenv("PROXY_FIELD_CACHE_TTL", "7s")
	if got := mustLoad(t).FieldCache.TTL; got != 7*time.Second {
		t.Errorf("env field cache TTL = %v, want 7s", got)
	}
}

func TestStreamThreshold(t *testing.T) {
	if got := mustLoad(t).Search.StreamThreshold; got != 1000 {
		t.Errorf("default stream threshold = %d, want 1000", got)
	}

	t.Setenv("PROXY_STREAM_THRESHOLD", "250")
	if got := mustLoad(t).Search.StreamThreshold; got != 250 {
		t.Errorf("env stream threshold = %d, want 250", got)
	}

	c := defaults()
	c.Search.StreamThreshold = -1
	if err := c.Validate(); err == nil {
		t.Error("negative stream threshold must fail validation")
	}
}

func TestLegacySettings(t *testing.T) {
	for _, tc := range []struct {
		name, env, value string
	}{
		{"YAML file", "PROXY_CONFIG", "/example/adapter.yaml"},
		{"memory storage", "PROXY_STORE", "memory"},
		{"etcd storage", "PROXY_STORE", "etcd"},
		{"etcd endpoints", "PROXY_ETCD_ENDPOINTS", "http://example.invalid"},
		{"empty etcd endpoints", "PROXY_ETCD_ENDPOINTS", ""},
		{"etcd timeout", "PROXY_ETCD_DIAL_TIMEOUT", "1s"},
		{"rate limit", "PROXY_RATE_LIMIT_RPS", "100"},
		{"rate limit burst", "PROXY_RATE_LIMIT_BURST", "200"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.env, tc.value)
			cfg, err := Load()
			if cfg != nil || err == nil || !strings.Contains(err.Error(), tc.env) {
				t.Fatalf("Load() = %v, %v, want an error about %s", cfg, err, tc.env)
			}
		})
	}
}

func TestLegacyBoltPath(t *testing.T) {
	t.Setenv("PROXY_STORE", "bolt")
	t.Setenv("PROXY_BOLT_PATH", "existing.db")
	if got := mustLoad(t).SavedObjects.BoltPath; got != "existing.db" {
		t.Errorf("BoltDB path = %q, want existing.db", got)
	}
}

func TestTenantsFromEnv(t *testing.T) {
	t.Setenv("PROXY_TENANTS", "team1-*=1:10, team2-*=2, audit=3:0")

	cfg := mustLoad(t)
	want := []TenantRule{
		{IndexPattern: "team1-*", AccountID: 1, ProjectID: 10},
		{IndexPattern: "team2-*", AccountID: 2, ProjectID: 0},
		{IndexPattern: "audit", AccountID: 3, ProjectID: 0},
	}
	if len(cfg.Tenants) != len(want) {
		t.Fatalf("tenants = %+v, want %+v", cfg.Tenants, want)
	}
	for i, w := range want {
		if cfg.Tenants[i] != w {
			t.Errorf("tenants[%d] = %+v, want %+v", i, cfg.Tenants[i], w)
		}
	}
}

func TestValidateTenants(t *testing.T) {
	c := defaults()
	c.Tenants = []TenantRule{{IndexPattern: "", AccountID: 1}}
	if err := c.Validate(); err == nil {
		t.Error("empty tenant pattern must fail validation")
	}

	c = defaults()
	c.Tenants = []TenantRule{{IndexPattern: "x", AccountID: -1}}
	if err := c.Validate(); err == nil {
		t.Error("negative account_id must fail validation")
	}
}

func TestLoad_EnvOverrides(t *testing.T) {
	t.Setenv("PROXY_PORT", "8080")
	t.Setenv("PROXY_VL_URL", "http://vl:9428")
	t.Setenv("PROXY_BOLT_PATH", "/tmp/test.db")

	cfg := mustLoad(t)
	if cfg.Listen.Port != 8080 {
		t.Errorf("port = %d, want 8080", cfg.Listen.Port)
	}
	if cfg.Backends.VictoriaLogs.URL != "http://vl:9428" {
		t.Errorf("VL URL = %q, want http://vl:9428", cfg.Backends.VictoriaLogs.URL)
	}
	if cfg.SavedObjects.BoltPath != "/tmp/test.db" {
		t.Errorf("bolt_path = %q, want /tmp/test.db", cfg.SavedObjects.BoltPath)
	}
}

func TestESVersion(t *testing.T) {
	if got := mustLoad(t).ESVersion; got != "8.19.25" {
		t.Errorf("default ES version = %q, want 8.19.25", got)
	}

	t.Setenv("PROXY_ES_VERSION", "9.1.0")
	if got := mustLoad(t).ESVersion; got != "9.1.0" {
		t.Errorf("env es_version = %q, want 9.1.0", got)
	}

	t.Setenv("PROXY_ES_VERSION", "nine")
	c := mustLoad(t)
	if err := c.Validate(); err == nil {
		t.Error("non-semver es_version must fail validation")
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		mut     func(*Config)
		wantErr bool
	}{
		{"defaults valid", func(*Config) {}, false},
		{"empty address", func(c *Config) { c.Listen.Address = "" }, true},
		{"port zero", func(c *Config) { c.Listen.Port = 0 }, true},
		{"port too high", func(c *Config) { c.Listen.Port = 99999 }, true},
		{"bad VL URL", func(c *Config) { c.Backends.VictoriaLogs.URL = "ftp://nope" }, true},
		{"bad log level", func(c *Config) { c.Logging.Level = "spam" }, true},
		{"bad log format", func(c *Config) { c.Logging.Format = "xml" }, true},
		{"zero TTL", func(c *Config) { c.FieldCache.TTL = 0 }, true},
		{"zero max entries", func(c *Config) { c.FieldCache.MaxEntries = 0 }, true},
		{"empty bolt_path", func(c *Config) { c.SavedObjects.BoltPath = "" }, true},
		{"zero scroll_ttl", func(c *Config) { c.SavedObjects.ScrollTTL = 0 }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := defaults()
			tt.mut(c)
			err := c.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() err=%v wantErr=%v", err, tt.wantErr)
			}
		})
	}
}

func mustLoad(t *testing.T) *Config {
	t.Helper()
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}
