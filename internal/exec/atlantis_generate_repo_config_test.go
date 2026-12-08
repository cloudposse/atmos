package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/tests"
)

func TestExecuteAtlantisGenerateRepoConfigWithStackNameTemplate(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/atlantis-generate-repo-config"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	// Unset ENV variables after testing
	defer func() {
		os.Unsetenv("ATMOS_BASE_PATH")
		os.Unsetenv("ATMOS_CLI_CONFIG_PATH")
	}()

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	assert.Nil(t, err)

	err = ExecuteAtlantisGenerateRepoConfig(
		&atmosConfig,
		"/dev/stdout",
		"config-1",
		"project-1",
		nil,
		nil,
	)

	assert.Nil(t, err)
}

func TestExecuteAtlantisGenerateRepoConfigAffectedOnly(t *testing.T) {
	// This test compares the checkout with itself via --repo-path. Cloning the
	// GitHub remote makes the test depend on network availability and has caused
	// intermittent CI failures despite exercising no additional Atlantis logic.
	tests.RequireGitRepository(t)

	stacksPath := "../../tests/fixtures/scenarios/atlantis-generate-repo-config"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	// Unset ENV variables after testing
	defer func() {
		os.Unsetenv("ATMOS_BASE_PATH")
		os.Unsetenv("ATMOS_CLI_CONFIG_PATH")
	}()

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	assert.Nil(t, err)

	err = ExecuteAtlantisGenerateRepoConfigAffectedOnly(
		&atmosConfig,
		"/dev/stdout",
		"config-1",
		"project-1",
		"",
		"",
		"../../",
		"",
		"",
		false,
		"",
	)

	assert.Nil(t, err)
}

func TestAtlantisAffectedProjects(t *testing.T) {
	affected := []schema.Affected{
		{ComponentType: "terraform", Component: "app", Stack: "dev"},
		{ComponentType: "terraform", Component: "db", Stack: "prod"},
		{ComponentType: "helmfile", Component: "app", Stack: "prod"},
	}
	assert.Equal(t, map[[2]string]bool{{"dev", "app"}: true, {"prod", "db"}: true}, atlantisAffectedProjects(affected))
}

func TestAtlantisAffectedComparisonRejectsConflictingTargets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "atlantis.yaml")
	err := ExecuteAtlantisGenerateRepoConfigAffectedOnly(
		&schema.AtmosConfiguration{}, path, "", "", "refs/heads/main", "", ".", "", "", false, "",
	)
	require.ErrorIs(t, err, errUtils.ErrAtlantisInvalidFlags)
	require.ErrorContains(t, err, "--repo-path")
	require.NoFileExists(t, path)
}

func TestAtlantisOptionsRejectIncompleteSelectorRegistration(t *testing.T) {
	// A caller with a missing or wrongly typed selector flag must fail before
	// generating an unrestricted repository configuration.
	fields := []string{"config-template", "project-template", "stacks", "components", "tags", "labels"}
	for _, name := range fields {
		t.Run(name, func(t *testing.T) {
			flags := pflag.NewFlagSet("repo-config", pflag.ContinueOnError)
			for _, field := range fields {
				if field == name {
					continue
				}
				switch field {
				case "tags":
					flags.StringSlice(field, nil, "")
				case "labels":
					flags.StringArray(field, nil, "")
				default:
					flags.String(field, "", "")
				}
			}
			opts, err := atlantisOptionsFromFlags(flags)
			require.ErrorContains(t, err, name)
			require.Nil(t, opts)
		})
	}
}
