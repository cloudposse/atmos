package tests

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	e "github.com/cloudposse/atmos/internal/exec"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	tfoutput "github.com/cloudposse/atmos/pkg/terraform/output"
)

// toFileURI builds a cross-platform file:// URI that go-getter understands.
// On Unix the absolute path already starts with "/", yielding "file:///tmp/...".
// On Windows the slashified path is "D:/...", so a leading "/" is prepended
// to produce "file:///D:/..." (RFC 8089 form that go-getter parses correctly).
func toFileURI(absPath string) string {
	p := filepath.ToSlash(absPath)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return "file://" + p
}

// buildSourceTarball packages the given source directory into a .tar.gz archive
// inside t.TempDir() and returns its absolute path.
//
// Why a tarball instead of pointing go-getter at the source directory directly:
// go-getter's FileGetter creates a SYMLINK at the destination when the source
// is a directory. Windows CI runners typically lack SeCreateSymbolicLinkPrivilege,
// so the symlink creation fails silently. Archive sources take a different code
// path — go-getter extracts the archive to the destination as real files, which
// works on every platform regardless of symlink privilege.
func buildSourceTarball(t *testing.T, srcDir string) string {
	t.Helper()

	archivePath := filepath.Join(t.TempDir(), "source.tar.gz")
	f, err := os.Create(archivePath)
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()

	gz := gzip.NewWriter(f)
	defer func() { require.NoError(t, gz.Close()) }()

	tw := tar.NewWriter(gz)
	defer func() { require.NoError(t, tw.Close()) }()

	require.NoError(t, filepath.Walk(srcDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		// Skip the root directory entry itself; write its contents directly.
		if path == srcDir {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		// tar requires forward slashes regardless of host OS.
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		src, err := os.Open(path)
		if err != nil {
			return err
		}
		defer src.Close()
		_, err = io.Copy(tw, src)
		return err
	}))

	return archivePath
}

// seedStateFile writes the hermetic pre-seeded state file for producer-from-source.
// This ensures test isolation — if a prior test (e.g. TestTerraformOutputJITWorkdirFromSource)
// deleted or replaced the workdir, the state test still has its file.
func seedStateFile(t *testing.T, cwd string) {
	t.Helper()

	const stateContent = `{
  "version": 4,
  "terraform_version": "1.13.1",
  "serial": 1,
  "lineage": "hermetic-test-producer-from-source",
  "outputs": {
    "foo": {
      "value": "foo-from-source-module",
      "type": "string"
    },
    "source": {
      "value": "hydrated-from-local-source",
      "type": "string"
    }
  },
  "resources": []
}
`
	stateDir := filepath.Join(cwd, ".workdir", "terraform", "test-producer-from-source-b2f94c7d", "terraform.tfstate.d", "test")
	require.NoError(t, os.MkdirAll(stateDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(stateDir, "terraform.tfstate"), []byte(stateContent), 0o644))
}

// TestTerraformStateJITWorkdirFromSource verifies that !terraform.state resolves
// correctly when the producer component is configured with both source.uri and
// provision.workdir.enabled: true.
//
// The state file lives in the JIT workdir (.workdir/terraform/test-producer-from-source-b2f94c7d/),
// Not in components/terraform/. The resolveLocalBackendComponentPath helper must derive the JIT path
// even though the component was hydrated from an external source URI rather than a local
// components/ directory.
//
// This is a hermetic test — no terraform/tofu binary required. The state file is
// written by seedStateFile at test start for isolation from other tests that may
// delete the workdir (e.g. TestTerraformOutputJITWorkdirFromSource).
//
// Regression test for https://github.com/cloudposse/atmos/issues/2167.
func TestTerraformStateJITWorkdirFromSource(t *testing.T) {
	t.Chdir("./fixtures/scenarios/terraform-output-jit-workdir")

	cwd, err := os.Getwd()
	require.NoError(t, err)

	// Seed the state file regardless of prior test runs that may have removed the workdir.
	seedStateFile(t, cwd)

	// Set ATMOS_SOURCE_DIR so the Go template in source.uri resolves.
	// The value does not affect !terraform.state resolution (which only needs
	// IsWorkdirEnabled + BuildPath), but an unresolvable template would cause
	// stack processing to fail before we reach the state lookup.
	srcDir := toFileURI(buildSourceTarball(t, filepath.Join(cwd, "source-modules", "mock-alt")))
	t.Setenv("ATMOS_SOURCE_DIR", srcDir)

	e.ResetStateCache()

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	require.True(t, atmosConfig.Initialized)

	// consumer-from-source-state has:
	//   vars.foo: !terraform.state producer-from-source test foo
	//
	// producer-from-source has provision.workdir.enabled: true + source.uri.
	// resolveLocalBackendComponentPath must derive the JIT workdir path
	// (.workdir/terraform/test-producer-from-source-b2f94c7d/) and find the pre-seeded
	// state file there.
	componentSection, err := e.ExecuteDescribeComponent(
		&e.ExecuteDescribeComponentParams{
			Component:            "consumer-from-source-state",
			Stack:                "test",
			ProcessTemplates:     true,
			ProcessYamlFunctions: true,
		},
	)
	require.NoError(t, err, "!terraform.state should resolve for source-provisioned JIT workdir component")
	require.NotNil(t, componentSection)

	vars, ok := componentSection["vars"].(map[string]interface{})
	require.True(t, ok, "vars should be a map")

	assert.Equal(t, "foo-from-source-module", vars["foo"],
		"vars.foo should be resolved from pre-populated JIT workdir state file for source-provisioned component")
}

