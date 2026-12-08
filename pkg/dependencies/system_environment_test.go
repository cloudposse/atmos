package dependencies

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/stretchr/testify/require"
)

func systemEnvironmentFixture(t *testing.T, manifest string) (*schema.AtmosConfiguration, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX package manager fixture")
	}
	cfg, root := defaultsFixture(t, manifest)
	root, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	cfg.Toolchain.Prefer = []string{"brew"}
	cfg.Toolchain.Aliases["json"] = "system:jq"
	cfg.Toolchain.Aliases["headers"] = "project/headers"
	cfg.Toolchain.Registries = []schema.ToolchainRegistry{{Name: "project", Type: "atmos", Tools: map[string]any{"project/headers": map[string]any{"type": "system", "managers": map[string]any{"brew": "headers"}}}}}
	for _, dir := range []string{"ambient", "1.7.1/bin"} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o700))
	}
	write := func(name, body string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("#!/bin/sh\n"+body), 0o700))
	}
	write("ambient/brew", `case "$1" in
 info) printf '{"formulae":[{"versions":{"stable":"1.7.1"},"installed":[{"version":"1.7.1"}]}]}';;
 --prefix) echo "$PROJECT/1.7.1";;
 *) echo mutation >> "$PROJECT/mutations"; exit 1;;
 esac`)
	write("ambient/jq", "echo shadow")
	write("ambient/sibling", "echo ambient")
	write("1.7.1/bin/jq", "echo selected")
	write("1.7.1/bin/sibling", "echo unwanted")
	t.Setenv("PROJECT", root)
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	t.Setenv("PATH", filepath.Join(root, "ambient"))
	return cfg, filepath.Join(root, "1.7.1", "bin", "jq")
}

func TestSystemDependencyScopes(t *testing.T) {
	cfg, selected := systemEnvironmentFixture(t, "jq 1.6\n")
	tools := map[string]string{"system:jq": "^1.7", "headers": "present"}
	declarations := &schema.Dependencies{Tools: tools}
	section := map[string]any{"dependencies": map[string]any{"tools": toAnyMap(tools)}}
	for _, policy := range schema.ToolchainInstallValues {
		cfg.Toolchain.Install = policy
		for name, run := range map[string]func() (*ToolchainEnvironment, error){
			"component": func() (*ToolchainEnvironment, error) { return ForComponent(cfg, "terraform", nil, section) },
			"hook":      func() (*ToolchainEnvironment, error) { return ForSections(cfg, section) },
			"command": func() (*ToolchainEnvironment, error) {
				return ForCommand(cfg, &schema.Command{Dependencies: declarations})
			},
			"workflow": func() (*ToolchainEnvironment, error) {
				return ForWorkflow(cfg, &schema.WorkflowDefinition{Dependencies: declarations})
			},
			"script": func() (*ToolchainEnvironment, error) { return ForExplicitDependencies(cfg, tools) },
		} {
			t.Run(string(policy)+"/"+name, func(t *testing.T) {
				env, err := run()
				require.NoError(t, err)
				require.Equal(t, selected, env.Resolve("jq"))
				require.Len(t, env.ToolchainDirs(), 1)
				_, header := env.ResolvePinned("headers")
				require.False(t, header)
				cmd := exec.Command("/bin/sh", "-c", "jq; sibling")
				cmd.Env = append(os.Environ(), env.EnvVars()...)
				output, err := cmd.Output()
				require.NoError(t, err)
				require.Equal(t, "selected\nambient\n", string(output))
			})
		}
	}
	require.NoFileExists(t, filepath.Join(os.Getenv("PROJECT"), "mutations"))
}

func TestSystemDefaultAndConstraints(t *testing.T) {
	cfg, selected := systemEnvironmentFixture(t, "system:jq 1.7.1\nheaders present\nunknown-tool 1.0\n")
	env, err := ForInstalledProjectTools(cfg)
	require.NoError(t, err)
	require.Equal(t, selected, env.Resolve("jq"))
	for name, version := range map[string]string{"system:jq": "9", "headers": "2"} {
		for _, policy := range schema.ToolchainInstallValues {
			cfg.Toolchain.Install = policy
			_, err := ForExplicitDependencies(cfg, map[string]string{name: version})
			require.ErrorContains(t, err, "atmos toolchain get "+name+" --all")
		}
	}
	cfg.Toolchain.FrozenLockFile = true
	_, err = ForExplicitDependencies(cfg, map[string]string{"headers": "present"})
	require.ErrorContains(t, err, "frozen")
	require.NoFileExists(t, filepath.Join(os.Getenv("PROJECT"), "mutations"))
}

