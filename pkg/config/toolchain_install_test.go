package config

import (
	"encoding/json"
	"testing"

	stjsonschema "github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	configschema "github.com/cloudposse/atmos/pkg/config/schema"
	"github.com/cloudposse/atmos/pkg/datafetcher"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinel: these tests reference the toolchain.install field.
var _ = schema.Toolchain{Install: schema.ToolchainInstallAuto}

// TestLoadConfigEditionToolchainInstall covers toolchain.install's journal entry (dated
// 2026-10-09): a brand-new key that governs behavior Atmos already had a fixed answer for
// (only explicit dependencies were installed), so a project pinned before the date keeps it.
func TestLoadConfigEditionToolchainInstall(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		env  string
		want schema.ToolchainInstall
	}{
		{name: "no pin gets the auto default", yaml: "base_path: ./\n", want: schema.ToolchainInstallAuto},
		{name: "pin on the release date gets auto", yaml: "base_path: ./\nedition: \"2026-10-09\"\n", want: schema.ToolchainInstallAuto},
		{name: "pin one day before the release date restores declared", yaml: "base_path: ./\nedition: \"2026-10-08\"\n", want: schema.ToolchainInstallDeclared},
		{name: "an old pin restores declared", yaml: "base_path: ./\nedition: \"2026-01\"\n", want: schema.ToolchainInstallDeclared},
		{name: "a year pin before the release restores declared", yaml: "base_path: ./\nedition: \"2025\"\n", want: schema.ToolchainInstallDeclared},
		{name: "a year pin that includes the release gets auto", yaml: "base_path: ./\nedition: \"2026\"\n", want: schema.ToolchainInstallAuto},
		{
			name: "explicit user value beats the pin",
			yaml: "base_path: ./\nedition: \"2026-01\"\ntoolchain:\n  install: always\n",
			want: schema.ToolchainInstallAlways,
		},
		{
			name: "environment variable beats the pin",
			yaml: "base_path: ./\nedition: \"2026-01\"\n",
			env:  "never",
			want: schema.ToolchainInstallNever,
		},
		{
			name: "environment variable beats the config file",
			yaml: "base_path: ./\ntoolchain:\n  install: always\n",
			env:  "never",
			want: schema.ToolchainInstallNever,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeEditionTestConfig(t, tt.yaml)
			t.Setenv("ATMOS_TOOLCHAIN_INSTALL", tt.env)

			atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
			require.NoError(t, err)

			assert.Equal(t, tt.want, atmosConfig.Toolchain.Install)
		})
	}
}

func TestToolchainInstallEnvVarDoesNotShadowInstallPath(t *testing.T) {
	writeEditionTestConfig(t, "base_path: ./\ntoolchain:\n  install_path: custom-tools\n")
	t.Setenv("ATMOS_TOOLCHAIN_INSTALL", "never")

	atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
	require.NoError(t, err)

	assert.Equal(t, schema.ToolchainInstallNever, atmosConfig.Toolchain.Install)
	assert.Equal(t, "custom-tools", atmosConfig.Toolchain.InstallPath)
}

func TestNormalizeConfiguredToolchainInstall(t *testing.T) {
	tests := []struct {
		name    string
		value   schema.ToolchainInstall
		want    schema.ToolchainInstall
		wantErr bool
	}{
		{name: "empty stays empty", value: "", want: ""},
		{name: "never", value: "never", want: schema.ToolchainInstallNever},
		{name: "declared", value: "declared", want: schema.ToolchainInstallDeclared},
		{name: "auto", value: "auto", want: schema.ToolchainInstallAuto},
		{name: "always", value: "always", want: schema.ToolchainInstallAlways},
		{name: "lower-cased and trimmed", value: " Always ", want: schema.ToolchainInstallAlways},
		{name: "unknown value", value: "sometimes", wantErr: true},
		{name: "boolean-looking value", value: "true", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			atmosConfig := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
			atmosConfig.Toolchain.Install = tt.value

			err := processEnvVars(atmosConfig)

			if tt.wantErr {
				require.ErrorIs(t, err, errUtils.ErrInvalidToolchainInstall)
				formatted := errUtils.Format(err, errUtils.DefaultFormatterConfig())
				assert.Contains(t, formatted, string(tt.value))
				for _, valid := range []string{"never", "declared", "auto", "always"} {
					assert.Contains(t, formatted, valid)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, atmosConfig.Toolchain.Install)
		})
	}
}

