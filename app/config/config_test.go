package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestValidateConfig tests the validation logic
func TestValidateConfig(t *testing.T) {
	tests := []struct {
		name    string
		config  *Config
		wantErr bool
		errMsg  string
	}{
		{
			name: "valid config",
			config: &Config{
				Server: ServerConfig{
					Address: ":8080",
				},
				XRD: XRDConfig{
					Host:      "localhost",
					Port:      1094,
					Namespace: "hebe",
				},
				Logging: LoggingConfig{
					Level: "info",
				},
				Auth: AuthConfig{
					Enabled: false,
				},
			},
			wantErr: false,
		},
		{
			name: "missing server address",
			config: &Config{
				Server: ServerConfig{
					Address: "",
				},
				XRD: XRDConfig{
					Host:      "localhost",
					Port:      1094,
					Namespace: "hebe",
				},
				Logging: LoggingConfig{
					Level: "info",
				},
			},
			wantErr: true,
			errMsg:  "server.address is required",
		},
		{
			name: "missing xrd host",
			config: &Config{
				Server: ServerConfig{
					Address: ":8080",
				},
				XRD: XRDConfig{
					Host:      "",
					Port:      1094,
					Namespace: "hebe",
				},
				Logging: LoggingConfig{
					Level: "info",
				},
			},
			wantErr: true,
			errMsg:  "xrd.host is required",
		},
		{
			name: "zero xrd port",
			config: &Config{
				Server: ServerConfig{
					Address: ":8080",
				},
				XRD: XRDConfig{
					Host:      "localhost",
					Port:      0,
					Namespace: "hebe",
				},
				Logging: LoggingConfig{
					Level: "info",
				},
			},
			wantErr: true,
			errMsg:  "xrd.port must be greater than 0",
		},
		{
			name: "invalid logging level",
			config: &Config{
				Server: ServerConfig{
					Address: ":8080",
				},
				XRD: XRDConfig{
					Host:      "localhost",
					Port:      1094,
					Namespace: "hebe",
				},
				Logging: LoggingConfig{
					Level: "invalid",
				},
			},
			wantErr: true,
			errMsg:  "logging.level must be one of",
		},
		{
			name: "valid debug level",
			config: &Config{
				Server: ServerConfig{
					Address: ":8080",
				},
				XRD: XRDConfig{
					Host:      "localhost",
					Port:      1094,
					Namespace: "hebe",
				},
				Logging: LoggingConfig{
					Level: "debug",
				},
				Auth: AuthConfig{
					Enabled: false,
				},
			},
			wantErr: false,
		},
		{
			name: "auth enabled without issuer",
			config: &Config{
				Server: ServerConfig{
					Address: ":8080",
				},
				XRD: XRDConfig{
					Host:      "localhost",
					Port:      1094,
					Namespace: "hebe",
				},
				Logging: LoggingConfig{
					Level: "info",
				},
				Auth: AuthConfig{
					Enabled: true,
					OIDC: OIDCConfig{
						Issuer:   "",
						ClientID: "test",
					},
				},
			},
			wantErr: true,
			errMsg:  "auth.oidc.issuer is required when auth is enabled",
		},
		{
			name: "auth enabled without client id",
			config: &Config{
				Server: ServerConfig{
					Address: ":8080",
				},
				XRD: XRDConfig{
					Host:      "localhost",
					Port:      1094,
					Namespace: "hebe",
				},
				Logging: LoggingConfig{
					Level: "info",
				},
				Auth: AuthConfig{
					Enabled: true,
					OIDC: OIDCConfig{
						Issuer:   "https://example.com",
						ClientID: "",
					},
				},
			},
			wantErr: true,
			errMsg:  "auth.oidc.client_id is required when auth is enabled",
		},
		{
			name: "valid auth config",
			config: &Config{
				Server: ServerConfig{
					Address: ":8080",
				},
				XRD: XRDConfig{
					Host:      "localhost",
					Port:      1094,
					Namespace: "hebe",
				},
				Logging: LoggingConfig{
					Level: "info",
				},
				Auth: AuthConfig{
					Enabled: true,
					OIDC: OIDCConfig{
						Issuer:   "https://example.com",
						ClientID: "test-client",
					},
				},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateConfig(tt.config)
			if tt.wantErr {
				assert.Error(t, err)
				if tt.errMsg != "" {
					assert.Contains(t, err.Error(), tt.errMsg)
				}
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// TestGetConfig tests the singleton behavior
func TestGetConfig(t *testing.T) {
	// Reset the singleton for testing
	config = nil
	configOnce = sync.Once{}

	cfg1 := GetConfig()
	cfg2 := GetConfig()

	// Should return the same instance
	assert.Same(t, cfg1, cfg2)

	// Should have default values
	assert.Equal(t, "development", cfg1.Env)
	assert.Equal(t, ":8080", cfg1.Server.Address)
	assert.Equal(t, "localhost", cfg1.XRD.Host)
	assert.Equal(t, uint(1094), cfg1.XRD.Port)
	assert.Equal(t, "info", cfg1.Logging.Level)
	assert.False(t, cfg1.Auth.Enabled)
}

// TestSetConfig tests setting the configuration
func TestSetConfig(t *testing.T) {
	testCfg := &Config{
		Env: "test",
		Server: ServerConfig{
			Address: ":9000",
		},
	}

	SetConfig(testCfg)

	// Get the config and verify it's the one we set
	cfg := GetConfig()
	assert.Equal(t, "test", cfg.Env)
	assert.Equal(t, ":9000", cfg.Server.Address)

	// Reset for other tests
	config = nil
	configOnce = sync.Once{}
}

// TestSetDefaults tests that defaults are set correctly
func TestSetDefaults(t *testing.T) {
	v := viper.New()
	setDefaults(v)

	// Server defaults
	assert.Equal(t, ":8080", v.GetString("server.address"))
	assert.False(t, v.GetBool("server.debug"))
	assert.Equal(t, "30s", v.GetString("server.shutdown_timeout"))
	assert.Equal(t, DefaultDebugBodyLogLimit, v.GetInt("server.debug_body_log_limit"))
	assert.False(t, v.GetBool("server.cors.allow_credentials"))
	assert.False(t, v.GetBool("server.ssl.enabled"))

	// Logging defaults
	assert.Equal(t, "info", v.GetString("logging.level"))
	assert.Equal(t, "json", v.GetString("logging.format"))
	assert.True(t, v.GetBool("logging.console.enabled"))
	assert.Equal(t, "info", v.GetString("logging.console.level"))
	assert.Equal(t, "text", v.GetString("logging.console.format"))
	assert.False(t, v.GetBool("logging.file.enabled"))
	assert.Equal(t, "./log/dataharbor.log", v.GetString("logging.file.filename"))
	assert.Equal(t, 10, v.GetInt("logging.file.maxsize"))
	assert.Equal(t, 5, v.GetInt("logging.file.maxbackups"))
	assert.Equal(t, 30, v.GetInt("logging.file.maxage"))
	assert.True(t, v.GetBool("logging.file.compress"))

	// XRD defaults
	assert.Equal(t, "localhost", v.GetString("xrd.host"))
	assert.Equal(t, 1094, v.GetInt("xrd.port"))
	assert.Equal(t, "/tmp", v.GetString("xrd.initial_dir"))
	assert.False(t, v.GetBool("xrd.enable_ztn"))
	assert.Equal(t, 2*1024*1024, v.GetInt("xrd.download.buffer_size"))
	assert.Equal(t, 4*1024*1024, v.GetInt("xrd.download.flush_interval"))

	// Auth defaults
	assert.False(t, v.GetBool("auth.enabled"))
	assert.Equal(t, []string{"/health"}, v.GetStringSlice("auth.skip_auth_paths"))
	assert.Equal(t, []string{"openid", "profile", "email"}, v.GetStringSlice("auth.oidc.scopes"))

	// Frontend defaults
	assert.Equal(t, "http://localhost:5173", v.GetString("frontend.url"))
	assert.Equal(t, "dist", v.GetString("frontend.dist_dir"))
}

// TestCreateDefaultConfig tests default config creation
func TestCreateDefaultConfig(t *testing.T) {
	// Create a temporary directory for testing
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "test-config.yaml")

	err := createDefaultConfig(configFile)
	require.NoError(t, err)

	// Verify file exists
	_, err = os.Stat(configFile)
	assert.NoError(t, err)

	// Verify file is not empty
	data, err := os.ReadFile(configFile)
	require.NoError(t, err)
	assert.NotEmpty(t, data)

	// Load the created config and validate it
	cfg, err := LoadConfig(configFile)
	require.NoError(t, err)
	assert.NotNil(t, cfg)

	// Verify key fields
	assert.Equal(t, "development", cfg.Env)
	assert.Equal(t, ":8080", cfg.Server.Address)
	assert.Equal(t, "localhost", cfg.XRD.Host)
	assert.Equal(t, uint(1094), cfg.XRD.Port)
}

// TestLoadConfig_ValidFile tests loading a valid config file
func TestLoadConfig_ValidFile(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "config.yaml")

	// Create a valid config file
	configContent := `
env: production
server:
  address: :9090
  debug: true
logging:
  level: debug
xrd:
  host: xrootd.example.com
  port: 2094
  initial_dir: /data
auth:
  enabled: false
`
	err := os.WriteFile(configFile, []byte(configContent), 0o644)
	require.NoError(t, err)

	cfg, err := LoadConfig(configFile)
	require.NoError(t, err)
	assert.NotNil(t, cfg)

	assert.Equal(t, "production", cfg.Env)
	assert.Equal(t, ":9090", cfg.Server.Address)
	assert.True(t, cfg.Server.Debug)
	assert.Equal(t, "debug", cfg.Logging.Level)
	assert.Equal(t, "xrootd.example.com", cfg.XRD.Host)
	assert.Equal(t, uint(2094), cfg.XRD.Port)
	assert.Equal(t, "/data", cfg.XRD.InitialDir)
}

// TestLoadConfig_InvalidFile tests handling of invalid config files
func TestLoadConfig_InvalidFile(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "invalid.yaml")

	// Create an invalid YAML file
	configContent := `
this is not: valid: yaml: content
  - broken
`
	err := os.WriteFile(configFile, []byte(configContent), 0o644)
	require.NoError(t, err)

	_, err = LoadConfig(configFile)
	assert.Error(t, err)
}

// TestLoadConfig_MissingFile tests that missing config creates default
func TestLoadConfig_MissingFile(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "nonexistent.yaml")

	cfg, err := LoadConfig(configFile)
	// The current implementation requires the config file to exist or creates it
	// If viper can't find it, it will error (this is expected behavior)
	// This test verifies the error handling for missing files
	if err != nil {
		// This is expected - the config file doesn't exist and viper couldn't read it
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "no such file or directory")
	} else {
		// If no error, verify the config was loaded correctly
		assert.NotNil(t, cfg)
		// And file was created
		_, statErr := os.Stat(configFile)
		assert.NoError(t, statErr)
	}
}

