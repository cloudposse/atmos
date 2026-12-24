package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/cache"
	"github.com/cloudposse/atmos/pkg/duration"
	"github.com/cloudposse/atmos/pkg/filesystem"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/xdg"
)

const (
	// CacheDirPermissions is the default permission for cache directory (read/write/execute for owner, read/execute for group and others).
	CacheDirPermissions = 0o755
)

// CacheConfig holds persistent application state for version checks,
// telemetry preferences, and session-level warnings.
type CacheConfig struct {
	LastChecked                int64                      `mapstructure:"last_checked" yaml:"last_checked"`
	InstallationId             string                     `mapstructure:"installation_id" yaml:"installation_id"`
	TelemetryDisclosureShown   bool                       `mapstructure:"telemetry_disclosure_shown" yaml:"telemetry_disclosure_shown"`
	BrowserSessionWarningShown bool                       `mapstructure:"browser_session_warning_shown" yaml:"browser_session_warning_shown"`
	ExperimentalWarnings       []ExperimentalWarningState `mapstructure:"experimental_warnings" yaml:"experimental_warnings,omitempty"`
}

// ExperimentalWarningState records when an experimental feature was last shown.
// A sequence of records preserves feature names literally through Viper parsing.
type ExperimentalWarningState struct {
	Feature   string `mapstructure:"feature" yaml:"feature"`
	LastShown int64  `mapstructure:"last_shown" yaml:"last_shown"`
}

// GetCacheFilePath returns the filesystem path to the Atmos cache file.
// It respects ATMOS_XDG_CACHE_HOME and XDG_CACHE_HOME environment variables for cache directory location.
// Returns an error if xdg.GetXDGCacheDir fails or if the cache directory cannot be created.
func GetCacheFilePath() (string, error) {
	cacheDir, err := xdg.GetXDGCacheDir("", CacheDirPermissions)
	if err != nil {
		return "", errors.Join(errUtils.ErrCacheDir, err)
	}

	return filepath.Join(cacheDir, "cache.yaml"), nil
}

// getCacheFileLock returns a FileLock for the cache file.
func getCacheFileLock(cacheFile string) cache.FileLock {
	return cache.NewNativeFileLock(cacheFile)
}

// LoadCache loads the cache configuration from the cache file.
// Uses platform-specific file locking to prevent concurrent read/write issues.
func LoadCache() (CacheConfig, error) {
	cacheFile, err := GetCacheFilePath()
	if err != nil {
		return CacheConfig{}, err
	}

	var cfg CacheConfig
	if _, err := os.Stat(cacheFile); os.IsNotExist(err) {
		// No file yet, return default.
		return cfg, nil
	}

	var readErr error
	read := func() error {
		v := viper.New()
		v.SetConfigFile(cacheFile)
		if err := v.ReadInConfig(); err != nil {
			// If the config file doesn't exist, return empty config (no error).
			var configNotFound viper.ConfigFileNotFoundError
			if errors.As(err, &configNotFound) {
				return nil
			}
			readErr = errors.Join(errUtils.ErrCacheRead, err)
			return nil
		}
		if err := v.Unmarshal(&cfg); err != nil {
			readErr = errors.Join(errUtils.ErrCacheUnmarshal, err)
			return nil
		}
		return nil
	}

	// Lock errors are non-critical for cache. The lock file cannot be created in a
	// read-only directory, so read the existing cache without it.
	lock := getCacheFileLock(cacheFile)
	if lockErr := lock.WithRLock(read); lockErr != nil {
		log.Trace("Failed to acquire cache lock (non-critical)", "error", lockErr, "file", cacheFile)
		_ = read()
	}

	// On Windows, cache read errors are silently ignored because corrupted
	// cache files should not block normal operation.
	if readErr != nil {
		if runtime.GOOS == "windows" {
			log.Trace("Cache read error ignored on Windows", "error", readErr, "file", cacheFile)
			return CacheConfig{}, nil
		}
		return CacheConfig{}, readErr
	}

	return cfg, nil
}

