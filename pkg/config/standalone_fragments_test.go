package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinel: the tests below read these fields.
var _ = schema.AtmosConfiguration{Edition: "", CliConfigPath: "", StandaloneFragmentsLoaded: false}

const (
	// The journal date of config.standalone_fragments.
	standaloneTransitionDate = "2026-12-05"
	// The last pin that keeps the Git-root-only behavior.
	standaloneEarlierPin = "2026-12-04"
)

func writeFragment(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, ".atmos.d", name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

// standaloneHome isolates the environment, changes to a non-Git home directory and writes a
// fragment there that sets stacks.base_path.
func standaloneHome(t *testing.T, pin string) string {
	t.Helper()
	isolateCandidateEnv(t)
	t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "")
	t.Setenv("ATMOS_EDITION", pin)
	home := os.Getenv("HOME")
	t.Chdir(home)
	return writeFragment(t, home, "stacks.yaml", "stacks:\n  base_path: custom-stacks\n")
}

func TestStandaloneFragmentsJournalEntry(t *testing.T) {
	var found *edition.Entry
	for _, entry := range edition.Journal() {
		if entry.Key == standaloneFragmentsBehavior {
			found = &entry
			break
		}
	}
	require.NotNil(t, found, "config.standalone_fragments must be journaled")
	assert.Equal(t, edition.KindBehavior, found.Kind)
	assert.Equal(t, standaloneTransitionDate, found.Date)
}

func TestStandaloneFragmentsEnabled(t *testing.T) {
	tests := []struct {
		name string
		pin  string
		want bool
	}{
		{name: "unpinned uses the new behavior", pin: "", want: true},
		{name: "pin before the transition keeps the old behavior", pin: standaloneEarlierPin, want: false},
		{name: "pin on the transition date uses the new behavior", pin: standaloneTransitionDate, want: true},
		{name: "later pin uses the new behavior", pin: "2027-01-01", want: true},
		{name: "month pin rounds to the end of the month", pin: "2026-11", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := standaloneFragmentsEnabled(tt.pin)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want, standaloneFragmentsReported(tt.pin))
		})
	}
}

func TestStandaloneFragmentsEnabled_InvalidPin(t *testing.T) {
	_, err := standaloneFragmentsEnabled("not-a-date")
	require.Error(t, err)
	// Reporting has no error path; LoadConfig already rejects the pin.
	assert.True(t, standaloneFragmentsReported("not-a-date"))
}

func TestLoadConfig_StandaloneHomeFragmentsByEdition(t *testing.T) {
	tests := []struct {
		name   string
		pin    string
		loaded bool
	}{
		{name: "unpinned loads the fragment", pin: "", loaded: true},
		{name: "earlier pin ignores the fragment", pin: standaloneEarlierPin, loaded: false},
		{name: "transition-date pin loads the fragment", pin: standaloneTransitionDate, loaded: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fragment := standaloneHome(t, tt.pin)

			cfg, err := LoadConfig(&schema.ConfigAndStacksInfo{})
			require.NoError(t, err)
			assert.Equal(t, tt.pin, cfg.Edition)
			assert.Empty(t, cfg.CliConfigPath, "no base config file exists")
			assert.Equal(t, tt.loaded, cfg.StandaloneFragmentsLoaded)

			candidates := candidatePaths(projectCandidates(t))
			effective := EffectiveConfigFilesAscending(&cfg)
			effectiveUnloaded := EffectiveConfigFilesAscending(nil)
			if tt.loaded {
				assert.Equal(t, "custom-stacks", cfg.Stacks.BasePath)
				assert.Contains(t, candidates, fragment)
				assert.Contains(t, effective, fragment)
				assert.Contains(t, effectiveUnloaded, fragment)
				return
			}
			assert.NotEqual(t, "custom-stacks", cfg.Stacks.BasePath)
			assert.NotContains(t, candidates, fragment)
			assert.NotContains(t, effective, fragment)
			assert.NotContains(t, effectiveUnloaded, fragment)
		})
	}
}

func TestLoadConfig_StandaloneFragmentsInvalidPinFails(t *testing.T) {
	standaloneHome(t, "not-a-date")

	_, err := LoadConfig(&schema.ConfigAndStacksInfo{})
	require.Error(t, err)
	// Candidate discovery stays usable so `atmos doctor` can report the bad pin.
	_, err = ResolveConfigCandidates()
	require.NoError(t, err)
}

// gitSubdirFragments creates a mocked Git root with a fragment and a subdirectory with its own
// fragment, then changes to the subdirectory. Neither directory has a base config file.
func gitSubdirFragments(t *testing.T, rootFragment string) (rootFile, subFile string) {
	t.Helper()
	project := isolateCandidateEnv(t)
	t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "")
	t.Setenv("ATMOS_EDITION", "")
	t.Setenv("TEST_GIT_ROOT", project)
	sub := filepath.Join(project, "stacks", "dev")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	rootFile = writeFragment(t, project, "root.yaml", rootFragment)
	subFile = writeFragment(t, sub, "sub.yaml", "stacks:\n  base_path: sub-stacks\n")
	t.Chdir(sub)
	return rootFile, subFile
}

const rootFragmentYAML = "stacks:\n  base_path: root-stacks\ncomponents:\n  terraform:\n    base_path: root-components\n"

