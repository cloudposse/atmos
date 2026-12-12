package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestToolchainDownloadIdleTimeoutConfiguration(t *testing.T) {
	for _, tt := range []struct {
		name      string
		project   string
		env       string
		want      time.Duration
		wantError string
	}{
		{name: "omitted"},
		{name: "explicit 30 seconds", project: "30s", want: 30 * time.Second},
		{name: "project Go duration", project: "250ms", want: 250 * time.Millisecond},
		{name: "project fractional seconds", project: "0.25", want: 250 * time.Millisecond},
		{name: "environment Go duration", project: "2s", env: "200ms", want: 200 * time.Millisecond},
		{name: "environment ISO duration", project: "2s", env: "PT8S", want: 8 * time.Second},
		{name: "environment keyword", env: "hourly", want: time.Hour},
		{name: "environment bare seconds", env: "15", want: 15 * time.Second},
		{name: "project with days", project: "1d12h", want: 36 * time.Hour},
		{name: "zero project", project: "0", wantError: "must be positive"},
		{name: "zero environment", project: "2s", env: "0s", wantError: "must be positive"},
		{name: "negative project", project: "-1s", wantError: "duration must not be negative"},
		{name: "invalid environment", project: "2s", env: "invalid", wantError: "invalid duration"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			homedir.Reset()
			t.Cleanup(homedir.Reset)

			root := t.TempDir()
			t.Chdir(root)
			text := "base_path: .\n"
			if tt.project != "" {
				text += "toolchain:\n  download_idle_timeout: " + tt.project + "\n"
			}
			require.NoError(t, os.WriteFile(filepath.Join(root, "atmos.yaml"), []byte(text), 0o600))
			t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
			t.Setenv("ATMOS_TOOLCHAIN_DOWNLOAD_IDLE_TIMEOUT", tt.env)
			cfg, err := config.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
			if tt.wantError != "" {
				require.ErrorContains(t, err, tt.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, cfg.Toolchain.DownloadIdleTimeout)
		})
	}
}
