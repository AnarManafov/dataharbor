package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

// ConfigFile is the path to the configuration file
var ConfigFile string

var (
	config     *Config
	configOnce sync.Once
	configMu   sync.RWMutex
)

// Config represents the application configuration
type Config struct {
	Env      string         `mapstructure:"env" yaml:"env"`
	Server   ServerConfig   `mapstructure:"server" yaml:"server"`
	Logging  LoggingConfig  `mapstructure:"logging" yaml:"logging"`
	XRD      XRDConfig      `mapstructure:"xrd" yaml:"xrd"`
	Auth     AuthConfig     `mapstructure:"auth" yaml:"auth"`
	Frontend FrontendConfig `mapstructure:"frontend" yaml:"frontend"`
}

// FrontendConfig represents the frontend configuration
type FrontendConfig struct {
	URL        string   `mapstructure:"url" yaml:"url"`
	AssetPaths []string `mapstructure:"asset_paths" yaml:"asset_paths"`
	DistDir    string   `mapstructure:"dist_dir" yaml:"dist_dir"`
}

// DefaultDebugBodyLogLimit is the default of server.debug_body_log_limit, and
// the limit used when it is zero or negative.
const DefaultDebugBodyLogLimit = 4096

// MaxDebugBodyLogLimit is the largest server.debug_body_log_limit honoured
// (1 MiB); a larger value is clamped to it. The debug middleware keeps up to
// this many bytes of each body per request, so an unbounded value would let
// one setting reserve arbitrary memory (or panic in make) on every request.
const MaxDebugBodyLogLimit = 1 << 20

// EffectiveDebugBodyLogLimit returns the limit the debug middleware uses for
// a configured server.debug_body_log_limit: DefaultDebugBodyLogLimit when it
// is zero or negative, MaxDebugBodyLogLimit when it is larger than that, and
// the value itself otherwise. Both bounds are applied silently, here and in
// the middleware; the documentation states them.
func EffectiveDebugBodyLogLimit(limit int) int {
	switch {
	case limit <= 0:
		return DefaultDebugBodyLogLimit
	case limit > MaxDebugBodyLogLimit:
		return MaxDebugBodyLogLimit
	default:
		return limit
	}
}

// ServerConfig represents the server configuration
type ServerConfig struct {
	Address string `mapstructure:"address" yaml:"address"`
	Debug   bool   `mapstructure:"debug" yaml:"debug"`
	// DebugBodyLogLimit caps, in bytes, how much of each request and response
	// body the debug middleware keeps and logs (debug mode only). Zero or
	// negative means DefaultDebugBodyLogLimit; a value above
	// MaxDebugBodyLogLimit is clamped to it (EffectiveDebugBodyLogLimit).
	DebugBodyLogLimit int        `mapstructure:"debug_body_log_limit" yaml:"debug_body_log_limit"`
	ShutdownTimeout   string     `mapstructure:"shutdown_timeout" yaml:"shutdown_timeout"`
	CORS              CORSConfig `mapstructure:"cors" yaml:"cors"`
	SSL               SSLConfig  `mapstructure:"ssl" yaml:"ssl"`
}

// CORSConfig represents the CORS configuration
type CORSConfig struct {
	AllowOrigins     []string `mapstructure:"allow_origins" yaml:"allow_origins"`
	AllowMethods     []string `mapstructure:"allow_methods" yaml:"allow_methods"`
	AllowHeaders     []string `mapstructure:"allow_headers" yaml:"allow_headers"`
	AllowCredentials bool     `mapstructure:"allow_credentials" yaml:"allow_credentials"`
}

// SSLConfig represents the SSL configuration
type SSLConfig struct {
	Enabled  bool   `mapstructure:"enabled" yaml:"enabled"`
	CertFile string `mapstructure:"cert_file" yaml:"cert_file"`
	KeyFile  string `mapstructure:"key_file" yaml:"key_file"`
}

// LoggingConfig represents the unified logging configuration
type LoggingConfig struct {
	Level   string        `mapstructure:"level" yaml:"level"`
	Format  string        `mapstructure:"format" yaml:"format"`
	Console ConsoleConfig `mapstructure:"console" yaml:"console"`
	File    FileConfig    `mapstructure:"file" yaml:"file"`
}