// TestLoadConfig_ValidationFailure tests that invalid config fails validation
func TestLoadConfig_ValidationFailure(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "invalid-values.yaml")

	// Create a config with invalid values
	configContent := `
env: test
server:
  address: ""
logging:
  level: invalid_level
xrd:
  host: localhost
  port: 1094
`
	err := os.WriteFile(configFile, []byte(configContent), 0o644)
	require.NoError(t, err)

	_, err = LoadConfig(configFile)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "validation failed")
}

// TestLoadConfig_EnvironmentOverride tests environment variable override
func TestLoadConfig_EnvironmentOverride(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "config.yaml")

	// Create a basic config file
	configContent := `
env: development
server:
  address: :8080
logging:
  level: info
xrd:
  host: localhost
  port: 1094
auth:
  enabled: false
`
	err := os.WriteFile(configFile, []byte(configContent), 0o644)
	require.NoError(t, err)

	// Set environment variable
	err = os.Setenv("DATAHARBOR_SERVER_ADDRESS", ":9999")
	require.NoError(t, err)
	defer func() { _ = os.Unsetenv("DATAHARBOR_SERVER_ADDRESS") }()

	cfg, err := LoadConfig(configFile)
	require.NoError(t, err)

	// Environment variable should override file value
	assert.Equal(t, ":9999", cfg.Server.Address)
}

