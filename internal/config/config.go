package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// esVersionRe matches a bare semver X.Y.Z (no pre-release/build suffixes).
var esVersionRe = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

const (
	defaultListenAddress = "0.0.0.0"
	defaultListenPort    = 9200
	defaultVLURL         = "http://localhost:9428"
	defaultFieldCacheTTL = 60 * time.Second
	defaultFieldCacheMax = 1000
	defaultLogLevel      = "info"
	defaultLogFormat     = "json"
	defaultServiceName   = "kibana-victorialogs-adapter"
	defaultServiceVer    = "0.1.0"
	defaultBoltPath      = "./var/savedobjects.db"
	defaultScrollTTL     = time.Minute
	defaultStreamThresh  = 1000
	// defaultESVersion is the reported Elasticsearch version; Kibana rejects a
	// backend whose major differs from its own or whose minor is ahead.
	defaultESVersion = "8.17.0"

	maxPort = 65535
)

type Config struct {
	Listen       ListenConfig       `yaml:"listen"`
	Backends     BackendsConfig     `yaml:"backends"`
	FieldCache   FieldCacheConfig   `yaml:"field_cache"`
	Logging      LoggingConfig      `yaml:"logging"`
	Telemetry    TelemetryConfig    `yaml:"telemetry"`
	SavedObjects SavedObjectsConfig `yaml:"savedobjects"`
	Search       SearchConfig       `yaml:"search"`
	Tenants      []TenantRule       `yaml:"tenants"`
	RateLimit    RateLimitConfig    `yaml:"rate_limit"`
	Store        StoreConfig        `yaml:"store"`
	// ESVersion is the Elasticsearch version reported to Kibana (metadata
	// stubs). Must be semver (X.Y.Z); Kibana matches it against its own version.
	ESVersion string `yaml:"es_version"`
}

// StoreConfig selects the saved-object storage backend.
type StoreConfig struct {
	// Backend: "bolt" (embedded file, default), "memory" (ephemeral), or
	// "etcd" (shared cluster for HA replicas).
	Backend         string        `yaml:"backend"`
	EtcdEndpoints   []string      `yaml:"etcd_endpoints"`
	EtcdDialTimeout time.Duration `yaml:"etcd_dial_timeout"`
}

// RateLimitConfig throttles requests per client IP; RPS 0 disables limiting.
type RateLimitConfig struct {
	RPS   float64 `yaml:"rps"`
	Burst int     `yaml:"burst"`
}

// SearchConfig tunes log-query behavior.
type SearchConfig struct {
	// StreamThreshold streams _search responses when the requested size is at
	// least this value; 0 disables streaming.
	StreamThreshold int `yaml:"stream_threshold"`
}

// TenantRule routes queries whose index matches IndexPattern (glob) to a
// VictoriaLogs tenant.
type TenantRule struct {
	IndexPattern string `yaml:"index_pattern"`
	AccountID    int    `yaml:"account_id"`
	ProjectID    int    `yaml:"project_id"`
}

type ListenConfig struct {
	Address string `yaml:"address"`
	Port    int    `yaml:"port"`
}

type BackendsConfig struct {
	VictoriaLogs BackendConfig `yaml:"victorialogs"`
}

type BackendConfig struct {
	URL string `yaml:"url"`
}

type FieldCacheConfig struct {
	TTL        time.Duration `yaml:"ttl"`
	MaxEntries int           `yaml:"max_entries"`
}

type LoggingConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

type TelemetryConfig struct {
	OTLPEndpoint   string `yaml:"otlp_endpoint"`
	ServiceName    string `yaml:"service_name"`
	ServiceVersion string `yaml:"service_version"`
}

type SavedObjectsConfig struct {
	BoltPath  string        `yaml:"bolt_path"`
	ScrollTTL time.Duration `yaml:"scroll_ttl"`
}