func TestSystemScopeAliasConflictsAndInheritance(t *testing.T) {
	cfg, _ := systemEnvironmentFixture(t, "")
	ids := newToolIdentity(cfg, &envConfig{})
	for _, tc := range []struct{ a, b, want string }{
		{"present", "1.7", "1.7"}, {"1.7", "present", "1.7"}, {"~1.7", "1.7", "1.7"}, {"1.7", "~1.7", "1.7"}, {"1.7", "1.7", "1.7"},
	} {
		merged, err := ids.mergeScope(nil, map[string]string{"json": tc.a, "jq": tc.b})
		require.NoError(t, err)
		require.Equal(t, map[string]string{"json": tc.want}, merged)
	}
	_, err := ForDependencies(cfg, map[string]string{"system:jq": "1.7", "jq": "1.6"})
	require.ErrorContains(t, err, `dependencies.tools["jq"]`)
	require.ErrorContains(t, err, `dependencies.tools["system:jq"]`)
	merged, err := ids.mergeScope(map[string]string{"json": "1:1.6-2"}, map[string]string{"system:jq": "1:1.7-1"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"system:jq": "1:1.7-1"}, merged)
}

func TestInstalledBaselineShortNameUsesLocalIdentity(t *testing.T) {
	cfg, root := defaultsFixture(t, "local-only 1.0.0\nunknown-native 1.0.0\n")
	var requests atomic.Int64
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); http.NotFound(w, r) }))
	defer catalog.Close()
	local := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(local, "local-only.toml"), []byte(`backends=["aqua:local/selected"]`), 0o600))
	cfg.Toolchain.Registries = []schema.ToolchainRegistry{{Name: "local", Type: "mise", Source: local, Priority: 200}, {Name: "remote", Type: "mise", Source: catalog.URL}}
	installedDefaultBinary(t, cfg, "wrong", "local-only", "1.0.0")
	binary := installedDefaultBinary(t, cfg, "local", "selected", "1.0.0")
	env, err := ForInstalledProjectTools(cfg)
	require.NoError(t, err)
	require.Equal(t, binary, env.Resolve("local-only"))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".tool-versions"), []byte("mise:local/local-only 1.0.0\n"), 0o600))
	env, err = ForInstalledProjectTools(cfg)
	require.NoError(t, err)
	require.Equal(t, binary, env.Resolve("mise:local/local-only"))
	for _, name := range []string{"local-only", "mise:local/local-only"} {
		_, err = ForExplicitDependencies(cfg, map[string]string{name: "1.0.0", "local/selected": "2.0.0"})
		require.ErrorContains(t, err, `dependencies.tools["`+name+`"]`)
		require.ErrorContains(t, err, `dependencies.tools["local/selected"]`)
	}
	require.Zero(t, requests.Load())
}

func TestSystemInvalidDeclarations(t *testing.T) {
	cfg, _ := systemEnvironmentFixture(t, "")
	_, err := ForExplicitDependencies(cfg, map[string]string{"system:..": "present"})
	require.ErrorContains(t, err, "invalid system requirement")
	cfg.Toolchain.Install = schema.ToolchainInstallNever
	_, err = ForExplicitDependencies(cfg, map[string]string{"some/absent": "2"})
	require.Error(t, err)
	cfg.Toolchain.Install = "typo"
	_, err = ForExplicitDependencies(cfg, nil)
	require.Error(t, err)
}

func TestNativeAndHostExecutableCollision(t *testing.T) {
	cfg, _ := systemEnvironmentFixture(t, "")
	// Different canonical tools both install an executable named jq.
	installedDefaultBinary(t, cfg, "example", "jq", "1.6")
	_, err := ForExplicitDependencies(cfg, map[string]string{"example/jq": "1.6", "system:jq": "1.7.1"})
	require.ErrorContains(t, err, "conflicting dependencies")
}

func TestConcurrentSystemAndNativePins(t *testing.T) {
	cfg, selected := systemEnvironmentFixture(t, "")
	native := installedDefaultBinary(t, cfg, "acme", "jq", "1.5")
	require.NoError(t, os.WriteFile(native, []byte("#!/bin/sh\necho native"), 0o700))
	type observed struct {
		path, output string
		err          error
	}
	run := func(tool, pin string) <-chan observed {
		result := make(chan observed, 1)
		go func() {
			env, err := ForComponent(cfg, "terraform", nil, map[string]any{"dependencies": map[string]any{"tools": map[string]any{tool: pin}}})
			if err != nil {
				result <- observed{err: err}
				return
			}
			cmd := exec.Command("/bin/sh", "-c", "jq")
			cmd.Env = append(os.Environ(), env.EnvVars()...)
			output, err := cmd.Output()
			result <- observed{env.Resolve("jq"), string(output), err}
		}()
		return result
	}
	nativeRun, hostRun := run("acme/jq", "1.5"), run("system:jq", "1.7.1")
	require.Equal(t, observed{native, "native\n", nil}, <-nativeRun)
	require.Equal(t, observed{selected, "selected\n", nil}, <-hostRun)
}