// ConsoleConfig represents console logging configuration
type ConsoleConfig struct {
	Enabled bool   `mapstructure:"enabled" yaml:"enabled"`
	Level   string `mapstructure:"level" yaml:"level"`
	Format  string `mapstructure:"format" yaml:"format"`
}

// FileConfig represents file logging configuration with rotation
type FileConfig struct {
	Enabled    bool   `mapstructure:"enabled" yaml:"enabled"`
	Level      string `mapstructure:"level" yaml:"level"`
	Format     string `mapstructure:"format" yaml:"format"`
	Filename   string `mapstructure:"filename" yaml:"filename"`
	MaxSize    int    `mapstructure:"maxsize" yaml:"maxsize"`       // MB
	MaxBackups int    `mapstructure:"maxbackups" yaml:"maxbackups"` // Number of backups
	MaxAge     int    `mapstructure:"maxage" yaml:"maxage"`         // Days
	Compress   bool   `mapstructure:"compress" yaml:"compress"`
}

// XRDConfig represents the XRootD configuration
type XRDConfig struct {
	Host          string         `mapstructure:"host" yaml:"host"`
	Port          uint           `mapstructure:"port" yaml:"port"`
	InitialDir    string         `mapstructure:"initial_dir" yaml:"initial_dir"`
	Namespace     string         `mapstructure:"namespace" yaml:"namespace"` // Name of this endpoint in browse URLs (/browse/<namespace>/...)
	User          string         `mapstructure:"user" yaml:"user"`
	UserGroup     string         `mapstructure:"usergroup" yaml:"usergroup"`
	EnableZTN     bool           `mapstructure:"enable_ztn" yaml:"enable_ztn"`           // Enable ZTN protocol (TLS + OAuth token authentication)
	SkipTLSVerify bool           `mapstructure:"skip_tls_verify" yaml:"skip_tls_verify"` // Skip TLS certificate verification (insecure, for development only)
	ClientCert    string         `mapstructure:"client_cert" yaml:"client_cert"`
	ClientKey     string         `mapstructure:"client_key" yaml:"client_key"`
	Download      DownloadConfig `mapstructure:"download" yaml:"download"`
	Upload        UploadConfig   `mapstructure:"upload" yaml:"upload"`
}

// UploadConfig represents file upload settings
type UploadConfig struct {
	// Enabled is the server-level kill switch for the upload feature.
	Enabled bool `mapstructure:"enabled" yaml:"enabled"`

	// MaxFileSize is the maximum size in bytes allowed for a single uploaded file.
	MaxFileSize int64 `mapstructure:"max_file_size" yaml:"max_file_size"`

	// MaxBatchSize is the maximum total size in bytes allowed for all files in a
	// single upload session (sum of declared file sizes).
	MaxBatchSize int64 `mapstructure:"max_batch_size" yaml:"max_batch_size"`

	// MaxFilesPerBatch is the maximum number of files allowed in one upload session.
	MaxFilesPerBatch int `mapstructure:"max_files_per_batch" yaml:"max_files_per_batch"`

	// MaxConcurrentPerUser is the maximum number of concurrently active upload
	// sessions per user. 0 disables the limit.
	MaxConcurrentPerUser int `mapstructure:"max_concurrent_per_user" yaml:"max_concurrent_per_user"`

	// ChunkSize is the server-preferred (and enforced maximum) size of a single
	// upload chunk in bytes.
	ChunkSize int `mapstructure:"chunk_size" yaml:"chunk_size"`

	// SessionTTL is the absolute maximum lifetime of an upload session (Go
	// duration string). Sessions not completed or aborted within this window are
	// reaped and their temporary files deleted, regardless of activity.
	SessionTTL string `mapstructure:"session_ttl" yaml:"session_ttl"`

	// IdleTTL is the maximum time an upload session may go without any committed
	// chunk before it is reaped (Go duration string). This bounds the resources
	// an opened-but-abandoned session can pin (concurrency slot, open XRootD
	// handle, temp file) to minutes rather than the full SessionTTL. 0 disables
	// idle reaping (only the absolute SessionTTL applies).
	IdleTTL string `mapstructure:"idle_ttl" yaml:"idle_ttl"`

	// TempSuffix is appended to the destination filename while the upload is in
	// progress. The temp file is atomically renamed over the destination on
	// successful completion.
	TempSuffix string `mapstructure:"temp_suffix" yaml:"temp_suffix"`

	// AllowOverwrite is a server-level switch that must be true for any
	// "overwrite" conflict resolution to be honored. When false the server
	// rejects overwrite regardless of client request.
	AllowOverwrite bool `mapstructure:"allow_overwrite" yaml:"allow_overwrite"`

	// ChecksumAlgo is the integrity algorithm the client must provide and the
	// server verifies. Currently only "sha256" is supported.
	ChecksumAlgo string `mapstructure:"checksum_algo" yaml:"checksum_algo"`
}

