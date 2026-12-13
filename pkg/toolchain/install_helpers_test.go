package toolchain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/installer"
	"github.com/cloudposse/atmos/pkg/toolchain/lockfile"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/toolchain/registry/aqua"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSpinnerControl_StartStop tests the spinner control start/stop methods.
func TestSpinnerControl_StartStop(t *testing.T) {
	// Test with showingSpinner = false - should not panic.
	sc := &spinnerControl{
		showingSpinner: false,
		program:        nil,
	}

	assert.NotPanics(t, func() {
		sc.start("test message")
	})

	assert.NotPanics(t, func() {
		sc.stop()
	})
}

// TestSpinnerControl_Restart tests the spinner control restart method.
func TestSpinnerControl_Restart(t *testing.T) {
	// Test with showingSpinner = false - should not panic.
	sc := &spinnerControl{
		showingSpinner: false,
		program:        nil,
	}

	assert.NotPanics(t, func() {
		sc.restart("new message")
	})
}

// TestResolveLatestVersionWithSpinner tests the resolveLatestVersionWithSpinner function.
func TestResolveLatestVersionWithSpinner(t *testing.T) {
	// Test with non-latest version - should return the version as-is.
	spinner := &spinnerControl{
		showingSpinner: false,
	}

	tests := []struct {
		name     string
		owner    string
		repo     string
		version  string
		isLatest bool
		wantErr  bool
	}{
		{
			name:     "specific version not latest",
			owner:    "hashicorp",
			repo:     "terraform",
			version:  "1.11.4",
			isLatest: false,
			wantErr:  false,
		},
		{
			name:     "version with isLatest false",
			owner:    "hashicorp",
			repo:     "terraform",
			version:  "latest",
			isLatest: false,
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tool := toolInfo{owner: tt.owner, repo: tt.repo, version: tt.version}
			_, err := resolveLatestVersionWithSpinner(nil, &tool, tt.isLatest, spinner)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				// Non-latest versions should return as-is.
				if !tt.isLatest || tt.version != "latest" {
					assert.Equal(t, tt.version, tool.version)
				}
			}
		})
	}
}

// TestHandleInstallSuccess tests the handleInstallSuccess function.
func TestHandleInstallSuccess(t *testing.T) {
	tempDir := t.TempDir()
	binDir := filepath.Join(tempDir, ".atmos", "tools", "bin")

	// Create an installer using factory function.
	installer := NewInstallerWithBinDir(binDir)

	tests := []struct {
		name   string
		result installResult
	}{
		{
			name: "success with show message false",
			result: installResult{
				owner:                  "hashicorp",
				repo:                   "terraform",
				version:                "1.11.4",
				binaryPath:             filepath.Join(tempDir, ".atmos", "tools", "bin", "hashicorp", "terraform", "1.11.4", "terraform"),
				isLatest:               false,
				showMessage:            false,
				showHint:               false,
				skipToolVersionsUpdate: true,
			},
		},
		{
			name: "success with show message true and skip tool versions",
			result: installResult{
				owner:                  "hashicorp",
				repo:                   "terraform",
				version:                "1.11.4",
				binaryPath:             filepath.Join(tempDir, ".atmos", "tools", "bin", "hashicorp", "terraform", "1.11.4", "terraform"),
				isLatest:               false,
				showMessage:            true,
				showHint:               false,
				skipToolVersionsUpdate: true,
			},
		},
		{
			name: "success with show hint true",
			result: installResult{
				owner:                  "hashicorp",
				repo:                   "terraform",
				version:                "1.11.4",
				binaryPath:             filepath.Join(tempDir, ".atmos", "tools", "bin", "hashicorp", "terraform", "1.11.4", "terraform"),
				isLatest:               false,
				showMessage:            true,
				showHint:               true,
				skipToolVersionsUpdate: true,
			},
		},
		{
			name: "success with is latest true",
			result: installResult{
				owner:                  "hashicorp",
				repo:                   "terraform",
				version:                "1.11.4",
				binaryPath:             filepath.Join(tempDir, ".atmos", "tools", "bin", "hashicorp", "terraform", "1.11.4", "terraform"),
				isLatest:               true,
				showMessage:            false,
				showHint:               false,
				skipToolVersionsUpdate: true,
			},
		},
		{
			name: "success with all flags true",
			result: installResult{
				owner:                  "hashicorp",
				repo:                   "terraform",
				version:                "1.11.4",
				binaryPath:             filepath.Join(tempDir, ".atmos", "tools", "bin", "hashicorp", "terraform", "1.11.4", "terraform"),
				isLatest:               true,
				showMessage:            true,
				showHint:               true,
				skipToolVersionsUpdate: true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// handleInstallSuccess should not panic with various input combinations.
			assert.NotPanics(t, func() {
				handleInstallSuccess(t.Context(), tt.result, installer)
			})
		})
	}
}