// TestLoadConfig_DebugBodyLogLimit checks the default and the env override of
// server.debug_body_log_limit.
func TestLoadConfig_DebugBodyLogLimit(t *testing.T) {
	configFile := filepath.Join(t.TempDir(), "config.yaml")
	configContent := `
server:
  address: :8080
logging:
  level: info
xrd:
  host: localhost
  port: 1094
`
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0o644))

	cfg, err := LoadConfig(configFile)
	require.NoError(t, err)
	assert.Equal(t, DefaultDebugBodyLogLimit, cfg.Server.DebugBodyLogLimit)

	t.Setenv("DATAHARBOR_SERVER_DEBUG_BODY_LOG_LIMIT", "512")
	cfg, err = LoadConfig(configFile)
	require.NoError(t, err)
	assert.Equal(t, 512, cfg.Server.DebugBodyLogLimit)

	// Out-of-range values from the environment are normalised at load.
	for env, want := range map[string]int{
		"0":                   DefaultDebugBodyLogLimit,
		"-5":                  DefaultDebugBodyLogLimit,
		"1048576":             MaxDebugBodyLogLimit,
		"104857600":           MaxDebugBodyLogLimit,
		"9223372036854775807": MaxDebugBodyLogLimit,
	} {
		t.Setenv("DATAHARBOR_SERVER_DEBUG_BODY_LOG_LIMIT", env)
		cfg, err = LoadConfig(configFile)
		require.NoError(t, err)
		assert.Equal(t, want, cfg.Server.DebugBodyLogLimit, "env %s", env)
	}
}