func (c *Config) Validate() error {
	if c.Listen.Address == "" {
		return fmt.Errorf("listen address is required")
	}
	if c.Listen.Port <= 0 || c.Listen.Port > maxPort {
		return fmt.Errorf("invalid listen port: %d", c.Listen.Port)
	}
	if err := validateURL("victorialogs", c.Backends.VictoriaLogs.URL); err != nil {
		return err
	}
	if !validLevel(c.Logging.Level) {
		return fmt.Errorf("invalid log level: %q", c.Logging.Level)
	}
	if !validFormat(c.Logging.Format) {
		return fmt.Errorf("invalid log format: %q", c.Logging.Format)
	}
	if c.FieldCache.TTL <= 0 {
		return fmt.Errorf("field_cache.ttl must be > 0")
	}
	if c.FieldCache.MaxEntries <= 0 {
		return fmt.Errorf("field_cache.max_entries must be > 0")
	}
	if c.SavedObjects.BoltPath == "" {
		return fmt.Errorf("savedobjects.bolt_path is required")
	}
	if c.SavedObjects.ScrollTTL <= 0 {
		return fmt.Errorf("savedobjects.scroll_ttl must be > 0")
	}
	if c.Search.StreamThreshold < 0 {
		return fmt.Errorf("search.stream_threshold must be >= 0")
	}
	if !esVersionRe.MatchString(c.ESVersion) {
		return fmt.Errorf("invalid es_version %q: must be X.Y.Z", c.ESVersion)
	}
	for i, t := range c.Tenants {
		if t.IndexPattern == "" {
			return fmt.Errorf("tenants[%d].index_pattern is required", i)
		}
		if t.AccountID < 0 || t.ProjectID < 0 {
			return fmt.Errorf("tenants[%d] ids must be >= 0", i)
		}
	}
	if c.RateLimit.RPS < 0 || c.RateLimit.Burst < 0 {
		return fmt.Errorf("rate_limit values must be >= 0")
	}
	switch c.Store.Backend {
	case "bolt", "memory":
	case "etcd":
		if len(c.Store.EtcdEndpoints) == 0 {
			return fmt.Errorf("store.etcd_endpoints required for the etcd backend")
		}
	default:
		return fmt.Errorf("invalid store.backend: %q", c.Store.Backend)
	}
	return nil
}

func validateURL(name, raw string) error {
	if raw == "" {
		return fmt.Errorf("%s URL is required", name)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid %s URL: %q", name, raw)
	}
	return nil
}

func validLevel(s string) bool {
	switch strings.ToLower(s) {
	case "debug", "info", "warn", "warning", "error":
		return true
	default:
		return false
	}
}

func validFormat(s string) bool {
	switch strings.ToLower(s) {
	case "json", "text":
		return true
	default:
		return false
	}
}

// Load returns a config populated from environment variables with built-in defaults.
func Load() *Config {
	cfg := defaults()
	applyEnvOverrides(cfg)
	return cfg
}

// LoadFromFile overlays a YAML config file on built-in defaults, then applies
// environment variable overrides. Partial files inherit unspecified defaults.
func LoadFromFile(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open config file: %w", err)
	}
	defer f.Close()

	cfg := defaults()
	if err := yaml.NewDecoder(f).Decode(cfg); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	applyEnvOverrides(cfg)
	return cfg, nil
}

// LoadAuto loads from the PROXY_CONFIG file when set, otherwise from env + defaults.
func LoadAuto() (*Config, error) {
	if path := os.Getenv("PROXY_CONFIG"); path != "" {
		return LoadFromFile(path)
	}
	return Load(), nil
}

func defaults() *Config {
	return &Config{
		Listen:       ListenConfig{Address: defaultListenAddress, Port: defaultListenPort},
		Backends:     BackendsConfig{VictoriaLogs: BackendConfig{URL: defaultVLURL}},
		FieldCache:   FieldCacheConfig{TTL: defaultFieldCacheTTL, MaxEntries: defaultFieldCacheMax},
		Logging:      LoggingConfig{Level: defaultLogLevel, Format: defaultLogFormat},
		Telemetry:    TelemetryConfig{ServiceName: defaultServiceName, ServiceVersion: defaultServiceVer},
		SavedObjects: SavedObjectsConfig{BoltPath: defaultBoltPath, ScrollTTL: defaultScrollTTL},
		Search:       SearchConfig{StreamThreshold: defaultStreamThresh},
		Store:        StoreConfig{Backend: "bolt", EtcdDialTimeout: 5 * time.Second},
		ESVersion:    defaultESVersion,
	}
}