// TestInstallResult_Fields tests that installResult struct fields work correctly.
func TestInstallResult_Fields(t *testing.T) {
	result := installResult{
		owner:                  "hashicorp",
		repo:                   "terraform",
		version:                "1.11.4",
		binaryPath:             "/path/to/terraform",
		isLatest:               true,
		showMessage:            true,
		showHint:               true,
		skipToolVersionsUpdate: true,
	}

	assert.Equal(t, "hashicorp", result.owner)
	assert.Equal(t, "terraform", result.repo)
	assert.Equal(t, "1.11.4", result.version)
	assert.Equal(t, "/path/to/terraform", result.binaryPath)
	assert.True(t, result.isLatest)
	assert.True(t, result.showMessage)
	assert.True(t, result.showHint)
	assert.True(t, result.skipToolVersionsUpdate)
}

// TestSpinnerControl_Fields tests that spinnerControl struct fields work correctly.
func TestSpinnerControl_Fields(t *testing.T) {
	sc := &spinnerControl{
		showingSpinner: true,
		program:        nil,
	}

	assert.True(t, sc.showingSpinner)
	assert.Nil(t, sc.program)
}

// TestGetPlatformPathHint tests that getPlatformPathHint returns the correct hint for the current platform.
func TestGetPlatformPathHint(t *testing.T) {
	hint := getPlatformPathHint()

	// Verify the hint is not empty.
	assert.NotEmpty(t, hint)

	// Verify the hint contains expected content based on platform.
	if runtime.GOOS == "windows" {
		assert.True(t, strings.Contains(hint, "Invoke-Expression"),
			"Windows hint should contain 'Invoke-Expression'")
		assert.True(t, strings.Contains(hint, "--format powershell"),
			"Windows hint should contain '--format powershell'")
	} else {
		assert.True(t, strings.Contains(hint, "eval"),
			"Unix hint should contain 'eval'")
		assert.True(t, strings.Contains(hint, "$("),
			"Unix hint should contain '$('")
	}

	// All platforms should include the atmos toolchain env command.
	assert.True(t, strings.Contains(hint, "atmos"),
		"Hint should contain 'atmos'")
	assert.True(t, strings.Contains(hint, "toolchain env"),
		"Hint should contain 'toolchain env'")
	assert.True(t, strings.Contains(hint, "PATH"),
		"Hint should contain 'PATH'")
}