// DownloadConfig represents file download optimization settings
type DownloadConfig struct {
	// BufferSize is the size of the buffer used for streaming file downloads (in bytes)
	// Larger buffers reduce protocol overhead and improve throughput for large files
	// Recommended: 2MB (2097152) for multi-GB scientific data transfers over WAN
	// Trade-off: Memory usage = BufferSize × concurrent downloads
	BufferSize int `mapstructure:"buffer_size" yaml:"buffer_size"`

	// FlushInterval controls how often the response buffer is flushed to the client (in bytes)
	// Balances responsiveness with performance - smaller values provide more frequent progress updates
	FlushInterval int `mapstructure:"flush_interval" yaml:"flush_interval"`

	// MaxBatchFiles is the maximum number of files allowed in a single batch download request
	MaxBatchFiles int `mapstructure:"max_batch_files" yaml:"max_batch_files"`

	// MaxBatchSizeMB is the maximum total size (in MB) allowed for a batch download
	MaxBatchSizeMB int `mapstructure:"max_batch_size_mb" yaml:"max_batch_size_mb"`

	// BatchCompression enables gzip compression for batch tar downloads
	BatchCompression bool `mapstructure:"batch_compression" yaml:"batch_compression"`

	// MaxConcurrentPerUser is the maximum number of concurrent download streams
	// (single-file or batch) a single user may run at once. 0 disables the limit.
	MaxConcurrentPerUser int `mapstructure:"max_concurrent_per_user" yaml:"max_concurrent_per_user"`
}

// AuthConfig represents the authentication configuration
type AuthConfig struct {
	Enabled       bool       `mapstructure:"enabled" yaml:"enabled"`
	SkipAuthPaths []string   `mapstructure:"skip_auth_paths" yaml:"skip_auth_paths"`
	OIDC          OIDCConfig `mapstructure:"oidc" yaml:"oidc"`
}

// OIDCConfig represents the OIDC configuration
type OIDCConfig struct {
	Issuer       string   `mapstructure:"issuer" yaml:"issuer"`
	ClientID     string   `mapstructure:"client_id" yaml:"client_id"`
	ClientSecret string   `mapstructure:"client_secret" yaml:"client_secret"`
	DiscoveryURL string   `mapstructure:"discovery_url" yaml:"discovery_url"`
	AllowedRoles []string `mapstructure:"allowed_roles" yaml:"allowed_roles"`
	// Scopes requested in the authorization request. Configurable so a client
	// that no longer offers a scope (e.g. 'email') cannot lock users out.
	// Accepts a YAML list or a comma/space-separated string (env var).
	//
	// Resolved by ScopeString:
	//   omitted entirely  -> DefaultOIDCScopes() ("openid profile email")
	//   set but empty     -> "openid" alone, for a client that offers nothing else
	//   set to a list     -> that list, with 'openid' always added and put first
	// 'openid' can never be configured away: without it the IdP falls back to
	// plain OAuth2 and login breaks entirely.
	Scopes                []string `mapstructure:"scopes" yaml:"scopes"`
	SessionSecret         string   `mapstructure:"session_secret" yaml:"session_secret"`
	TokenRefreshBufferSec int64    `mapstructure:"token_refresh_buffer_sec" yaml:"token_refresh_buffer_sec"`
	DiscoveryDocCacheTTL  int      `mapstructure:"discovery_doc_cache_ttl" yaml:"discovery_doc_cache_ttl"` // seconds, default 3600 (1 hour)
	UserInfoCacheTTL      int      `mapstructure:"userinfo_cache_ttl" yaml:"userinfo_cache_ttl"`           // seconds, default 60
}

// requiredOIDCScope is the one scope that cannot be configured away. Without it
// the authorization request is plain OAuth2: the IdP returns no id_token (so
// RP-initiated logout has no id_token_hint) and the userinfo endpoint rejects
// the access token, so /api/auth/user fails for every user.
const requiredOIDCScope = "openid"

