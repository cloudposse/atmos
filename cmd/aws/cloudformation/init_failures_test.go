package cloudformation

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/schema"
	stackadoption "github.com/cloudposse/atmos/pkg/stack/adoption"
	y "github.com/cloudposse/atmos/pkg/yaml"
)

func TestInitAbortsBeforeRegistration(t *testing.T) {
	for _, tc := range []struct {
		name, config, expected string
	}{
		{"malformed project configuration", "components: [\n", "failed to read config"},
		{"invalid inventory glob", "stacks:\n  base_path: stacks\n  included_paths: ['[bad.yaml']\n", "pattern"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := guidedInitCommand(t)
			require.NoError(t, os.WriteFile("atmos.yaml", []byte(tc.config), 0o600))
			require.NoError(t, os.Mkdir("stacks", 0o700))
			require.NoError(t, os.WriteFile("queue.yaml", []byte("Resources: {}"), 0o600))
			var output bytes.Buffer
			cmd.SetOut(&output)
			cmd.SetErr(&output)
			cmd.SilenceUsage = true
			cmd.SetArgs([]string{"queue.yaml", "--ci", "--apply", "--name", "orders", "-s", "dev"})

			err := cmd.ExecuteContext(t.Context())
			require.ErrorContains(t, err, tc.expected)
			require.NoFileExists(t, filepath.Join("stacks", "dev.yaml"))
			require.NotContains(t, output.String(), "AWS stack:")
			data, err := os.ReadFile("atmos.yaml")
			require.NoError(t, err)
			require.Equal(t, tc.config, string(data))
		})
	}
}

func TestInitRequiresWritableLockDirectory(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: t.TempDir()}
	register := func() error {
		t.Fatal("registration started without its lock")
		return nil
	}
	for _, key := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(key, "")
	}
	require.ErrorIs(t, withInitLock(cmd, config, register), errUtils.ErrCacheDir)

	dir := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(key, dir)
	}
	cache, err := os.UserCacheDir()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(cache, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cache, "atmos"), []byte("occupied"), 0o600))
	require.ErrorIs(t, withInitLock(cmd, config, register), errUtils.ErrCreateDirectory)
}

func TestInitManifestFilesystemConflicts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	config := &schema.AtmosConfiguration{BasePathAbsolute: dir, CloudFormationDirAbsolutePath: dir, StacksBaseAbsolutePath: dir}
	config.Stacks.IncludedPaths = []string{"*.yaml"}
	source := templateSource{filepath.Join(dir, "queue.yaml"), []string{"queue"}}
	info := &schema.ConfigAndStacksInfo{Stack: "dev"}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())

	// A directory using the stack filename must survive a failed registration.
	manifest := filepath.Join(dir, "dev.yaml")
	require.NoError(t, os.Mkdir(manifest, 0o700))
	require.Error(t, registerTemplate(cmd, config, false, info, source))
	require.DirExists(t, manifest)
	m := &templateManifest{data: []byte("name: dev"), mode: 0o600}
	require.Error(t, m.persist(config, false, manifest))
	require.DirExists(t, manifest)

	// A file in a parent directory's place must survive a failed write.
	parent := filepath.Join(dir, "occupied")
	require.NoError(t, os.WriteFile(parent, []byte("original"), 0o600))
	require.Error(t, m.persist(config, false, filepath.Join(parent, "stacks", "dev.yaml")))
	data, err := os.ReadFile(parent)
	require.NoError(t, err)
	require.Equal(t, "original", string(data))

	config.BasePathAbsolute = filepath.Join(dir, "removed-project")
	require.ErrorIs(t, ensureStarter(config), fs.ErrNotExist)
	config.BasePathAbsolute = dir
	project := filepath.Join(dir, "atmos.yaml")
	require.NoError(t, os.Mkdir(project, 0o700))
	require.Error(t, ensureStarter(config))
	require.DirExists(t, project)
}

func TestRegisterTemplateRejectsInvalidComponentBase(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	config := &schema.AtmosConfiguration{CloudFormationDirAbsolutePath: "relative", StacksBaseAbsolutePath: dir}
	config.Stacks.IncludedPaths = []string{"*.yaml"}
	src := templateSource{filepath.Join(dir, "queue.yaml"), []string{"queue"}}
	err := registerTemplate(&cobra.Command{}, config, false, &schema.ConfigAndStacksInfo{Stack: "dev"}, src)
	require.ErrorContains(t, err, "relative")
	require.NoFileExists(t, filepath.Join(dir, "dev.yaml"))
}

func TestInitPreservesUneditableComponents(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, manifest string
		cause          error
	}{
		{"malformed document", "components: [", y.ErrInvalidYAMLExpression},
		{"shared component map", "defaults: &instances {}\ncomponents:\n  aws/cloudformation: *instances\n", y.ErrYAMLAnchorAltered},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := &templateManifest{data: []byte(tc.manifest)}
			require.ErrorIs(t, m.addInstances([]string{"queue"}, nil, "templates", "queue.yaml"), tc.cause)
			require.Equal(t, tc.manifest, string(m.data))
		})
	}
}

func TestInitMissingTemplatePreservesFilesystemError(t *testing.T) {
	cmd := guidedInitCommand(t)
	cmd.SetArgs([]string{"missing.yaml", "--ci"})
	err := cmd.ExecuteContext(t.Context())
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.ErrorIs(t, err, errUtils.ErrStatFile)
}

func TestInitLockUsesCanonicalStackDirectory(t *testing.T) {
	cache := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(key, cache)
	}
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("cannot create directory symlink: %v", err)
	}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	register := func() error { return nil }
	for _, dir := range []string{root, alias} {
		config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: filepath.Join(dir, "stacks")}
		require.NoError(t, withInitLock(cmd, config, register))
	}
	base, err := os.UserCacheDir()
	require.NoError(t, err)
	entries, err := os.ReadDir(filepath.Join(base, "atmos", "locks"))
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestStackAddWaitsForCloudFormationManifestWriter(t *testing.T) {
	root := t.TempDir()
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: filepath.Join(root, "stacks")}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	require.NoError(t, withInitLock(cmd, config, func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		registration := stackadoption.Registration{Project: root, Stack: "dev", Dir: root}
		err := registration.Save(ctx)
		require.ErrorIs(t, err, filelock.ErrAcquire)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		return nil
	}))
	require.NoDirExists(t, config.StacksBaseAbsolutePath)
}
