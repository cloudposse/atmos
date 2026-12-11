package toolchain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain"
	"github.com/cloudposse/atmos/pkg/xdg"
)

// Provider and structure tests are in command_provider_test.go.
// Business-logic coverage (dry-run/cache-only/confirmation behavior) lives in
// pkg/toolchain/clean_test.go, which tests RunClean directly. This file only covers the
// cmd-layer flag wiring.

func TestCleanCommand_Flags(t *testing.T) {
	t.Run("has dry-run flag", func(t *testing.T) {
		flag := cleanCmd.Flags().Lookup("dry-run")
		require.NotNil(t, flag)
		assert.Equal(t, "false", flag.DefValue)
	})

	t.Run("has cache-only flag", func(t *testing.T) {
		flag := cleanCmd.Flags().Lookup("cache-only")
		require.NotNil(t, flag)
		assert.Equal(t, "false", flag.DefValue)
	})

	t.Run("has force flag", func(t *testing.T) {
		flag := cleanCmd.Flags().Lookup("force")
		require.NotNil(t, flag)
		assert.Equal(t, "false", flag.DefValue)
	})
}

func TestCleanCommand_FlagDescriptions(t *testing.T) {
	tests := []struct {
		flagName string
		contains string
	}{
		{"dry-run", "without actually removing"},
		{"cache-only", "download cache"},
		{"force", "confirmation prompt"},
	}

	for _, tt := range tests {
		t.Run(tt.flagName+" has description", func(t *testing.T) {
			flag := cleanCmd.Flags().Lookup(tt.flagName)
			require.NotNil(t, flag)
			assert.Contains(t, flag.Usage, tt.contains)
		})
	}
}

func TestCleanCommand_RunE(t *testing.T) {
	for _, tt := range []struct {
		name          string
		defaultLayout bool
		cacheOnly     bool
		legacy        bool
	}{
		{name: "default cache-only", defaultLayout: true, cacheOnly: true},
		{name: "default full", defaultLayout: true},
		{name: "separate cache-only", cacheOnly: true},
		{name: "separate full"},
		{name: "legacy cache-only", cacheOnly: true, legacy: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			t.Setenv("HOME", base)
			homedir.Reset()
			t.Cleanup(homedir.Reset)
			cacheBase := base
			if tt.legacy {
				cacheBase = filepath.Join(base, "unusable-xdg")
				require.NoError(t, os.WriteFile(cacheBase, nil, 0o600))
			}
			t.Setenv("ATMOS_XDG_CACHE_HOME", cacheBase)
			// All supported platforms must resolve the legacy temp cache under
			// the fixture before the real destructive command can run.
			for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(name, base)
			}
			require.Equal(t, filepath.Clean(base), filepath.Clean(os.TempDir()))

			cfg := &schema.AtmosConfiguration{BasePathAbsolute: base}
			if !tt.defaultLayout {
				cfg.Toolchain.InstallPath = filepath.Join(base, ".tools")
			}
			oldConfig := toolchain.GetAtmosConfig()
			toolchain.SetAtmosConfig(cfg)
			t.Cleanup(func() {
				toolchain.SetAtmosConfig(oldConfig)
				for _, name := range []string{"dry-run", "cache-only", "force"} {
					require.NoError(t, cleanCmd.Flags().Set(name, "false"))
					cleanCmd.Flags().Lookup(name).Changed = false
				}
				viper.Reset()
			})

			cache := xdg.LookupXDGCacheDir("toolchain")
			if tt.legacy {
				cache = filepath.Join(base, ".cache", "tools-cache")
			}
			tools := toolchain.GetInstallPath()
			require.True(t, strings.HasPrefix(tools, base+string(os.PathSeparator)))
			mise := xdg.LookupXDGCacheDir("mise-registries")
			archive := filepath.Join(mise, strings.Repeat("b", 64)+".tar.gz")
			temp := filepath.Join(base, "atmos-toolchain-cache", "legacy")
			other := filepath.Join(base, "atmos", "unrelated", "keep.txt")
			asset := filepath.Join(cache, "demo.zip")
			binary := filepath.Join(tools, "bin", "acme", "demo")
			profile := filepath.Join(tools, "profiles", "active")
			lock := filepath.Join(tools, "toolchain.lock.yaml")
			cacheFiles := []string{temp, asset, asset + ".url"}
			if !tt.legacy {
				cacheFiles = append(cacheFiles, archive)
			}
			for _, name := range append([]string{other, binary, profile, lock}, cacheFiles...) {
				require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o700))
				require.NoError(t, os.WriteFile(name, []byte("fixture"), 0o600))
			}
			require.NoError(t, os.WriteFile(asset+".url", []byte("https://example.test/demo.zip\n"), 0o600))
			if tt.cacheOnly {
				require.NoError(t, cleanCmd.Flags().Set("cache-only", "true"))
			}
			require.NoError(t, cleanCmd.Flags().Set("dry-run", "true"))
			require.NoError(t, cleanCmd.RunE(cleanCmd, nil))
			for _, name := range append([]string{binary, profile, lock}, cacheFiles...) {
				require.FileExists(t, name)
			}

			require.NoError(t, cleanCmd.Flags().Set("dry-run", "false"))
			require.NoError(t, cleanCmd.Flags().Set("force", "true"))
			require.NoError(t, cleanCmd.RunE(cleanCmd, nil))
			for _, name := range cacheFiles {
				require.NoFileExists(t, name)
			}
			require.FileExists(t, other)
			for _, name := range []string{binary, profile, lock} {
				if tt.cacheOnly {
					require.FileExists(t, name)
				} else {
					require.NoFileExists(t, name)
				}
			}
		})
	}
}

func TestCleanCommand_Args(t *testing.T) {
	t.Run("accepts zero arguments", func(t *testing.T) {
		err := cleanCmd.Args(cleanCmd, []string{})
		assert.NoError(t, err)
	})

	t.Run("rejects one argument", func(t *testing.T) {
		err := cleanCmd.Args(cleanCmd, []string{"unexpected"})
		assert.Error(t, err)
	})
}