// TestLoadConfig_DebugBodyLogLimitClampedFromFile checks the clamp for a
// value set in the YAML file.
func TestLoadConfig_DebugBodyLogLimitClampedFromFile(t *testing.T) {
	configFile := filepath.Join(t.TempDir(), "config.yaml")
	configContent := `
server:
  address: :8080
  debug_body_log_limit: 104857600
logging:
  level: info
xrd:
  host: localhost
  port: 1094
`
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0o644))
	cfg, err := LoadConfig(configFile)
	require.NoError(t, err)
	assert.Equal(t, MaxDebugBodyLogLimit, cfg.Server.DebugBodyLogLimit)
}

func TestEffectiveDebugBodyLogLimit(t *testing.T) {
	assert.Equal(t, 1<<20, MaxDebugBodyLogLimit)
	for in, want := range map[int]int{
		-1:                       DefaultDebugBodyLogLimit,
		0:                        DefaultDebugBodyLogLimit,
		1:                        1,
		4096:                     4096,
		MaxDebugBodyLogLimit:     MaxDebugBodyLogLimit,
		MaxDebugBodyLogLimit + 1: MaxDebugBodyLogLimit,
		int(^uint(0) >> 1):       MaxDebugBodyLogLimit,
	} {
		assert.Equal(t, want, EffectiveDebugBodyLogLimit(in), "in %d", in)
	}
}

// TestLoadConfig_CreatesDirIfNotExists tests directory creation
func TestLoadConfig_CreatesDirIfNotExists(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "subdir", "nested", "config.yaml")

	// Directory doesn't exist initially
	_, err := os.Stat(filepath.Dir(configFile))
	assert.True(t, os.IsNotExist(err))

	// LoadConfig creates the directory structure
	_, _ = LoadConfig(configFile)

	// Verify directory was created even if config loading failed
	_, dirErr := os.Stat(filepath.Dir(configFile))
	assert.NoError(t, dirErr, "Directory should have been created")
}