func TestInvalidToolchainInstallEnvVarFailsAtConfigLoad(t *testing.T) {
	writeEditionTestConfig(t, "base_path: ./\n")
	t.Setenv("ATMOS_TOOLCHAIN_INSTALL", "sometimes")

	atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
	require.NoError(t, err)
	require.ErrorIs(t, processEnvVars(&atmosConfig), errUtils.ErrInvalidToolchainInstall)
}

// TestInvalidToolchainInstallFailsCLIConfigLoad exercises the CLI's configuration entry point,
// so an unknown toolchain.install value from atmos.yaml or ATMOS_TOOLCHAIN_INSTALL fails before
// any command runs, and a valid value loads normally.
func TestInvalidToolchainInstallFailsCLIConfigLoad(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		env     string
		wantErr bool
	}{
		{name: "invalid value in atmos.yaml", yaml: "base_path: ./\ntoolchain:\n  install: sometimes\n", wantErr: true},
		{name: "invalid value in the environment", yaml: "base_path: ./\n", env: "sometimes", wantErr: true},
		{name: "valid value with different case loads", yaml: "base_path: ./\ntoolchain:\n  install: Never\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeEditionTestConfig(t, tt.yaml)
			t.Setenv("ATMOS_TOOLCHAIN_INSTALL", tt.env)

			atmosConfig, err := InitCliConfig(schema.ConfigAndStacksInfo{}, false)
			if tt.wantErr {
				require.ErrorIs(t, err, errUtils.ErrInvalidToolchainInstall)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, schema.ToolchainInstallNever, atmosConfig.Toolchain.Install)
		})
	}
}

func TestToolchainPreferenceAtConfigLoad(t *testing.T) {
	served, err := datafetcher.NewDataFetcher(nil).GetData(configschema.EmbeddedSource)
	require.NoError(t, err)
	compiled, err := stjsonschema.CompileString("config.json", string(served))
	require.NoError(t, err)
	validate := func(prefer any) error {
		return compiled.Validate(map[string]any{"toolchain": map[string]any{"prefer": prefer}})
	}
	for _, tt := range []struct {
		input any
		want  []string
	}{
		{[]any{"nix", "host", "atmos"}, []string{"nix", "host", "atmos"}},
		{[]any{"brew", "apt", "apk"}, []string{"brew", "apt", "apk"}},
		{"brew", []string{"brew"}},
		{"nix,host,atmos", []string{"nix", "host", "atmos"}},
		{"", []string{}},
		{"mise", nil},
		{[]any{"mise"}, nil},
		{"brew,mise", nil},
		{"brew, apt", nil},
		{"brew,", nil},
	} {
		input, err := json.Marshal(tt.input)
		require.NoError(t, err)
		t.Run(string(input), func(t *testing.T) {
			writeEditionTestConfig(t, "base_path: ./\ntoolchain:\n  prefer: "+string(input)+"\n")
			cfg, err := InitCliConfig(schema.ConfigAndStacksInfo{}, false)
			if tt.want == nil {
				require.Error(t, validate(tt.input))
				require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
				require.ErrorContains(t, err, "toolchain.prefer")
				return
			}
			require.NoError(t, validate(tt.input))
			require.NoError(t, err)
			require.Equal(t, tt.want, append([]string{}, cfg.Toolchain.Prefer...))
		})
	}
	t.Run("YAML function", func(t *testing.T) {
		const tag = "!env TEST_PREFERRED_INSTALLERS"
		t.Setenv("TEST_PREFERRED_INSTALLERS", "host,atmos")
		writeEditionTestConfig(t, "base_path: ./\ntoolchain:\n  prefer: "+tag+"\n")
		require.NoError(t, validate(tag))
		cfg, err := InitCliConfig(schema.ConfigAndStacksInfo{}, false)
		require.NoError(t, err)
		require.Equal(t, []string{"host", "atmos"}, cfg.Toolchain.Prefer)
	})
}
