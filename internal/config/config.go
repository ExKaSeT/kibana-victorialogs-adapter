package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// esVersionRe matches a bare semver X.Y.Z (no pre-release/build suffixes).
var esVersionRe = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

const (
	defaultListenAddress = "0.0.0.0"
	defaultListenPort    = 9200
	defaultVLURL         = "http://localhost:9428"
	defaultFieldCacheTTL = 5 * time.Minute
	defaultFieldCacheMax = 1000
	defaultLogLevel      = "info"
	defaultLogFormat     = "json"
	defaultBoltPath      = "./var/savedobjects.db"
	defaultScrollTTL     = time.Minute
	defaultStreamThresh  = 1000
	// defaultESVersion is the reported Elasticsearch version; Kibana rejects a
	// backend whose major differs from its own or whose minor is ahead.
	defaultESVersion = "8.19.25"

	maxPort = 65535
)

type Config struct {
	Listen       ListenConfig
	Backends     BackendsConfig
	FieldCache   FieldCacheConfig
	Logging      LoggingConfig
	SavedObjects SavedObjectsConfig
	Search       SearchConfig
	Tenants      []TenantRule
	// ESVersion is the Elasticsearch version reported to Kibana (metadata
	// stubs). Must be semver (X.Y.Z); Kibana matches it against its own version.
	ESVersion string
}

// SearchConfig tunes log-query behavior.
type SearchConfig struct {
	// StreamThreshold streams _search responses when the requested size is at
	// least this value; 0 disables streaming.
	StreamThreshold int
	// StreamFields are log fields already present in VictoriaLogs stream labels.
	StreamFields []string
}

// TenantRule routes queries whose index matches IndexPattern (glob) to a
// VictoriaLogs tenant.
type TenantRule struct {
	IndexPattern string
	AccountID    int
	ProjectID    int
}

type ListenConfig struct {
	Address string
	Port    int
}

type BackendsConfig struct {
	VictoriaLogs BackendConfig
}

type BackendConfig struct {
	URL string
}

type FieldCacheConfig struct {
	TTL        time.Duration
	MaxEntries int
}

type LoggingConfig struct {
	Level  string
	Format string
}

type SavedObjectsConfig struct {
	BoltPath  string
	ScrollTTL time.Duration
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
	for _, field := range c.Search.StreamFields {
		if err := validateStreamField(field); err != nil {
			return err
		}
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

// Load reads environment variables over the built-in defaults.
func Load() (*Config, error) {
	if os.Getenv("PROXY_CONFIG") != "" {
		return nil, fmt.Errorf("PROXY_CONFIG was removed: pass settings through environment variables, including PROXY_BOLT_PATH for an existing database")
	}
	for _, key := range []string{"PROXY_RATE_LIMIT_RPS", "PROXY_RATE_LIMIT_BURST"} {
		if os.Getenv(key) != "" {
			return nil, fmt.Errorf("remove obsolete %s: the adapter no longer limits requests", key)
		}
	}
	if value := os.Getenv("PROXY_STORE"); value != "" && value != "bolt" {
		return nil, fmt.Errorf("unsupported PROXY_STORE: saved objects require a BoltDB file (PROXY_BOLT_PATH)")
	}
	for _, key := range []string{"PROXY_ETCD_ENDPOINTS", "PROXY_ETCD_DIAL_TIMEOUT"} {
		if _, set := os.LookupEnv(key); set {
			return nil, fmt.Errorf("remove obsolete %s: saved objects require a BoltDB file", key)
		}
	}
	cfg := defaults()
	applyEnvOverrides(cfg)
	fields, err := parseStreamFieldsEnv(os.Getenv("PROXY_STREAM_FIELDS"))
	if err != nil {
		return nil, err
	}
	cfg.Search.StreamFields = fields
	return cfg, nil
}

func defaults() *Config {
	return &Config{
		Listen:       ListenConfig{Address: defaultListenAddress, Port: defaultListenPort},
		Backends:     BackendsConfig{VictoriaLogs: BackendConfig{URL: defaultVLURL}},
		FieldCache:   FieldCacheConfig{TTL: defaultFieldCacheTTL, MaxEntries: defaultFieldCacheMax},
		Logging:      LoggingConfig{Level: defaultLogLevel, Format: defaultLogFormat},
		SavedObjects: SavedObjectsConfig{BoltPath: defaultBoltPath, ScrollTTL: defaultScrollTTL},
		Search:       SearchConfig{StreamThreshold: defaultStreamThresh},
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
	setStringEnv("PROXY_BOLT_PATH", &cfg.SavedObjects.BoltPath)
	setDurationEnv("PROXY_SCROLL_TTL", &cfg.SavedObjects.ScrollTTL)
	setIntEnv("PROXY_STREAM_THRESHOLD", &cfg.Search.StreamThreshold)
	setStringEnv("PROXY_ES_VERSION", &cfg.ESVersion)
	if rules := parseTenantsEnv(os.Getenv("PROXY_TENANTS")); rules != nil {
		cfg.Tenants = rules
	}
}

// parseTenantsEnv reads "pattern=account[:project],..." into tenant rules.
// Malformed entries are skipped.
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