// TestLoadViper tests the deprecated LoadViper function
func TestLoadViper(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "viper-test.yaml")

	configContent := `
env: test
server:
  address: :7070
`
	err := os.WriteFile(configFile, []byte(configContent), 0o644)
	require.NoError(t, err)

	err = LoadViper(configFile)
	assert.NoError(t, err)
}

// TestLoadViper_EmptyPath tests LoadViper with empty path
func TestLoadViper_EmptyPath(t *testing.T) {
	err := LoadViper("")
	assert.NoError(t, err)
}

// TestGetConfig_Concurrency tests thread-safety of GetConfig
func TestGetConfig_Concurrency(t *testing.T) {
	// Reset singleton
	config = nil
	configOnce = sync.Once{}

	// Launch multiple goroutines that call GetConfig
	const numGoroutines = 100
	configs := make([]*Config, numGoroutines)
	var wg sync.WaitGroup

	for i := range numGoroutines {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			configs[idx] = GetConfig()
		}(i)
	}

	wg.Wait()

	// All should return the same instance
	firstConfig := configs[0]
	for i := 1; i < numGoroutines; i++ {
		assert.Same(t, firstConfig, configs[i])
	}

	// Reset for other tests
	config = nil
	configOnce = sync.Once{}
}

// TestConfig_AllLoggingLevels ensures all valid logging levels work
func TestConfig_AllLoggingLevels(t *testing.T) {
	levels := []string{"debug", "info", "warn", "error"}

	for _, level := range levels {
		t.Run(level, func(t *testing.T) {
			cfg := &Config{
				Server: ServerConfig{
					Address: ":8080",
				},
				XRD: XRDConfig{
					Host:      "localhost",
					Port:      1094,
					Namespace: "hebe",
				},
				Logging: LoggingConfig{
					Level: level,
				},
				Auth: AuthConfig{
					Enabled: false,
				},
			}

			err := ValidateConfig(cfg)
			assert.NoError(t, err)
		})
	}
}

// TestLoadConfig_DefaultLocations tests config file search in default locations
func TestLoadConfig_DefaultLocations(t *testing.T) {
	// Create a config in one of the default locations
	tmpDir := t.TempDir()
	configDir := filepath.Join(tmpDir, "config")
	err := os.MkdirAll(configDir, 0o755)
	require.NoError(t, err)

	configFile := filepath.Join(configDir, "application.yaml")
	configContent := `
env: test
server:
  address: :8888
logging:
  level: debug
xrd:
  host: test.example.com
  port: 1094
auth:
  enabled: false
`
	err = os.WriteFile(configFile, []byte(configContent), 0o644)
	require.NoError(t, err)

	// Change to the temp directory so the relative path works
	origDir, _ := os.Getwd()
	defer func() { _ = os.Chdir(origDir) }()
	err = os.Chdir(tmpDir)
	require.NoError(t, err)

	// Load with empty string should search default locations
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.NotNil(t, cfg)
	assert.Equal(t, "test", cfg.Env)
}

// TestLoadConfig_UnmarshalError tests handling of unmarshal errors
func TestLoadConfig_UnmarshalError(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "bad-types.yaml")

	// Create a config with wrong types (port as string instead of int)
	configContent := `
env: test
server:
  address: :8080
logging:
  level: info
xrd:
  host: localhost
  port: "not-a-number"
auth:
  enabled: false
`
	err := os.WriteFile(configFile, []byte(configContent), 0o644)
	require.NoError(t, err)

	_, err = LoadConfig(configFile)
	assert.Error(t, err)
}

// TestCreateDefaultConfig_WriteError tests error handling when file can't be written
func TestCreateDefaultConfig_WriteError(t *testing.T) {
	// Try to create a config in a read-only directory
	if os.Getuid() == 0 {
		t.Skip("Skipping test when running as root")
	}

	tmpDir := t.TempDir()
	readOnlyDir := filepath.Join(tmpDir, "readonly")
	err := os.MkdirAll(readOnlyDir, 0o555) // Read-only directory
	require.NoError(t, err)
	defer func() { _ = os.Chmod(readOnlyDir, 0o755) }() // Cleanup

	configFile := filepath.Join(readOnlyDir, "config.yaml")
	err = createDefaultConfig(configFile)
	assert.Error(t, err)
}