func TestMiseConfigScopedAutomaticBatch(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tool.toml"), []byte(`backends=[{full="aqua:older/tool",max_version="2.0.0"},"aqua:newer/tool"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: t.TempDir(), VersionsFile: filepath.Join(dir, ".tool-versions"), Registries: []schema.ToolchainRegistry{{Name: "local", Type: "mise", Source: dir}}}}
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("mise:tool system 1.9.0 2.0.0\n"), 0o600))
	inst := NewInstallerForConfig(cfg)
	for _, x := range []struct{ o, v string }{{"older", "1.9.0"}, {"newer", "2.0.0"}} {
		dest := inst.GetBinaryPath(x.o, "tool", x.v, "tool")
		require.NoError(t, os.MkdirAll(filepath.Dir(dest), 0o700))
		require.NoError(t, os.WriteFile(dest, []byte("fixture"), 0o700))
	}
	require.NoError(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:tool@1.9.0", "mise:tool@2.0.0"}, false))
	require.NoError(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:tool", "missing@system", "mise:tool@1.9.0"}, false))
	require.Error(t, RunAutomaticInstallBatchForConfig(cfg, []string{"missing@system", "mise:missing@1.9.0"}, false))
	prev := GetAtmosConfig()
	SetAtmosConfig(cfg)
	t.Cleanup(func() { SetAtmosConfig(prev) })
	manifest, err := LoadToolVersions(cfg.Toolchain.VersionsFile)
	require.NoError(t, err)
	checks, err := buildToolListChecked(inst, manifest)
	require.NoError(t, err)
	require.Equal(t, []toolInfo{{name: "mise:tool", owner: "older", repo: "tool", version: "1.9.0"}, {name: "mise:tool", owner: "newer", repo: "tool", version: "2.0.0"}}, checks)
	out := captureDataOutput(t)
	require.NoError(t, RunListWithOptions("json", false, false))
	var listing ListToolsOutput
	require.NoError(t, json.Unmarshal(out.Bytes(), &listing))
	require.Len(t, listing.Tools, 3)
	for _, row := range listing.Tools {
		switch row.Version {
		case "system":
			require.True(t, row.Default)
		case "1.9.0":
			require.Equal(t, "older/tool", row.Registry)
			require.True(t, row.Installed)
			require.False(t, row.Default)
		case "2.0.0":
			require.Equal(t, "newer/tool", row.Registry)
			require.True(t, row.Installed)
			require.False(t, row.Default)
		}
	}
	out.Reset()
	require.NoError(t, RunListWithOptions("json", true, false))
	require.Contains(t, out.String(), "older/tool")
	require.Contains(t, out.String(), "newer/tool")
	handled, err := RunPackageRequests(t.Context(), nil, PackageOptions{Action: "install", MaxConcurrency: 2})
	require.True(t, handled)
	require.NoError(t, err)
	require.NoError(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:tool@1.9.0"}, false))
	require.Error(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:missing@1.9.0"}, false))
	require.Error(t, RunAutomaticInstallBatchForConfig(cfg, []string{"tool@"}, false))
	cfg.Toolchain.FrozenLockFile = true
	require.Error(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:tool@1.9.0"}, false))
}

func TestLockMiseLatestRebindsArtifact(t *testing.T) {
	setupTestIO(t)
	root := t.TempDir()
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("ATMOS_TOOLCHAIN_AQUA_REGISTRY_URL", server.URL)
	t.Setenv("ATMOS_TOOLCHAIN_GITHUB_API_URL", server.URL)
	// The bound catalog uses tags, while a direct public Aqua lookup sees releases.
	registry.RegisterDefaultRegistry(func() registry.ToolRegistry {
		return aqua.NewAquaRegistry(aqua.WithRegistryBaseURL(server.URL + "/catalog"))
	})
	t.Cleanup(func() { registry.RegisterDefaultRegistry(NewAquaRegistry) })
	for _, owner := range []string{"newer", "older"} {
		mux.HandleFunc("/catalog/pkgs/"+owner+"/tool/registry.yaml", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, "packages:\n  - type: http\n    repo_owner: %s\n    repo_name: tool\n    version_source: github_tag\n    url: %s/%s-asset\n    format: raw\n", owner, server.URL, owner)
		})
	}
	mux.HandleFunc("/repos/newer/tool/releases", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `[{"tag_name":"3.0.0"}]`) })
	mux.HandleFunc("/repos/newer/tool/tags", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `[{"name":"1.9.0"}]`) })
	mux.HandleFunc("/pkgs/newer/tool/registry.yaml", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "packages:\n  - type: github_release\n    repo_owner: newer\n    repo_name: tool\n")
	})
	upstream, err := NewAquaRegistry().GetLatestVersion("newer", "tool")
	require.NoError(t, err)
	require.Equal(t, "3.0.0", upstream)
	assetPath := "/older-asset"
	if runtime.GOOS == "windows" {
		assetPath += ".exe"
	}
	mux.HandleFunc(assetPath, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "verified artifact") })
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.toml"), []byte(`backends=[{full="aqua:older/tool",max_version="2.0.0"},"aqua:newer/tool"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: root, VersionsFile: filepath.Join(root, ".tool-versions"), Registries: []schema.ToolchainRegistry{{Name: "catalog", Type: "mise", Source: root}}}}
	prev := GetAtmosConfig()
	SetAtmosConfig(cfg)
	t.Cleanup(func() { SetAtmosConfig(prev) })
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("mise:tool latest\n"), 0o600))
	require.NoError(t, RunLock([]string{"mise:tool"}, LockOptions{MaxConcurrency: 1}))
	f, err := lockfile.Load(filepath.Join(root, "toolchain.lock.yaml"))
	require.NoError(t, err)
	require.NotContains(t, f.Tools, "newer/tool")
	require.Contains(t, f.Tools, "older/tool")
	entry := f.Tools["older/tool"].Versions["1.9.0"].Platforms[runtime.GOOS+"_"+runtime.GOARCH]
	require.NotEmpty(t, entry.Checksum)
	require.Equal(t, server.URL+assetPath, entry.URL)
	pinned := lockOneTool(toolInfo{name: "mise:tool", owner: "newer", repo: "tool", version: "1.9.0"})
	require.Equal(t, lockResultLocked, pinned.result)
	require.Equal(t, "older/tool@1.9.0 locked", pinned.message)

	// The selected "latest" repository reported a version provided by a different repository.
	require.NoError(t, RunAutomaticInstall("mise:tool@latest"))
	installed, err := findBinaryPath("mise:tool@latest")
	require.NoError(t, err)
	require.Equal(t, NewInstaller().GetBinaryPath("older", "tool", "1.9.0", ""), installed)
	// Even if a different selector updates the repository-wide latest pointer, this
	// selector keeps the concrete artifact that its own latest installation recorded.
	require.NoError(t, NewInstaller().CreateLatestFile("older", "tool", "9.0.0"))
	cfg.Toolchain.Install = schema.ToolchainInstallNever
	path, err := ensureToolInstalled(nil, "mise:tool")
	require.NoError(t, err)
	require.Equal(t, installed, path)
	cfg.Toolchain.Install = ""
	cfg.Toolchain.FrozenLockFile = true
	_, err = findBinaryPath("mise:tool@latest")
	require.ErrorContains(t, err, "latest is not an exact version")
	cfg.Toolchain.FrozenLockFile = false

	// A mirror that cannot answer latest must keep its diagnostic, even though upstream has a release.
	cfg.Toolchain.Registries = append(cfg.Toolchain.Registries, schema.ToolchainRegistry{Name: "mirror", Type: "aqua", Source: server.URL + "/mirror.yaml"})
	outcome := lockOneTool(toolInfo{name: "mise:tool", owner: "newer", repo: "tool", version: "latest"})
	require.Equal(t, lockResultFailed, outcome.result)
	require.Contains(t, outcome.message, "version queries")
}