// DefaultOIDCScopes returns the scopes requested when auth.oidc.scopes is unset.
// 'openid' is mandatory for OIDC; 'profile' and 'email' populate the userinfo
// fields the UI shows.
func DefaultOIDCScopes() []string {
	return []string{requiredOIDCScope, "profile", "email"}
}

// ScopeString renders the configured scopes as the space-separated value the
// authorization request expects. Entries may themselves be comma- or
// space-separated (e.g. DATAHARBOR_AUTH_OIDC_SCOPES="openid profile"), and
// duplicates and empty entries are dropped.
//
// 'openid' is always requested, and always first: trimming any other scope is
// supported, trimming 'openid' would silently downgrade login to plain OAuth2,
// so it is prepended when the configured list omits it.
//
// An omitted list (len 0) falls back to DefaultOIDCScopes. A list that WAS
// provided but parses to nothing resolves to 'openid' alone - an operator whose
// IdP client offers only 'openid' must be able to say so, rather than silently
// getting the full default set back and another invalid_scope error.
func (o OIDCConfig) ScopeString() string {
	seen := make(map[string]struct{})
	scopes := make([]string, 0, len(o.Scopes)+1)

	for _, entry := range o.Scopes {
		for _, scope := range strings.FieldsFunc(entry, func(r rune) bool {
			return r == ',' || unicode.IsSpace(r)
		}) {
			if _, dup := seen[scope]; dup {
				continue
			}
			seen[scope] = struct{}{}
			scopes = append(scopes, scope)
		}
	}

	if len(scopes) == 0 {
		// No entries at all means the key was never set: use the defaults.
		// Entries that all parsed away mean it was set to nothing on purpose,
		// which resolves to the mandatory scope alone.
		if len(o.Scopes) == 0 {
			return strings.Join(DefaultOIDCScopes(), " ")
		}
		return requiredOIDCScope
	}

	// 'openid' leads the list whether or not it was configured.
	ordered := make([]string, 0, len(scopes)+1)
	ordered = append(ordered, requiredOIDCScope)
	for _, scope := range scopes {
		if scope != requiredOIDCScope {
			ordered = append(ordered, scope)
		}
	}

	return strings.Join(ordered, " ")
}

var namespacePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// DefaultNamespace is the XRootD namespace name used when none is configured.
const DefaultNamespace = "hebe"

// ValidateNamespace checks that name is usable as a browse URL path segment.
func ValidateNamespace(name string) error {
	if name == "" {
		return fmt.Errorf("xrd.namespace must not be empty")
	}
	if len(name) > 63 {
		return fmt.Errorf("xrd.namespace must be at most 63 characters")
	}
	if !namespacePattern.MatchString(name) {
		return fmt.Errorf("xrd.namespace %q is invalid: use lowercase letters, digits and '-', starting with a letter or digit", name)
	}
	return nil
}

// ValidateConfig validates critical configuration fields
func ValidateConfig(cfg *Config) error {
	// Validate server configuration
	if cfg.Server.Address == "" {
		return fmt.Errorf("server.address is required")
	}

	// Validate XRD configuration
	if cfg.XRD.Host == "" {
		return fmt.Errorf("xrd.host is required")
	}
	if err := ValidateNamespace(cfg.XRD.Namespace); err != nil {
		return err
	}
	if cfg.XRD.Port == 0 {
		return fmt.Errorf("xrd.port must be greater than 0")
	}

	// Validate upload configuration (only when enabled)
	if cfg.XRD.Upload.Enabled {
		if cfg.XRD.Upload.MaxFileSize <= 0 {
			return fmt.Errorf("xrd.upload.max_file_size must be greater than 0")
		}
		if cfg.XRD.Upload.MaxBatchSize <= 0 {
			return fmt.Errorf("xrd.upload.max_batch_size must be greater than 0")
		}
		if cfg.XRD.Upload.MaxFilesPerBatch <= 0 {
			return fmt.Errorf("xrd.upload.max_files_per_batch must be greater than 0")
		}
		if cfg.XRD.Upload.ChunkSize <= 0 {
			return fmt.Errorf("xrd.upload.chunk_size must be greater than 0")
		}
		if cfg.XRD.Upload.ChecksumAlgo != "" && cfg.XRD.Upload.ChecksumAlgo != "sha256" {
			return fmt.Errorf("xrd.upload.checksum_algo must be \"sha256\" (got %q)", cfg.XRD.Upload.ChecksumAlgo)
		}
	}

	// Validate auth configuration
	if cfg.Auth.Enabled {
		if cfg.Auth.OIDC.Issuer == "" {
			return fmt.Errorf("auth.oidc.issuer is required when auth is enabled")
		}
		if cfg.Auth.OIDC.ClientID == "" {
			return fmt.Errorf("auth.oidc.client_id is required when auth is enabled")
		}
	}

	// Validate logging configuration
	validLevels := []string{"debug", "info", "warn", "error"}
	levelValid := slices.Contains(validLevels, cfg.Logging.Level)
	if !levelValid {
		return fmt.Errorf("logging.level must be one of: %v", validLevels)
	}

	return nil
}