// SaveCache writes the provided cache configuration to the cache file atomically.
// The function acquires an exclusive lock to prevent concurrent writes and ensures
// data consistency across multiple processes.
//
// Parameters:
//   - cfg: The CacheConfig to save to disk.
//
// Returns an error if the cache file cannot be created or written.
// Callers can check for specific failure types using errors.Is() with the
// following sentinel errors:
//   - ErrCacheMarshal: Failed to marshal cache content to YAML
//   - ErrCacheWrite: Failed to write the cache file
func SaveCache(cfg CacheConfig) error {
	cacheFile, err := GetCacheFilePath()
	if err != nil {
		return err
	}

	lock := getCacheFileLock(cacheFile)
	// Use file locking to prevent concurrent writes.
	return lock.WithLock(func() error {
		// A caller may have loaded its snapshot before another process claimed a
		// warning. Preserve the newest timestamps when saving that older snapshot.
		mergeExperimentalWarnings(cacheFile, &cfg)
		// Prepare the config data.
		data := map[string]interface{}{
			"last_checked":                  cfg.LastChecked,
			"installation_id":               cfg.InstallationId,
			"telemetry_disclosure_shown":    cfg.TelemetryDisclosureShown,
			"browser_session_warning_shown": cfg.BrowserSessionWarningShown,
		}

		if len(cfg.ExperimentalWarnings) > 0 {
			data["experimental_warnings"] = cfg.ExperimentalWarnings
		}

		// Marshal to YAML.
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(data); err != nil {
			return errors.Join(errUtils.ErrCacheMarshal, err)
		}

		// Write atomically using filesystem package.
		fs := filesystem.NewOSFileSystem()
		if err := fs.WriteFileAtomic(cacheFile, buf.Bytes(), 0o644); err != nil {
			return errors.Join(errUtils.ErrCacheWrite, err)
		}
		return nil
	})
}

// UpdateCache atomically updates the cache file by acquiring a lock,
// loading the current configuration, applying the update function,
// and saving the result. This prevents race conditions when multiple
// processes try to update different fields simultaneously.
//
// Parameters:
//   - update: A function that modifies the provided CacheConfig in place.
//
// Returns an error if the cache file cannot be accessed, read, or written.
// Callers can check for specific failure types using errors.Is() with the
// following sentinel errors:
//   - ErrCacheRead: Failed to read the cache file
//   - ErrCacheUnmarshal: Failed to unmarshal cache content
//   - ErrCacheWrite: Failed to write the cache file
//   - ErrCacheMarshal: Failed to marshal cache content
func UpdateCache(update func(*CacheConfig)) error {
	cacheFile, err := GetCacheFilePath()
	if err != nil {
		return err
	}

	lock := getCacheFileLock(cacheFile)
	// Use file locking to prevent concurrent updates.
	return lock.WithLock(func() error {
		// Load current configuration
		var cfg CacheConfig
		if _, err := os.Stat(cacheFile); err == nil {
			v := viper.New()
			v.SetConfigFile(cacheFile)
			if err := v.ReadInConfig(); err != nil {
				return errors.Join(errUtils.ErrCacheRead, err)
			}
			if err := v.Unmarshal(&cfg); err != nil {
				return errors.Join(errUtils.ErrCacheUnmarshal, err)
			}
		}

		// Apply the update
		update(&cfg)

		// Prepare the updated configuration data.
		data := map[string]interface{}{
			"last_checked":                  cfg.LastChecked,
			"installation_id":               cfg.InstallationId,
			"telemetry_disclosure_shown":    cfg.TelemetryDisclosureShown,
			"browser_session_warning_shown": cfg.BrowserSessionWarningShown,
		}

		if len(cfg.ExperimentalWarnings) > 0 {
			data["experimental_warnings"] = cfg.ExperimentalWarnings
		}

		// Marshal to YAML.
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(data); err != nil {
			return errors.Join(errUtils.ErrCacheMarshal, err)
		}

		// Write atomically using filesystem package.
		fs := filesystem.NewOSFileSystem()
		if err := fs.WriteFileAtomic(cacheFile, buf.Bytes(), 0o644); err != nil {
			return errors.Join(errUtils.ErrCacheWrite, err)
		}
		return nil
	})
}

// shouldCheckForUpdatesAt is a helper for testing that checks if an update is due
// based on the provided timestamps and frequency.
func shouldCheckForUpdatesAt(lastChecked int64, frequency string, now int64) bool {
	interval, err := duration.Parse(frequency)
	if err != nil {
		// Log warning and default to daily if we can't parse.
		log.Warn("Unsupported check for update frequency encountered. Defaulting to daily", "frequency", frequency)
		interval = int64((24 * time.Hour).Seconds()) // daily
	}
	return now-lastChecked >= interval
}

// ShouldCheckForUpdates determines whether an update check is due based on the
// configured frequency and the time of the last check.
func ShouldCheckForUpdates(lastChecked int64, frequency string) bool {
	return shouldCheckForUpdatesAt(lastChecked, frequency, time.Now().Unix())
}