func TestPathVersionInstallAndDeclarations(t *testing.T) {
	setupTestIO(t)
	root := t.TempDir()
	t.Setenv("PATH", root)
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	t.Setenv("ATMOS_XDG_DATA_HOME", root)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{
		InstallPath: filepath.Join(root, "install"), VersionsFile: filepath.Join(root, ".tool-versions"),
		LockFile: filepath.Join(root, "toolchain.lock.yaml"), Aliases: map[string]string{"host-alias": "system:jq"},
		Registries: []schema.ToolchainRegistry{{Name: "fixture", Type: "aqua", Source: server.URL + "/registry.yaml"}},
	}}
	prev := GetAtmosConfig()
	SetAtmosConfig(cfg)
	t.Cleanup(func() { SetAtmosConfig(prev) })
	writeManifest := func(contents string) {
		t.Helper()
		require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte(contents), 0o600))
	}
	requireManifest := func(contents string) {
		t.Helper()
		b, err := os.ReadFile(cfg.Toolchain.VersionsFile)
		require.NoError(t, err)
		require.Equal(t, contents, string(b))
	}
	run := func(action string, args ...string) {
		t.Helper()
		handled, err := RunPackageRequests(t.Context(), args, PackageOptions{Action: action, AsDefault: true})
		require.True(t, handled)
		require.NoError(t, err)
	}
	const before = "# keep project comments during preview and frozen installs\nabsent 1.0\n"
	writeManifest(before)
	run("preview", "absent@system")
	requireManifest(before)
	cfg.Toolchain.FrozenLockFile = true
	run("install", "absent@system")
	require.NoError(t, RunInstall("absent@system", true, true, false, false))
	requireManifest(before)
	cfg.Toolchain.FrozenLockFile = false
	run("install", "absent@system")
	v, err := LoadToolVersions(cfg.Toolchain.VersionsFile)
	require.NoError(t, err)
	require.Equal(t, "system", v.Tools["absent"][0])

	const declared = "# keep during implicit and automatic installs\nabsent system\n"
	writeManifest(declared)
	run("install", "absent")
	run("install")
	require.NoError(t, RunInstall("absent", false, false, false, false))
	require.NoError(t, RunAutomaticInstall("absent@system"))
	require.NoError(t, RunAutomaticInstallBatchForConfig(cfg, []string{"absent", "absent@system"}, true))
	require.NoError(t, RunInstall("", false, false, false, false))
	require.NoError(t, RunInstallFromToolVersions(false, false, 1))
	require.NoError(t, InstallSingleTool("org", "fixture", "system", InstallOptions{SkipToolVersionsUpdate: true}))
	require.NoError(t, RunUpdate([]string{"absent"}, UpdateOptions{MaxConcurrency: 1}))
	require.Equal(t, updateResultSkipped, updateOneTool("absent", UpdateOptions{}).result)
	requireManifest(declared)

	require.NoError(t, AddToolVersion("org/fixture", "system", false))
	require.NoError(t, SetToolVersion("local-command", "system", 0))
	require.NoError(t, RunInstall("new-command@system", true, false, false, false))
	require.NoError(t, RunInstallBatchWithOptions([]string{"other-command@system", "last-command@system"}, BatchInstallOptions{}))
	v, err = LoadToolVersions(cfg.Toolchain.VersionsFile)
	require.NoError(t, err)
	for _, key := range []string{"org/fixture", "local-command", "new-command", "other-command"} {
		require.Equal(t, []string{"system"}, v.Tools[key])
	}
	for _, key := range []string{"system:jq", "host-alias"} {
		require.ErrorIs(t, AddToolVersion(key, "system", true), ErrInvalidToolSpec)
		require.ErrorIs(t, SetToolVersion(key, "system", 0), ErrInvalidToolSpec)
		require.ErrorIs(t, RunAutomaticInstallBatchForConfig(cfg, []string{key + "@system"}, false), ErrInvalidToolSpec)
		_, err = RunPackageRequests(t.Context(), []string{key + "@system"}, PackageOptions{Action: "install"})
		require.ErrorIs(t, err, ErrInvalidToolSpec)
	}
	_, err = RunPackageRequests(t.Context(), []string{"absent@system"}, PackageOptions{OnlyPackages: true, Action: "status"})
	require.ErrorIs(t, err, ErrInvalidToolSpec)
	writeManifest("host-alias system\n")
	require.Equal(t, updateResultFailed, updateOneTool("host-alias", UpdateOptions{}).result)
	require.ErrorIs(t, RunInstall("host-alias@system", true, false, false, false), ErrInvalidToolSpec)
	require.ErrorIs(t, RunInstallFromToolVersions(false, false, 1), ErrInvalidToolSpec)
	writeManifest("")
	require.NoError(t, RunInstallFromToolVersions(false, false, 1))
	require.NoError(t, RunInstall("", false, false, false, false))
	// An invalid destination must surface from both single and batched explicit writes.
	cfg.Toolchain.VersionsFile = filepath.Join(cfg.Toolchain.VersionsFile, "unwritable")
	require.Error(t, RunInstall("absent@system", true, false, false, false))
	require.Error(t, RunInstallBatchWithOptions([]string{"absent@system", "another@system"}, BatchInstallOptions{}))
	require.NoFileExists(t, cfg.Toolchain.LockFile)
	require.NoDirExists(t, filepath.Join(cfg.Toolchain.InstallPath, "bin"))
	require.Zero(t, requests.Load())
}