// LoadConfig loads the configuration from file using Viper
func LoadConfig(configFile string) (*Config, error) {
	// Initialize Viper
	v := viper.New()

	// Set environment variable support
	v.SetEnvPrefix("DATAHARBOR")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	// Set default values
	setDefaults(v)

	// If configFile is not provided, use default paths
	if configFile == "" {
		// Try to locate the config file in common locations
		locations := []string{
			"config/application.yaml",
			"application.yaml",
			"../config/application.yaml",
			"/etc/dataharbor/config/application.yaml",
		}

		for _, loc := range locations {
			if _, err := os.Stat(loc); err == nil {
				configFile = loc
				break
			}
		}

		// If still not found, use the first one
		if configFile == "" {
			configFile = locations[0]
		}
	}

	// Create config directory if it doesn't exist
	configDir := filepath.Dir(configFile)
	if _, err := os.Stat(configDir); os.IsNotExist(err) {
		if err := os.MkdirAll(configDir, 0o750); err != nil {
			return nil, fmt.Errorf("failed to create config directory: %w", err)
		}
	}

	// Set config file
	v.SetConfigFile(configFile)

	// Read config file
	if err := v.ReadInConfig(); err != nil {
		// If config file doesn't exist, create a default one
		if _, ok := err.(viper.ConfigFileNotFoundError); ok {
			if err := createDefaultConfig(configFile); err != nil {
				return nil, fmt.Errorf("failed to create default config: %w", err)
			}
			// Try to read again
			if err := v.ReadInConfig(); err != nil {
				return nil, fmt.Errorf("failed to read config after creating default: %w", err)
			}
		} else {
			return nil, fmt.Errorf("failed to read config file: %w", err)
		}
	}

	// Unmarshal config
	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	applyExplicitlyEmptyScopes(&cfg)
	cfg.Server.DebugBodyLogLimit = EffectiveDebugBodyLogLimit(cfg.Server.DebugBodyLogLimit)

	// Validate configuration
	if err := ValidateConfig(&cfg); err != nil {
		return nil, fmt.Errorf("config validation failed: %w", err)
	}

	// Set the loaded config as the global config (under configMu, like every
	// other access to it)
	SetConfig(&cfg)

	return &cfg, nil
}

// oidcScopesEnvVar is the env override for auth.oidc.scopes, spelled out because
// viper cannot report "set to the empty string" on its own.
const oidcScopesEnvVar = "DATAHARBOR_AUTH_OIDC_SCOPES"

// applyExplicitlyEmptyScopes makes an intentionally emptied scope list stick.
//
// Viper's AutomaticEnv treats an env var set to "" as unset (AllowEmptyEnv is
// off, and turning it on would change every other key too), so an operator who
// writes OIDC_SCOPES= to request only 'openid' would silently get the full
// default set back. Detect that one case here and hand ScopeString a list that
// was provided but parses to nothing, which it resolves to 'openid' alone.
func applyExplicitlyEmptyScopes(cfg *Config) {
	raw, ok := os.LookupEnv(oidcScopesEnvVar)
	if ok && strings.TrimSpace(raw) == "" {
		cfg.Auth.OIDC.Scopes = []string{""}
	}
}