func TestComponentSystemFailureNamesContext(t *testing.T) {
	cfg, _ := systemEnvironmentFixture(t, "")
	section := map[string]any{"component": "web", "dependencies": map[string]any{"tools": map[string]any{"headers": "1.8"}}}
	_, err := ForComponent(cfg, "terraform", nil, section)
	require.ErrorContains(t, err, "component web")
	require.ErrorContains(t, err, "headers")
	_, err = ForSections(cfg, section)
	require.ErrorContains(t, err, "component web")
}

func TestSystemManifestAliasesShareOneSelection(t *testing.T) {
	cfg, selected := systemEnvironmentFixture(t, "jq ^1.7\nsystem:jq 1.7.1\njqlang/jq 1.7.1\n")
	// Supply the canonical jq identity from an offline catalog.
	cfg.Toolchain.Registries[0].Tools["jqlang/jq"] = map[string]any{"type": "github_release", "asset": "jq"}
	env, err := ForWorkflow(cfg, nil)
	require.NoError(t, err)
	require.Equal(t, selected, env.Resolve("jq"))
	require.Len(t, env.ToolchainDirs(), 1)
}

func TestForToolRetainsAliasesAndSystemSelectors(t *testing.T) {
	cfg, _ := systemEnvironmentFixture(t, "")
	cfg.Toolchain.Aliases["scanner"] = "system:lint"
	cfg.Toolchain.Aliases["analysis"] = "project/analyzer"
	cfg.Toolchain.Registries[0].Tools["project/analyzer"] = map[string]any{"type": "system", "binary_name": "lint", "managers": map[string]any{"brew": "analyzer"}}
	pins := map[string]string{"scanner": "present", "system:lint": "1", "org/lint": "1", "analysis": "2", "jq": "1.7", "headers": "present", "system:..": "present"}
	require.Equal(t, map[string]string{"scanner": "present", "system:lint": "1", "org/lint": "1", "analysis": "2"}, ForTool(cfg, pins, "lint"))
	require.Empty(t, ForTool(cfg, pins, "/usr/bin/lint"))
}

func TestPathVersionDependencies(t *testing.T) {
	cfg, root := defaultsFixture(t, "probe system\n")
	cfg.Toolchain.Aliases["project-probe"] = "acme/probe"
	path := filepath.Join(root, "ambient")
	require.NoError(t, os.Mkdir(path, 0o700))
	shell, args := "/bin/sh", []string{"-c", "probe"}
	name, body := "probe", "#!/bin/sh\necho inherited\n"
	if runtime.GOOS == "windows" {
		name, body = "probe.cmd", "@echo inherited\r\n"
		shell, args = os.Getenv("COMSPEC"), []string{"/d", "/c", "probe"}
	}
	executable := filepath.Join(path, name)
	require.NoError(t, os.WriteFile(executable, []byte(body), 0o700))
	t.Setenv("PATH", path)
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	cfg.Toolchain.Registries = []schema.ToolchainRegistry{{Name: "unavailable", Type: "aqua", Source: server.URL + "/index.yaml"}}
	for _, policy := range schema.ToolchainInstallValues {
		cfg.Toolchain.Install = policy
		t.Run(string(policy), func(t *testing.T) {
			env, err := ForComponent(cfg, "terraform", nil, map[string]any{"command": "probe"})
			require.NoError(t, err)
			actual, ok := env.ResolvePinned("probe")
			require.True(t, ok)
			require.Equal(t, executable, actual)
			require.Empty(t, env.ToolchainDirs())
			require.Empty(t, env.EnvVars())
			cmd := exec.Command(shell, args...)
			cmd.Env = append(os.Environ(), env.EnvVars()...)
			out, err := cmd.Output()
			require.NoError(t, err)
			require.Equal(t, "inherited", strings.TrimSpace(string(out)))
			env, err = ForExplicitDependencies(cfg, map[string]string{"project-probe": "system"})
			require.NoError(t, err)
			require.Equal(t, executable, env.Resolve("project-probe"))
			actual, ok = env.ResolvePinned("probe")
			require.True(t, ok)
			require.Equal(t, executable, actual)
			require.Empty(t, env.PATH())
			_, err = ForExplicitDependencies(cfg, map[string]string{"absent": "system"})
			require.ErrorContains(t, err, "PATH")
			_, err = ForExplicitDependencies(cfg, map[string]string{"system:probe": "system"})
			require.ErrorContains(t, err, "present or an exact package version")
		})
	}
	pins := map[string]string{"project-probe": "system"}
	require.Equal(t, pins, ForTool(cfg, pins, "probe"))
	require.Empty(t, ForTool(cfg, pins, "another"))
	installer := NewInstaller(cfg)
	require.NoError(t, installer.EnsureTools(pins))
	require.Equal(t, executable, installer.ResolveExecutablePath(pins, "probe"))
	require.ErrorContains(t, installer.EnsureTools(map[string]string{"absent": "system"}), "PATH")
	require.ErrorContains(t, installer.EnsureTools(map[string]string{"system:probe": "system"}), "present or an exact package version")
	built, err := BuildToolchainPATH(cfg, pins)
	require.NoError(t, err)
	require.Equal(t, path, built)
	require.Zero(t, requests.Load())
	require.NoDirExists(t, cfg.Toolchain.InstallPath)
}