func TestMiseAquaSubpackagesHaveIndependentArtifacts(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: root, VersionsFile: filepath.Join(root, ".tool-versions"), UseLockFile: true, Registries: []schema.ToolchainRegistry{{Name: "fixture", Type: "mise", Source: root}}}}
	registry.RegisterDefaultRegistry(func() registry.ToolRegistry {
		return aqua.NewAquaRegistry(aqua.WithRegistryBaseURL(server.URL), aqua.WithGitHubBaseURL(server.URL))
	})
	t.Cleanup(func() { registry.RegisterDefaultRegistry(NewAquaRegistry) })
	for _, name := range []string{"kubectl", "kubeadm"} {
		id := "kubernetes/kubernetes/" + name
		require.NoError(t, os.WriteFile(filepath.Join(root, name+".toml"), []byte(fmt.Sprintf("backends=[%q]", "aqua:"+id)), 0o600))
		mux.HandleFunc("/pkgs/"+id+"/registry.yaml", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, "packages:\n  - type: http\n    name: %s\n    repo_owner: kubernetes\n    repo_name: kubernetes\n    url: %s/asset/{{.RepoName}}/%s\n    format: raw\n", id, server.URL, name)
		})
		mux.HandleFunc("/asset/kubernetes/"+installer.EnsureWindowsExeExtension(name), func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, name+" artifact") })
	}
	mux.HandleFunc("/repos/kubernetes/kubernetes/releases", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `[{"tag_name":"v1.31.3"}]`) })
	inst := NewInstallerForConfig(cfg)
	legacy := filepath.Join(inst.GetBinDir(), "1.31.3", "kubectl")
	require.NoError(t, os.MkdirAll(filepath.Dir(legacy), 0o700))
	require.NoError(t, os.WriteFile(legacy, []byte("unrelated legacy executable"), 0o700))
	_, err := inst.FindBinaryPath("kubernetes", "kubernetes/kubectl", "1.31.3", "kubectl")
	require.ErrorIs(t, err, ErrToolNotFound)
	require.NoError(t, os.RemoveAll(filepath.Dir(legacy)))
	for _, name := range []string{"kubectl", "kubeadm"} {
		bound, owner, repo, err := inst.BindToolSpec("mise:fixture/"+name, "1.31.3")
		require.NoError(t, err)
		require.Equal(t, "kubernetes", owner)
		require.Equal(t, "kubernetes/"+name, repo)
		_, _, _, version, err := bound.LatestTool(owner, repo)
		require.NoError(t, err)
		require.Equal(t, "v1.31.3", version)
		path, err := bound.Install(owner, repo, "1.31.3")
		require.NoError(t, err)
		artifact, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, name+" artifact", string(artifact))
	}
	lock, err := lockfile.Load(filepath.Join(root, "toolchain.lock.yaml"))
	require.NoError(t, err)
	require.Len(t, lock.Tools, 2)
	for _, name := range []string{"kubectl", "kubeadm"} {
		id := "kubernetes/kubernetes/" + name
		entry := lock.Tools[id].Versions["1.31.3"].Platforms[runtime.GOOS+"_"+runtime.GOARCH]
		require.Equal(t, server.URL+"/asset/kubernetes/"+installer.EnsureWindowsExeExtension(name), entry.URL)
		require.NotEmpty(t, entry.Checksum)
	}
	cfg.Toolchain.FrozenLockFile = true
	frozen := NewInstallerForConfig(cfg)
	bound, owner, repo, err := frozen.BindToolSpec("mise:kubectl", "1.31.3")
	require.NoError(t, err)
	path, err := bound.Install(owner, repo, "1.31.3")
	require.NoError(t, err)
	_, err = bound.FindBinaryPath(owner, repo, "1.31.3")
	require.NoError(t, err)
	for _, bad := range []string{"aqua:org/../bad", "aqua:org/repo/../bad", "org/repo/extra"} {
		_, _, _, err = inst.BindToolSpec(bad, "1")
		require.Error(t, err)
	}
	got, err := frozen.ListAllInstalledTools()
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.NoError(t, bound.Uninstall(owner, repo, "1.31.3"))
	require.NoFileExists(t, path)
	sibling, err := frozen.FindBinaryPath("kubernetes", "kubernetes/kubeadm", "1.31.3")
	require.NoError(t, err)
	require.FileExists(t, sibling)
}