// TestLoadConfig_DirectoryCreationError tests error handling when directory can't be created
func TestLoadConfig_DirectoryCreationError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("Skipping test when running as root")
	}

	tmpDir := t.TempDir()
	readOnlyDir := filepath.Join(tmpDir, "readonly")
	err := os.MkdirAll(readOnlyDir, 0o555)
	require.NoError(t, err)
	defer func() { _ = os.Chmod(readOnlyDir, 0o755) }()

	configFile := filepath.Join(readOnlyDir, "subdir", "config.yaml")
	_, err = LoadConfig(configFile)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create config directory")
}

// TestSetDefaults_UploadConfig verifies that all xrd.upload.* keys get the
// documented defaults. Regression guard for the upload feature shipped under
// GH-56 — docs/BACKEND_CONFIGURATION.md lists these values.
func TestSetDefaults_UploadConfig(t *testing.T) {
	v := viper.New()
	setDefaults(v)

	assert.True(t, v.GetBool("xrd.upload.enabled"))
	assert.Equal(t, int64(50)*1024*1024*1024, v.GetInt64("xrd.upload.max_file_size"))
	assert.Equal(t, int64(100)*1024*1024*1024, v.GetInt64("xrd.upload.max_batch_size"))
	assert.Equal(t, 100, v.GetInt("xrd.upload.max_files_per_batch"))
	assert.Equal(t, 2, v.GetInt("xrd.upload.max_concurrent_per_user"))
	assert.Equal(t, 8*1024*1024, v.GetInt("xrd.upload.chunk_size"))
	assert.Equal(t, "2h", v.GetString("xrd.upload.session_ttl"))
	assert.Equal(t, "10m", v.GetString("xrd.upload.idle_ttl"))
	assert.Equal(t, ".dh-upload", v.GetString("xrd.upload.temp_suffix"))
	assert.False(t, v.GetBool("xrd.upload.allow_overwrite"))
	assert.Equal(t, "sha256", v.GetString("xrd.upload.checksum_algo"))
}

// TestSetDefaults_DownloadConcurrency guards the per-user download concurrency
// cap default added when download rate limiting was re-enabled (GH-56).
func TestSetDefaults_DownloadConcurrency(t *testing.T) {
	v := viper.New()
	setDefaults(v)
	assert.Equal(t, 2, v.GetInt("xrd.download.max_concurrent_per_user"))
}