// TestTerraformOutputJITWorkdirFromSource verifies that !terraform.output automatically
// provisions a JIT workdir by hydrating it from a source URI before running terraform init.
//
// The key assertion is that the workdir is created AND populated from the source URI
// (source-modules/mock-alt/), not from components/terraform/. The extra output "source"
// declared only in mock-alt's main.tf proves the hydration came from the right place.
//
// Regression test for https://github.com/cloudposse/atmos/issues/2167.
func TestTerraformOutputJITWorkdirFromSource(t *testing.T) {
	RequireTofu(t)
	t.Setenv("ATMOS_COMPONENTS_TERRAFORM_COMMAND", "tofu")

	t.Chdir("./fixtures/scenarios/terraform-output-jit-workdir")

	cwd, err := os.Getwd()
	require.NoError(t, err)

	// Package mock-alt into a tarball and point ATMOS_SOURCE_DIR at it.
	// go-getter extracts archives to the destination as real files, avoiding
	// the FileGetter symlink path that requires SeCreateSymbolicLinkPrivilege
	// on Windows.
	srcDir := toFileURI(buildSourceTarball(t, filepath.Join(cwd, "source-modules", "mock-alt")))
	t.Setenv("ATMOS_SOURCE_DIR", srcDir)

	// Reset caches for test isolation.
	tfoutput.ResetOutputsCache()
	tfoutput.ResetWorkdirProvisionCache()
	e.ResetStateCache()

	workdirPath := filepath.Join(cwd, ".workdir", "terraform", "test-producer-from-source-b2f94c7d")

	// Remove any prior workdir so we verify it is freshly created.
	require.NoError(t, os.RemoveAll(workdirPath))

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	require.True(t, atmosConfig.Initialized)

	// Describing consumer-from-source triggers !terraform.output producer-from-source test foo.
	// This should auto-provision producer-from-source's workdir from the source URI before init.
	componentSection, describeErr := e.ExecuteDescribeComponent(
		&e.ExecuteDescribeComponentParams{
			Component:            "consumer-from-source",
			Stack:                "test",
			ProcessTemplates:     true,
			ProcessYamlFunctions: true,
		},
	)

	// Primary assertion: workdir was created by source-aware auto-provision.
	_, statErr := os.Stat(workdirPath)
	require.NoError(t, statErr, "workdir should have been auto-provisioned from source URI before terraform init")

	// Secondary assertion: workdir contains main.tf hydrated from source-modules/mock-alt,
	// not from components/terraform/mock. The extra "source" output is the distinguishing marker.
	mainTF, readErr := os.ReadFile(filepath.Join(workdirPath, "main.tf"))
	require.NoError(t, readErr, "main.tf should exist in workdir after source hydration")
	assert.True(t, strings.Contains(string(mainTF), `output "source"`),
		fmt.Sprintf("workdir main.tf should contain the extra 'source' output from mock-alt, got:\n%s", string(mainTF)))

	// Tertiary: if describe succeeded, the section should be non-nil.
	if describeErr == nil {
		assert.NotNil(t, componentSection)
	}

	t.Cleanup(func() { os.RemoveAll(workdirPath) })
}