func applyEnvOverrides(cfg *Config) {
	setStringEnv("PROXY_LISTEN_ADDR", &cfg.Listen.Address)
	setIntEnv("PROXY_PORT", &cfg.Listen.Port)
	setStringEnv("PROXY_VL_URL", &cfg.Backends.VictoriaLogs.URL)
	setDurationEnv("PROXY_FIELD_CACHE_TTL", &cfg.FieldCache.TTL)
	setIntEnv("PROXY_FIELD_CACHE_MAX", &cfg.FieldCache.MaxEntries)
	setStringEnv("PROXY_LOG_LEVEL", &cfg.Logging.Level)
	setStringEnv("PROXY_LOG_FORMAT", &cfg.Logging.Format)
	setStringEnv("PROXY_OTLP_ENDPOINT", &cfg.Telemetry.OTLPEndpoint)
	setStringEnv("PROXY_SERVICE_NAME", &cfg.Telemetry.ServiceName)
	setStringEnv("PROXY_SERVICE_VERSION", &cfg.Telemetry.ServiceVersion)
	setStringEnv("PROXY_BOLT_PATH", &cfg.SavedObjects.BoltPath)
	setDurationEnv("PROXY_SCROLL_TTL", &cfg.SavedObjects.ScrollTTL)
	setIntEnv("PROXY_STREAM_THRESHOLD", &cfg.Search.StreamThreshold)
	setFloatEnv("PROXY_RATE_LIMIT_RPS", &cfg.RateLimit.RPS)
	setIntEnv("PROXY_RATE_LIMIT_BURST", &cfg.RateLimit.Burst)
	setStringEnv("PROXY_STORE", &cfg.Store.Backend)
	setDurationEnv("PROXY_ETCD_DIAL_TIMEOUT", &cfg.Store.EtcdDialTimeout)
	setStringEnv("PROXY_ES_VERSION", &cfg.ESVersion)
	if raw := os.Getenv("PROXY_ETCD_ENDPOINTS"); raw != "" {
		cfg.Store.EtcdEndpoints = splitTrimmed(raw)
	}
	if rules := parseTenantsEnv(os.Getenv("PROXY_TENANTS")); rules != nil {
		cfg.Tenants = rules
	}
}

func splitTrimmed(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// parseTenantsEnv reads "pattern=account[:project],..." into tenant rules.
// Malformed entries are skipped; an empty value returns nil (keep config).
func parseTenantsEnv(raw string) []TenantRule {
	if raw == "" {
		return nil
	}
	var rules []TenantRule
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		pattern, ids, ok := strings.Cut(entry, "=")
		if !ok || pattern == "" {
			continue
		}
		accountStr, projectStr, _ := strings.Cut(ids, ":")
		account, err := strconv.Atoi(strings.TrimSpace(accountStr))
		if err != nil {
			continue
		}
		project := 0
		if projectStr != "" {
			if project, err = strconv.Atoi(strings.TrimSpace(projectStr)); err != nil {
				continue
			}
		}
		rules = append(rules, TenantRule{IndexPattern: pattern, AccountID: account, ProjectID: project})
	}
	return rules
}

func setStringEnv(key string, dst *string) {
	if v := os.Getenv(key); v != "" {
		*dst = v
	}
}

func setIntEnv(key string, dst *int) {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			*dst = n
		}
	}
}

func setDurationEnv(key string, dst *time.Duration) {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			*dst = d
		}
	}
}

func setFloatEnv(key string, dst *float64) {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			*dst = f
		}
	}
}