// TestValidateConfig_Upload exercises the upload-specific validation branches.
func TestValidateConfig_Upload(t *testing.T) {
	base := func() *Config {
		return &Config{
			Server:  ServerConfig{Address: ":8080"},
			XRD:     XRDConfig{Host: "localhost", Port: 1094, Namespace: "hebe"},
			Logging: LoggingConfig{Level: "info"},
			Auth:    AuthConfig{Enabled: false},
		}
	}

	t.Run("disabled upload bypasses validation", func(t *testing.T) {
		cfg := base()
		cfg.XRD.Upload = UploadConfig{Enabled: false, MaxFileSize: -1}
		assert.NoError(t, ValidateConfig(cfg))
	})

	t.Run("enabled requires positive MaxFileSize", func(t *testing.T) {
		cfg := base()
		cfg.XRD.Upload = UploadConfig{Enabled: true, MaxFileSize: 0, MaxBatchSize: 1, MaxFilesPerBatch: 1, ChunkSize: 1}
		err := ValidateConfig(cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "max_file_size")
	})

	t.Run("enabled requires positive MaxBatchSize", func(t *testing.T) {
		cfg := base()
		cfg.XRD.Upload = UploadConfig{Enabled: true, MaxFileSize: 1, MaxBatchSize: 0, MaxFilesPerBatch: 1, ChunkSize: 1}
		err := ValidateConfig(cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "max_batch_size")
	})

	t.Run("enabled requires positive MaxFilesPerBatch", func(t *testing.T) {
		cfg := base()
		cfg.XRD.Upload = UploadConfig{Enabled: true, MaxFileSize: 1, MaxBatchSize: 1, MaxFilesPerBatch: 0, ChunkSize: 1}
		err := ValidateConfig(cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "max_files_per_batch")
	})

	t.Run("enabled requires positive ChunkSize", func(t *testing.T) {
		cfg := base()
		cfg.XRD.Upload = UploadConfig{Enabled: true, MaxFileSize: 1, MaxBatchSize: 1, MaxFilesPerBatch: 1, ChunkSize: 0}
		err := ValidateConfig(cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "chunk_size")
	})

	t.Run("rejects unsupported checksum algorithm", func(t *testing.T) {
		cfg := base()
		cfg.XRD.Upload = UploadConfig{Enabled: true, MaxFileSize: 1, MaxBatchSize: 1, MaxFilesPerBatch: 1, ChunkSize: 1, ChecksumAlgo: "md5"}
		err := ValidateConfig(cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "checksum_algo")
	})

	t.Run("accepts sha256", func(t *testing.T) {
		cfg := base()
		cfg.XRD.Upload = UploadConfig{Enabled: true, MaxFileSize: 1, MaxBatchSize: 1, MaxFilesPerBatch: 1, ChunkSize: 1, ChecksumAlgo: "sha256"}
		assert.NoError(t, ValidateConfig(cfg))
	})
}

// TestOIDCConfig_ScopeString covers the scope string handed to the IdP. Scopes
// are configurable so a client that no longer offers one (e.g. 'email') cannot
// lock every user out of DataHarbor.
func TestOIDCConfig_ScopeString(t *testing.T) {
	tests := []struct {
		name     string
		scopes   []string
		expected string
	}{
		{
			name:     "unset falls back to the defaults",
			scopes:   nil,
			expected: "openid profile email",
		},
		{
			name:     "empty list falls back to the defaults",
			scopes:   []string{},
			expected: "openid profile email",
		},
		{
			name:     "yaml list is joined with spaces",
			scopes:   []string{"openid", "profile", "email"},
			expected: "openid profile email",
		},
		{
			name:     "client without the email scope",
			scopes:   []string{"openid", "profile"},
			expected: "openid profile",
		},
		{
			name:     "comma-separated env var value",
			scopes:   []string{"openid,profile"},
			expected: "openid profile",
		},
		{
			name:     "space-separated env var value",
			scopes:   []string{"openid profile email"},
			expected: "openid profile email",
		},
		{
			name:     "blank entries are dropped",
			scopes:   []string{"openid", "", "  ", "profile"},
			expected: "openid profile",
		},
		{
			name:     "duplicates are dropped",
			scopes:   []string{"openid", "profile", "openid"},
			expected: "openid profile",
		},
		{
			// Set, but emptied on purpose: an IdP client that offers nothing
			// but 'openid' must be able to say so. Falling back to the full
			// default set here would keep producing invalid_scope.
			name:     "only blanks resolves to openid alone",
			scopes:   []string{"", " "},
			expected: "openid",
		},
		{
			name:     "a single empty entry resolves to openid alone",
			scopes:   []string{""},
			expected: "openid",
		},
		{
			// Without 'openid' the IdP answers with plain OAuth2: no id_token
			// and a userinfo call that fails, i.e. nobody can log in.
			name:     "openid is prepended when the list omits it",
			scopes:   []string{"profile", "email"},
			expected: "openid profile email",
		},
		{
			name:     "openid is prepended to a comma-separated env var value",
			scopes:   []string{"profile,email"},
			expected: "openid profile email",
		},
		{
			name:     "openid is prepended to a single unrelated scope",
			scopes:   []string{"profile"},
			expected: "openid profile",
		},
		{
			name:     "openid is not duplicated when already present",
			scopes:   []string{"profile", "openid", "email"},
			expected: "openid profile email",
		},
		{
			name:     "openid already first keeps the configured order",
			scopes:   []string{"openid", "email", "profile"},
			expected: "openid email profile",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := OIDCConfig{Scopes: tt.scopes}
			assert.Equal(t, tt.expected, cfg.ScopeString())
		})
	}
}