// GetConfig returns the current configuration
func GetConfig() *Config {
	configOnce.Do(func() {
		configMu.Lock()
		defer configMu.Unlock()
		if config == nil {
			config = &Config{
				Env: "development",
				Server: ServerConfig{
					Address: ":8080",
				},
				Logging: LoggingConfig{
					Level:  "info",
					Format: "text",
					Console: ConsoleConfig{
						Enabled: true,
						Level:   "info",
						Format:  "text",
					},
					File: FileConfig{
						Enabled:    false,
						Level:      "info",
						Format:     "json",
						Filename:   "./log/dataharbor.log",
						MaxSize:    10,
						MaxBackups: 5,
						MaxAge:     30,
						Compress:   true,
					},
				},
				XRD: XRDConfig{
					Host:       "localhost",
					Port:       1094,
					InitialDir: "/tmp",
					Namespace:  DefaultNamespace,
					EnableZTN:  false,
					Download: DownloadConfig{
						BufferSize:    2 * 1024 * 1024, // 2MB
						FlushInterval: 4 * 1024 * 1024, // 4MB
					},
				},
				Auth: AuthConfig{
					Enabled: false,
					SkipAuthPaths: []string{
						"/health",
					},
					OIDC: OIDCConfig{
						Scopes:                DefaultOIDCScopes(),
						TokenRefreshBufferSec: 60,   // Default: refresh tokens 1 minute before expiration
						DiscoveryDocCacheTTL:  3600, // Default: cache discovery document for 1 hour
						UserInfoCacheTTL:      60,   // Default: cache user info for 60 seconds
					},
				},
				Frontend: FrontendConfig{
					URL:        "http://localhost:5173",
					AssetPaths: []string{},
					DistDir:    "dist",
				},
			}
		}
	})
	configMu.RLock()
	defer configMu.RUnlock()
	return config
}

// SetConfig sets the current configuration
func SetConfig(cfg *Config) {
	configMu.Lock()
	defer configMu.Unlock()
	config = cfg
}

// LoadViper loads configuration into Viper (deprecated - use LoadConfig instead)
// This function is kept for backward compatibility with existing code
func LoadViper(configFile string) error {
	if configFile != "" {
		viper.SetConfigFile(configFile)
		viper.SetEnvPrefix("DATAHARBOR")
		viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
		viper.AutomaticEnv()
		return viper.ReadInConfig()
	}

	// Set default values for components that still use global viper
	setDefaults(viper.GetViper())
	return nil
}

// setDefaults sets default values for Viper configuration
func setDefaults(v *viper.Viper) {
	// Server defaults
	v.SetDefault("server.address", ":8080")
	v.SetDefault("server.debug", false)
	v.SetDefault("server.debug_body_log_limit", DefaultDebugBodyLogLimit)
	v.SetDefault("server.shutdown_timeout", "30s")
	v.SetDefault("server.cors.allow_credentials", false)
	v.SetDefault("server.ssl.enabled", false)

	// Logging defaults (optimized values)
	v.SetDefault("logging.level", "info")
	v.SetDefault("logging.format", "json")
	v.SetDefault("logging.console.enabled", true)
	v.SetDefault("logging.console.level", "info")
	v.SetDefault("logging.console.format", "text")
	v.SetDefault("logging.file.enabled", false)
	v.SetDefault("logging.file.level", "info")
	v.SetDefault("logging.file.format", "json")
	v.SetDefault("logging.file.filename", "./log/dataharbor.log")
	v.SetDefault("logging.file.maxsize", 10)
	v.SetDefault("logging.file.maxbackups", 5)
	v.SetDefault("logging.file.maxage", 30)
	v.SetDefault("logging.file.compress", true)

	// XRD defaults
	v.SetDefault("xrd.host", "localhost")
	v.SetDefault("xrd.port", 1094)
	v.SetDefault("xrd.initial_dir", "/tmp")
	v.SetDefault("xrd.namespace", DefaultNamespace)
	v.SetDefault("xrd.enable_ztn", false)
	v.SetDefault("xrd.skip_tls_verify", false)               // Must be explicitly enabled; insecure, for development only
	v.SetDefault("xrd.download.buffer_size", 2*1024*1024)    // 2MB - optimal for multi-GB files over WAN
	v.SetDefault("xrd.download.flush_interval", 4*1024*1024) // 4MB - balance between responsiveness and performance
	v.SetDefault("xrd.download.max_batch_files", 100)        // Max files per batch download
	v.SetDefault("xrd.download.max_batch_size_mb", 10240)    // 10GB max total batch size
	v.SetDefault("xrd.download.batch_compression", true)     // Enable gzip compression for batch downloads
	v.SetDefault("xrd.download.max_concurrent_per_user", 2)  // Max concurrent download streams per user

	// Upload defaults
	v.SetDefault("xrd.upload.enabled", true)
	v.SetDefault("xrd.upload.max_file_size", int64(50)*1024*1024*1024)   // 50 GiB per file
	v.SetDefault("xrd.upload.max_batch_size", int64(100)*1024*1024*1024) // 100 GiB per session
	v.SetDefault("xrd.upload.max_files_per_batch", 100)
	v.SetDefault("xrd.upload.max_concurrent_per_user", 2)
	v.SetDefault("xrd.upload.chunk_size", 8*1024*1024) // 8 MiB
	v.SetDefault("xrd.upload.session_ttl", "2h")
	v.SetDefault("xrd.upload.idle_ttl", "10m")
	v.SetDefault("xrd.upload.temp_suffix", ".dh-upload")
	v.SetDefault("xrd.upload.allow_overwrite", false)
	v.SetDefault("xrd.upload.checksum_algo", "sha256")

	// Auth defaults
	v.SetDefault("auth.enabled", false)
	v.SetDefault("auth.skip_auth_paths", []string{"/health"})
	v.SetDefault("auth.oidc.scopes", DefaultOIDCScopes())
	v.SetDefault("auth.oidc.discovery_doc_cache_ttl", 3600) // 1 hour
	v.SetDefault("auth.oidc.userinfo_cache_ttl", 60)        // 60 seconds

	// Frontend defaults
	v.SetDefault("frontend.url", "http://localhost:5173")
	v.SetDefault("frontend.asset_paths", []string{})
	v.SetDefault("frontend.dist_dir", "dist")
}