func TestMissingPathVersionDefaults(t *testing.T) {
	cfg, _ := defaultsFixture(t, "outer system\n")
	cfg.Toolchain.Aliases["outer"] = "inner"
	cfg.Toolchain.Aliases["inner"] = "acme/unavailable"
	hostCfg, _ := defaultsFixture(t, "system:jq system\n")
	t.Setenv("PATH", t.TempDir())
	for _, policy := range schema.ToolchainInstallValues {
		cfg.Toolchain.Install = policy
		hostCfg.Toolchain.Install = policy
		t.Run(string(policy), func(t *testing.T) {
			// Command startup is best-effort. A selected component requires the tool.
			env, err := ForInstalledProjectTools(cfg)
			require.NoError(t, err)
			require.Empty(t, env.EnvVars())
			for _, command := range []string{"unavailable", "outer"} {
				_, err = ForComponent(cfg, "terraform", nil, map[string]any{"command": command})
				require.ErrorContains(t, err, "PATH")
			}
			_, err = ForComponent(hostCfg, "terraform", nil, map[string]any{"command": "jq"})
			require.ErrorContains(t, err, "present or an exact package version")
			_, err = ForCommand(cfg, &schema.Command{Name: "unrelated"})
			if policy == schema.ToolchainInstallAlways {
				require.ErrorContains(t, err, "PATH")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestExplicitPathVersionOverridesNativeManifest(t *testing.T) {
	cfg, root := defaultsFixture(t, "acme/probe 2.0.0\n")
	cfg.Toolchain.Aliases["external-probe"] = "acme/probe"
	native := installedDefaultBinary(t, cfg, "acme", "probe", "2.0.0")
	ambient := filepath.Join(root, filepath.Base(native))
	require.NoError(t, os.WriteFile(ambient, []byte("fixture"), 0o700))
	t.Setenv("PATH", root)
	for _, policy := range schema.ToolchainInstallValues {
		cfg.Toolchain.Install = policy
		env, err := ForDependencies(cfg, map[string]string{"external-probe": "system"})
		require.NoError(t, err)
		require.Equal(t, ambient, env.Resolve("probe"))
		require.Empty(t, env.EnvVars())
	}
}

func TestPathVersionWithShadowingNativeBundle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixture entrypoints")
	}
	cfg, root := defaultsFixture(t, "acme/bundle 1.0.0\n")
	bundle := installedDefaultBinary(t, cfg, "acme", "bundle", "1.0.0")
	write := func(path, msg string) {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\necho "+msg+"\n"), 0o700))
	}
	write(bundle, "managed bundle")
	write(filepath.Join(filepath.Dir(bundle), "probe"), "bundled probe")
	write(filepath.Join(root, "probe"), "external probe")
	write(filepath.Join(root, "bundle"), "unselected bundle")
	t.Setenv("PATH", root)
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	tools := map[string]string{"probe": "system"}
	for _, policy := range schema.ToolchainInstallValues {
		cfg.Toolchain.Install = policy
		env, err := ForDependencies(cfg, tools)
		require.NoError(t, err)
		cmd := exec.Command("/bin/sh", "-ec", "probe; bundle")
		cmd.Env = append(os.Environ(), env.EnvVars()...)
		out, err := cmd.Output()
		require.NoError(t, err)
		require.Equal(t, "external probe\nmanaged bundle\n", string(out))
		require.Equal(t, filepath.Join(root, "probe"), env.Resolve("probe"))
		require.Len(t, env.ToolchainDirs(), 2)
	}
}

func TestExplicitNativePrimaryWinsOverBundledCommand(t *testing.T) {
	cfg, root := defaultsFixture(t, "acme/node 2.0.0\n")
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	cfg.Toolchain.Install = schema.ToolchainInstallNever
	node := installedDefaultBinary(t, cfg, "acme", "node", "2.0.0")
	npm := installedDefaultBinary(t, cfg, "standalone", "npm", "1.0.0")
	bundled := "npm"
	if runtime.GOOS == "windows" {
		bundled = "npm.cmd"
		t.Setenv("PATHEXT", ".EXE;.CMD")
	}
	for path, msg := range map[string]string{node: "managed-node", npm: "standalone-npm", filepath.Join(filepath.Dir(node), bundled): "bundled-npm", filepath.Join(filepath.Dir(npm), filepath.Base(node)): "bundled-node"} {
		require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\necho "+msg+"\n"), 0o755))
	}
	if runtime.GOOS != "windows" {
		require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(npm), "runtime.dat"), []byte("standalone-npm\n"), 0o600))
		require.NoError(t, os.WriteFile(npm, []byte("#!/bin/sh\nread -r value < \"${0%/*}/runtime.dat\" && echo \"$value\"\n"), 0o755))
	}
	for _, tools := range []map[string]string{{"standalone/npm": "1.0.0"}, {"acme/node": "2.0.0", "standalone/npm": "1.0.0"}} {
		env, err := ForCommand(cfg, &schema.Command{Dependencies: &schema.Dependencies{Tools: tools}})
		require.NoError(t, err)
		require.Equal(t, npm, env.Resolve("npm"))
		if runtime.GOOS == "windows" {
			selected, err := process.LookPath(root, append(os.Environ(), env.EnvVars()...), "npm")
			require.NoError(t, err)
			got, err := os.ReadFile(selected)
			require.NoError(t, err)
			want, err := os.ReadFile(npm)
			require.NoError(t, err)
			require.Equal(t, want, got)
			continue
		}
		cmd := exec.Command("/bin/sh", "-ec", "npm; node")
		cmd.Env = append(os.Environ(), env.EnvVars()...)
		out, err := cmd.Output()
		require.NoError(t, err)
		require.Equal(t, "standalone-npm\nmanaged-node\n", string(out))
	}
}

