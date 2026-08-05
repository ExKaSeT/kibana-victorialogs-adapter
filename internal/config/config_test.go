package config

import (
	"os"
	"testing"
	"time"
)

func TestLoad_Defaults(t *testing.T) {
	cfg := Load()
	if cfg.Listen.Port != 9200 {
		t.Errorf("default port = %d, want 9200", cfg.Listen.Port)
	}
	if cfg.Backends.VictoriaLogs.URL != defaultVLURL {
		t.Errorf("default VL URL = %q", cfg.Backends.VictoriaLogs.URL)
	}
	if cfg.FieldCache.TTL != 60*time.Second {
		t.Errorf("default TTL = %v, want 60s", cfg.FieldCache.TTL)
	}
	if cfg.SavedObjects.BoltPath != defaultBoltPath {
		t.Errorf("default bolt_path = %q", cfg.SavedObjects.BoltPath)
	}
}

func TestStreamThreshold(t *testing.T) {
	if got := Load().Search.StreamThreshold; got != 1000 {
		t.Errorf("default stream threshold = %d, want 1000", got)
	}

	t.Setenv("PROXY_STREAM_THRESHOLD", "250")
	if got := Load().Search.StreamThreshold; got != 250 {
		t.Errorf("env stream threshold = %d, want 250", got)
	}

	c := defaults()
	c.Search.StreamThreshold = -1
	if err := c.Validate(); err == nil {
		t.Error("negative stream threshold must fail validation")
	}
}

func TestStoreBackendConfig(t *testing.T) {
	cfg := Load()
	if cfg.Store.Backend != "bolt" {
		t.Errorf("default store backend = %q, want bolt", cfg.Store.Backend)
	}

	t.Setenv("PROXY_STORE", "etcd")
	t.Setenv("PROXY_ETCD_ENDPOINTS", "http://e1:2379, http://e2:2379")
	cfg = Load()
	if cfg.Store.Backend != "etcd" {
		t.Errorf("store backend = %q, want etcd", cfg.Store.Backend)
	}
	if len(cfg.Store.EtcdEndpoints) != 2 || cfg.Store.EtcdEndpoints[0] != "http://e1:2379" || cfg.Store.EtcdEndpoints[1] != "http://e2:2379" {
		t.Errorf("etcd endpoints = %v, want two trimmed endpoints", cfg.Store.EtcdEndpoints)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("etcd config with endpoints must validate: %v", err)
	}

	c := defaults()
	c.Store.Backend = "etcd"
	if err := c.Validate(); err == nil {
		t.Error("etcd backend without endpoints must fail validation")
	}

	c = defaults()
	c.Store.Backend = "cassandra"
	if err := c.Validate(); err == nil {
		t.Error("unknown store backend must fail validation")
	}
}

func TestRateLimitConfig(t *testing.T) {
	cfg := Load()
	if cfg.RateLimit.RPS != 0 {
		t.Errorf("default rate limit rps = %v, want 0 (disabled)", cfg.RateLimit.RPS)
	}

	t.Setenv("PROXY_RATE_LIMIT_RPS", "12.5")
	t.Setenv("PROXY_RATE_LIMIT_BURST", "40")
	cfg = Load()
	if cfg.RateLimit.RPS != 12.5 || cfg.RateLimit.Burst != 40 {
		t.Errorf("rate limit = %+v, want 12.5/40", cfg.RateLimit)
	}

	c := defaults()
	c.RateLimit.RPS = -1
	if err := c.Validate(); err == nil {
		t.Error("negative rps must fail validation")
	}
}

func TestTenantsFromEnv(t *testing.T) {
	t.Setenv("PROXY_TENANTS", "team1-*=1:10, team2-*=2, audit=3:0")

	cfg := Load()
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

func TestTenantsFromYAML(t *testing.T) {
	path := writeTempConfig(t, `
tenants:
  - index_pattern: "team1-*"
    account_id: 1
    project_id: 10
`)
	cfg, err := LoadFromFile(path)
	if err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	if len(cfg.Tenants) != 1 || cfg.Tenants[0].IndexPattern != "team1-*" || cfg.Tenants[0].AccountID != 1 || cfg.Tenants[0].ProjectID != 10 {
		t.Fatalf("tenants = %+v, want team1-* 1:10", cfg.Tenants)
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

	cfg := Load()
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

func TestLoadFromFile(t *testing.T) {
	path := writeTempConfig(t, `
listen:
  address: "127.0.0.1"
  port: 9300
backends:
  victorialogs:
    url: "http://vl-host:9428"
`)

	cfg, err := LoadFromFile(path)
	if err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	if cfg.Listen.Port != 9300 {
		t.Errorf("port = %d, want 9300", cfg.Listen.Port)
	}
	if cfg.Backends.VictoriaLogs.URL != "http://vl-host:9428" {
		t.Errorf("VL URL = %q", cfg.Backends.VictoriaLogs.URL)
	}
}

func TestLoadFromFile_MissingFile(t *testing.T) {
	_, err := LoadFromFile("/nonexistent/path.yaml")
	if err == nil {
		t.Error("expected error for missing file")
	}
}

func TestLoadAuto_FileWhenEnvSet(t *testing.T) {
	path := writeTempConfig(t, "listen:\n  port: 1234\n")
	t.Setenv("PROXY_CONFIG", path)

	cfg, err := LoadAuto()
	if err != nil {
		t.Fatalf("LoadAuto: %v", err)
	}
	if cfg.Listen.Port != 1234 {
		t.Fatalf("port: want 1234 got %d", cfg.Listen.Port)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("partial file should overlay defaults and validate: %v", err)
	}
}

func TestLoadAuto_EnvOnlyWhenUnset(t *testing.T) {
	t.Setenv("PROXY_CONFIG", "")

	cfg, err := LoadAuto()
	if err != nil {
		t.Fatalf("LoadAuto: %v", err)
	}
	if cfg.Listen.Port != defaultListenPort {
		t.Fatalf("port: want %d got %d", defaultListenPort, cfg.Listen.Port)
	}
}

func TestESVersion(t *testing.T) {
	if got := Load().ESVersion; got != defaultESVersion {
		t.Errorf("default es_version = %q, want %q", got, defaultESVersion)
	}

	t.Setenv("PROXY_ES_VERSION", "9.1.0")
	if got := Load().ESVersion; got != "9.1.0" {
		t.Errorf("env es_version = %q, want 9.1.0", got)
	}

	t.Setenv("PROXY_ES_VERSION", "nine")
	c := Load()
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

func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	f, err := os.CreateTemp("", "config-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(f.Name()) })
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return f.Name()
}