// createDefaultConfig creates a default configuration file
func createDefaultConfig(configFile string) error {
	defaultConfig := &Config{
		Env: "development",
		Server: ServerConfig{
			Address:           ":8080",
			Debug:             false,
			DebugBodyLogLimit: DefaultDebugBodyLogLimit,
			ShutdownTimeout:   "30s",
			CORS: CORSConfig{
				AllowCredentials: false,
				AllowOrigins:     []string{},
				AllowMethods:     []string{},
				AllowHeaders:     []string{},
			},
			SSL: SSLConfig{
				Enabled:  false,
				CertFile: "",
				KeyFile:  "",
			},
		},
		Logging: LoggingConfig{
			Level:  "info",
			Format: "json",
			Console: ConsoleConfig{
				Enabled: true,
				Level:   "info",
				Format:  "text",
			},
			File: FileConfig{
				Enabled:    false,
				Level:      "info",
				Format:     "json",
				Filename:   "./log/dataharbor.log",
				MaxSize:    10,
				MaxBackups: 5,
				MaxAge:     30,
				Compress:   true,
			},
		},
		XRD: XRDConfig{
			Host:       "localhost",
			Port:       1094,
			InitialDir: "/tmp",
			Namespace:  DefaultNamespace,
			User:       "",
			UserGroup:  "",
			EnableZTN:  false,
			ClientCert: "",
			ClientKey:  "",
			Download: DownloadConfig{
				BufferSize:       2 * 1024 * 1024, // 2MB - optimal for multi-GB files
				FlushInterval:    4 * 1024 * 1024, // 4MB - balance responsiveness and performance
				MaxBatchFiles:    100,
				MaxBatchSizeMB:   10240, // 10GB
				BatchCompression: true,
			},
		},
		Auth: AuthConfig{
			Enabled: false,
			SkipAuthPaths: []string{
				"/health",
			},
			OIDC: OIDCConfig{
				Issuer:                "",
				ClientID:              "",
				ClientSecret:          "",
				DiscoveryURL:          "",
				AllowedRoles:          []string{},
				Scopes:                DefaultOIDCScopes(),
				SessionSecret:         "",
				TokenRefreshBufferSec: 60, // Default: refresh tokens 1 minute before expiration
			},
		},
		Frontend: FrontendConfig{
			URL:        "http://localhost:5173",
			AssetPaths: []string{},
			DistDir:    "dist",
		},
	}

	data, err := yaml.Marshal(defaultConfig)
	if err != nil {
		return fmt.Errorf("failed to marshal default config: %w", err)
	}

	err = os.WriteFile(configFile, data, 0o600)
	if err != nil {
		return fmt.Errorf("failed to write default config file: %w", err)
	}

	return nil
}