func TestPathAndPackageRequirementsKeepTheirSelectors(t *testing.T) {
	cfg, host := systemEnvironmentFixture(t, "jq system\nsystem:jq present\n")
	pins := map[string]string{"jq": "system", "system:jq": "present"}
	for _, run := range []func() (*ToolchainEnvironment, error){
		func() (*ToolchainEnvironment, error) { return ForInstalledProjectTools(cfg) },
		func() (*ToolchainEnvironment, error) {
			return ForComponent(cfg, "terraform", nil, map[string]any{"command": "jq"})
		},
		func() (*ToolchainEnvironment, error) { return ForExplicitDependencies(cfg, pins) },
	} {
		_, err := run()
		require.ErrorContains(t, err, "conflicting dependencies")
		require.ErrorContains(t, err, "system:jq")
	}
	t.Setenv("PATH", filepath.Dir(host)+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, run := range []func() (*ToolchainEnvironment, error){
		func() (*ToolchainEnvironment, error) { return ForWorkflow(cfg, nil) },
		func() (*ToolchainEnvironment, error) { return ForExplicitDependencies(cfg, pins) },
	} {
		env, err := run()
		require.NoError(t, err)
		require.Equal(t, host, env.Resolve("jq"))
	}
}

func TestChainedPathAliasYieldsToExplicitNativeDependency(t *testing.T) {
	cfg, root := defaultsFixture(t, "outer system\n")
	cfg.Toolchain.Aliases["outer"] = "inner"
	cfg.Toolchain.Aliases["inner"] = "acme/probe"
	native := installedDefaultBinary(t, cfg, "acme", "probe", "2.0.0")
	require.NoError(t, os.WriteFile(filepath.Join(root, filepath.Base(native)), []byte("external"), 0o700))
	t.Setenv("PATH", root)
	for _, policy := range schema.ToolchainInstallValues {
		cfg.Toolchain.Install = policy
		env, err := ForDependencies(cfg, map[string]string{"acme/probe": "2.0.0"})
		require.NoError(t, err)
		require.Equal(t, native, env.Resolve("probe"))
	}
}