func TestLoadConfig_StandaloneGitSubdirFragments(t *testing.T) {
	t.Run("new behavior layers the working directory over the Git root", func(t *testing.T) {
		rootFile, subFile := gitSubdirFragments(t, rootFragmentYAML)

		cfg, err := LoadConfig(&schema.ConfigAndStacksInfo{})
		require.NoError(t, err)
		assert.Equal(t, "sub-stacks", cfg.Stacks.BasePath, "the working directory's fragment wins")
		assert.Equal(t, "root-components", cfg.Components.Terraform.BasePath, "the Git root's fragment still loads")

		effective := EffectiveConfigFilesAscending(&cfg)
		require.Contains(t, effective, rootFile)
		require.Contains(t, effective, subFile)
		assert.Less(t, indexOf(effective, rootFile), indexOf(effective, subFile), "Git root fragments have lower precedence")
		assert.Subset(t, candidatePaths(projectCandidates(t)), []string{rootFile, subFile})
	})

	t.Run("earlier pin loads only the Git root", func(t *testing.T) {
		rootFile, subFile := gitSubdirFragments(t, rootFragmentYAML)
		t.Setenv("ATMOS_EDITION", standaloneEarlierPin)

		cfg, err := LoadConfig(&schema.ConfigAndStacksInfo{})
		require.NoError(t, err)
		assert.Equal(t, "root-stacks", cfg.Stacks.BasePath)
		assert.Equal(t, "root-components", cfg.Components.Terraform.BasePath)

		effective := EffectiveConfigFilesAscending(&cfg)
		assert.Contains(t, effective, rootFile)
		assert.NotContains(t, effective, subFile)
		candidates := candidatePaths(projectCandidates(t))
		assert.Contains(t, candidates, rootFile)
		assert.NotContains(t, candidates, subFile)
	})

	t.Run("pin declared in a Git root fragment selects the old behavior", func(t *testing.T) {
		_, subFile := gitSubdirFragments(t, rootFragmentYAML+"edition: \""+standaloneEarlierPin+"\"\n")

		cfg, err := LoadConfig(&schema.ConfigAndStacksInfo{})
		require.NoError(t, err)
		assert.Equal(t, standaloneEarlierPin, cfg.Edition)
		assert.Equal(t, "root-stacks", cfg.Stacks.BasePath)
		assert.NotContains(t, EffectiveConfigFilesAscending(&cfg), subFile)
	})
}

func TestLoadConfig_StandaloneGitRootIsWorkingDirectory(t *testing.T) {
	project := isolateCandidateEnv(t)
	t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "")
	t.Setenv("ATMOS_EDITION", "")
	t.Setenv("TEST_GIT_ROOT", project)
	writeFragment(t, project, "stacks.yaml", "stacks:\n  base_path: root-stacks\n")
	t.Chdir(project)

	cfg, err := LoadConfig(&schema.ConfigAndStacksInfo{})
	require.NoError(t, err)
	assert.Equal(t, "root-stacks", cfg.Stacks.BasePath)
}

func TestLoadConfig_StandaloneExcludedWorkingDirectory(t *testing.T) {
	fragment := standaloneHome(t, "")
	t.Setenv("TEST_EXCLUDE_ATMOS_D", os.Getenv("HOME"))

	cfg, err := LoadConfig(&schema.ConfigAndStacksInfo{})
	require.NoError(t, err)
	assert.NotEqual(t, "custom-stacks", cfg.Stacks.BasePath)
	assert.NotContains(t, candidatePaths(projectCandidates(t)), fragment)
}

func TestSameDirectory(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	linked := os.Symlink(dir, link) == nil

	assert.True(t, sameDirectory(dir, dir))
	assert.False(t, sameDirectory(dir, other))
	assert.False(t, sameDirectory("", dir))
	assert.False(t, sameDirectory(dir, ""))
	assert.False(t, sameDirectory(dir, filepath.Join(dir, "missing")))
	if linked {
		assert.True(t, sameDirectory(link, dir), "a symlink to the same directory matches")
	}
}

// A pin declared in a working-directory fragment is read only after that fragment merges, so it
// cannot exclude the fragment. Reporting must follow the loader's recorded decision rather than
// the final pin, or it would hide a file that contributed configuration.
func TestLoadConfig_StandalonePinInWorkingDirectoryFragment(t *testing.T) {
	isolateCandidateEnv(t)
	t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "")
	t.Setenv("ATMOS_EDITION", "")
	home := os.Getenv("HOME")
	t.Chdir(home)
	fragment := writeFragment(t, home, "stacks.yaml",
		"edition: \""+standaloneEarlierPin+"\"\nstacks:\n  base_path: custom-stacks\n")

	cfg, err := LoadConfig(&schema.ConfigAndStacksInfo{})
	require.NoError(t, err)
	assert.Equal(t, standaloneEarlierPin, cfg.Edition, "the fragment's pin is the final pin")
	assert.Equal(t, "custom-stacks", cfg.Stacks.BasePath, "the fragment still loaded")
	assert.True(t, cfg.StandaloneFragmentsLoaded)
	assert.Contains(t, EffectiveConfigFilesAscending(&cfg), fragment)
}

func TestEffectiveConfigFilesAscending_FollowsRecordedStandaloneDecision(t *testing.T) {
	fragment := standaloneHome(t, "")

	assert.Contains(t, EffectiveConfigFilesAscending(&schema.AtmosConfiguration{StandaloneFragmentsLoaded: true}), fragment)
	assert.NotContains(t, EffectiveConfigFilesAscending(&schema.AtmosConfiguration{}), fragment,
		"a configuration that did not merge the fragments must not report them")
}