// TestDefaultOIDCScopes verifies callers cannot mutate the shared defaults.
func TestDefaultOIDCScopes(t *testing.T) {
	scopes := DefaultOIDCScopes()
	assert.Equal(t, []string{"openid", "profile", "email"}, scopes)

	scopes[0] = "mutated"
	assert.Equal(t, []string{"openid", "profile", "email"}, DefaultOIDCScopes())
}

// TestLoadConfig_ScopesFromEnv verifies auth.oidc.scopes can be overridden with
// DATAHARBOR_AUTH_OIDC_SCOPES, the escape hatch for an IdP client whose scopes
// were changed.
func TestLoadConfig_ScopesFromEnv(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "config.yaml")

	configContent := `
env: development
server:
  address: :8080
logging:
  level: info
xrd:
  host: localhost
  port: 1094
auth:
  enabled: false
`
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0o644))

	t.Setenv("DATAHARBOR_AUTH_OIDC_SCOPES", "openid,profile")

	cfg, err := LoadConfig(configFile)
	require.NoError(t, err)
	assert.Equal(t, "openid profile", cfg.Auth.OIDC.ScopeString())
}

// TestLoadConfig_EmptyScopesFromEnv covers the operator whose IdP client offers
// only 'openid' and writes OIDC_SCOPES= in .env. Viper treats an empty env var
// as unset, so without applyExplicitlyEmptyScopes the full default set would be
// requested and the IdP would keep answering invalid_scope.
func TestLoadConfig_EmptyScopesFromEnv(t *testing.T) {
	configContent := `
env: development
server:
  address: :8080
logging:
  level: info
xrd:
  host: localhost
  port: 1094
auth:
  enabled: false
`

	t.Run("explicitly empty requests openid only", func(t *testing.T) {
		configFile := filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0o644))

		t.Setenv("DATAHARBOR_AUTH_OIDC_SCOPES", "")

		cfg, err := LoadConfig(configFile)
		require.NoError(t, err)
		assert.Equal(t, "openid", cfg.Auth.OIDC.ScopeString())
	})

	t.Run("unset still falls back to the defaults", func(t *testing.T) {
		if prev, ok := os.LookupEnv("DATAHARBOR_AUTH_OIDC_SCOPES"); ok {
			require.NoError(t, os.Unsetenv("DATAHARBOR_AUTH_OIDC_SCOPES"))
			t.Cleanup(func() { _ = os.Setenv("DATAHARBOR_AUTH_OIDC_SCOPES", prev) })
		}

		configFile := filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0o644))

		cfg, err := LoadConfig(configFile)
		require.NoError(t, err)
		assert.Equal(t, "openid profile email", cfg.Auth.OIDC.ScopeString())
	})
}

func TestSetDefaults_Namespace(t *testing.T) {
	v := viper.New()
	setDefaults(v)
	assert.Equal(t, "hebe", v.GetString("xrd.namespace"))
}

func TestValidateConfig_Namespace(t *testing.T) {
	cases := []struct {
		name    string
		ns      string
		wantErr bool
	}{
		{"default", "hebe", false},
		{"digits and dash", "a1-b2", false},
		{"leading digit", "1abc", false},
		{"max length", strings.Repeat("a", 63), false},
		{"empty", "", true},
		{"uppercase", "Hebe", true},
		{"slash", "a/b", true},
		{"dot", "a.b", true},
		{"leading dash", "-abc", true},
		{"too long", strings.Repeat("a", 64), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{
				Server:  ServerConfig{Address: ":8080"},
				XRD:     XRDConfig{Host: "localhost", Port: 1094, Namespace: tc.ns},
				Logging: LoggingConfig{Level: "info"},
			}
			err := ValidateConfig(cfg)
			if tc.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "xrd.namespace")
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