func TestMiseLatestCacheHitAndEnvironment(t *testing.T) {
	const name = "mise:tool"
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tool.toml"), []byte(`backends=["aqua:team/tool"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: t.TempDir(), Registries: []schema.ToolchainRegistry{{Name: "local", Type: "mise", Source: dir}}}}
	prev := GetAtmosConfig()
	SetAtmosConfig(cfg)
	t.Cleanup(func() { SetAtmosConfig(prev) })
	inst := NewInstallerForConfig(cfg)
	bound, owner, repo, err := inst.BindToolSpec(name, "latest")
	require.NoError(t, err)
	for _, version := range []string{"1", "2"} {
		path := inst.GetBinaryPath(owner, repo, version, "tool")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte("fixture"), 0o700))
	}
	require.NoError(t, bound.CreateLatestFile(owner, repo, "1"))
	t.Run("repair failed selector write before skipping", func(t *testing.T) {
		matches, err := filepath.Glob(filepath.Join(cfg.Toolchain.InstallPath, "installed-bindings", "*.latest"))
		require.NoError(t, err)
		require.Len(t, matches, 1)
		pointer := matches[0]
		require.NoError(t, os.Remove(pointer))
		require.NoError(t, os.Mkdir(pointer, 0o700))
		t.Cleanup(func() {
			if st, statErr := os.Stat(pointer); statErr == nil && st.IsDir() {
				require.NoError(t, os.Remove(pointer))
			}
		})
		require.Error(t, bound.CreateLatestFile(owner, repo, "1"))
		tool := toolInfo{name: name, version: "latest"}
		state, err := installOrSkipTool(inst, tool, false, false)
		require.ErrorIs(t, err, errUtils.ErrToolInstall)
		var pathErr *os.PathError
		var linkErr *os.LinkError
		require.True(t, errors.As(err, &pathErr) || errors.As(err, &linkErr))
		require.Equal(t, resultFailed, state)
		require.NoError(t, os.Remove(pointer))
		state, err = installOrSkipTool(inst, tool, false, false)
		require.NoError(t, err)
		require.Equal(t, resultSkipped, state)
		require.NotNil(t, inst.InstalledLatestVersion(name))
		require.Equal(t, "1", inst.InstalledLatestVersion(name).Version)
	})
	t.Run("environment uses the concrete selector pin", func(t *testing.T) {
		require.NoError(t, bound.CreateLatestFile(owner, repo, "1"))
		require.NoError(t, inst.CreateLatestFile(owner, repo, "2"))
		manifest := &ToolVersions{Tools: map[string][]string{name: {"latest"}}}
		entries, tools, err := buildPathEntriesWithLocator(manifest, inst, false)
		require.NoError(t, err)
		want := filepath.Dir(inst.GetBinaryPath(owner, repo, "1", "tool"))
		require.Equal(t, []string{want}, entries)
		require.Len(t, tools, 1)
		require.Equal(t, want, tools[0].Path)
	})
	t.Run("retry after canceled selector update", func(t *testing.T) {
		require.NoError(t, bound.CreateLatestFile(owner, repo, "1"))
		selectors, err := filepath.Glob(filepath.Join(cfg.Toolchain.InstallPath, "installed-bindings", "*.latest"))
		require.NoError(t, err)
		require.Len(t, selectors, 1)
		latest := filepath.Join(bound.GetToolDir(owner, repo), "latest")
		cancelUpdate := func() {
			t.Helper()
			require.NoError(t, filelock.New(selectors[0]+".lock").WithExclusive(t.Context(), func() error {
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- bound.CreateLatestFileContext(ctx, owner, repo, "2") }()
				assert.Eventually(t, func() bool {
					data, readErr := os.ReadFile(latest)
					return readErr == nil && string(data) == "2"
				}, 5*time.Second, 10*time.Millisecond)
				cancel()
				assert.ErrorIs(t, <-done, context.Canceled)
				return nil
			}))
		}
		cancelUpdate()
		state, err := installOrSkipTool(inst, toolInfo{name: name, version: "latest"}, false, false)
		require.NoError(t, err)
		require.Equal(t, resultSkipped, state)
		path, found, err := inst.InstalledLatest(name)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, inst.GetBinaryPath(owner, repo, "1", "tool"), path)
		version, err := bound.ReadLatestFile(owner, repo)
		require.NoError(t, err)
		require.Equal(t, "1", version, "retry must keep lookup and uninstall on the same version")
		require.NoError(t, bound.Uninstall(owner, repo, "latest"))
		require.NoFileExists(t, path)
		require.FileExists(t, inst.GetBinaryPath(owner, repo, "2", "tool"))

		// An interrupted first publication must leave both pointers absent.
		require.NoError(t, os.Remove(latest))
		require.NoError(t, os.Remove(selectors[0]))
		cancelUpdate()
		require.NoFileExists(t, latest)
		require.NoFileExists(t, selectors[0])
	})
}
