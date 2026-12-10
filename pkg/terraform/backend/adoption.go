package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/terraform/autoinit"
)

// ErrNonLocalBackend indicates that a root stores its state outside of the local backend.
var ErrNonLocalBackend = fmt.Errorf("%w: stack add currently supports a local backend", errUtils.ErrInvalidStackConfig)

// LocalWorkspaceDirectory checks that a named run can reproduce the native local
// backend from the root alone, including any previously cached init overrides.
func LocalWorkspaceDirectory(directory string, openTofu bool) (string, error) {
	defer perf.Track(nil, "backend.LocalWorkspaceDirectory")()

	layout, err := ResolveLocalState(directory, openTofu)
	return layout.Workspaces, err
}

func defaultLocalSettings() map[string]string {
	return map[string]string{"path": "terraform.tfstate", "workspace_dir": "terraform.tfstate.d"}
}

// LocalState describes the effective native local backend for one root module.
type LocalState struct {
	DefaultPath, Workspaces string
}

// Path returns the state file used by the native local backend.
func (l LocalState) Path(workspace string) string {
	defer perf.Track(nil, "backend.LocalState.Path")()
	if workspace == "default" {
		return l.DefaultPath
	}
	return filepath.Join(l.Workspaces, workspace, "terraform.tfstate")
}

// ResolveLocalState resolves the declared and initialized native backend.
func ResolveLocalState(directory string, openTofu bool) (LocalState, error) {
	defer perf.Track(nil, "backend.ResolveLocalState")()
	return ResolveLocalStateWithOptions(directory, openTofu, LocalStateOptions{})
}

// LocalStateOptions selects the runtime data directory and whether an existing
// deployment may use cached init overrides that a new registration cannot reproduce.
type LocalStateOptions struct {
	DataDir        string
	UseCachedPaths bool
	// RejectBackendChange makes a plan fail before workspace setup if the root
	// and the initialized cache disagree about local versus remote state.
	RejectBackendChange bool
}

// ResolveLocalStateWithOptions resolves the initialized backend in the effective Terraform data directory.
func ResolveLocalStateWithOptions(directory string, openTofu bool, options LocalStateOptions) (LocalState, error) {
	defer perf.Track(nil, "backend.ResolveLocalStateWithOptions")()
	if options.DataDir == "" {
		options.DataDir = autoinit.DataDir(directory, nil)
	}
	settings := defaultLocalSettings()
	declaredErr := readDeclaredLocalSettings(directory, openTofu, settings)
	if err := applyInitializedBackend(settings, options, declaredErr); err != nil {
		return LocalState{}, err
	}
	resolve := func(path string) string {
		if filepath.IsAbs(path) {
			return filepath.Clean(path)
		}
		return filepath.Join(directory, path)
	}
	return LocalState{DefaultPath: resolve(settings["path"]), Workspaces: resolve(settings["workspace_dir"])}, nil
}

func readDeclaredLocalSettings(directory string, openTofu bool, settings map[string]string) error {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	parser := hclparse.NewParser()
	for _, name := range engineConfigFiles(entries, openTofu) {
		path := filepath.Join(directory, name)
		var file *hcl.File
		var diags hcl.Diagnostics
		if strings.HasSuffix(name, ".json") {
			file, diags = parser.ParseJSONFile(path)
		} else {
			file, diags = parser.ParseHCLFile(path)
		}
		if diags.HasErrors() {
			return diags
		}
		if err := localSettings(file, settings); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func localSettings(file *hcl.File, settings map[string]string) error {
	top, _, diags := file.Body.PartialContent(terraformBlockSchema)
	if diags.HasErrors() {
		return diags
	}
	schema := &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
		{Type: "backend", LabelNames: []string{"type"}}, {Type: "cloud"},
	}}
	for _, tf := range top.Blocks {
		content, _, diags := tf.Body.PartialContent(schema)
		if diags.HasErrors() {
			return diags
		}
		for _, block := range content.Blocks {
			if err := readLocalBlock(block, settings); err != nil {
				return err
			}
		}
	}
	return nil
}

type cachedBackend struct {
	Type   string
	Config map[string]json.RawMessage
}

func readCachedBackend(dataDir string) (cachedBackend, error) {
	var cache struct{ Backend cachedBackend }
	data, err := os.ReadFile(filepath.Join(dataDir, "terraform.tfstate"))
	if os.IsNotExist(err) {
		return cache.Backend, nil
	}
	if err != nil {
		return cache.Backend, err
	}
	err = json.Unmarshal(data, &cache)
	return cache.Backend, err
}

func applyInitializedBackend(settings map[string]string, options LocalStateOptions, declaredErr error) error {
	if declaredErr != nil && (!options.RejectBackendChange || !errors.Is(declaredErr, ErrNonLocalBackend)) {
		return declaredErr
	}
	cached, err := readCachedBackend(options.DataDir)
	if err != nil {
		return err
	}
	if declaredErr != nil {
		if cached.Type == config.BackendTypeLocal {
			return fmt.Errorf("%w: backend configuration changed; %s contains an initialized local backend", errUtils.ErrInvalidStackConfig, options.DataDir)
		}
		return declaredErr
	}
	return cached.applyLocalSettings(settings, options)
}

func (cached cachedBackend) applyLocalSettings(settings map[string]string, options LocalStateOptions) error {
	if cached.Type != "" && cached.Type != config.BackendTypeLocal {
		if options.RejectBackendChange {
			return fmt.Errorf("%w: backend configuration changed; root uses local state but initialized backend is %s", errUtils.ErrInvalidStackConfig, cached.Type)
		}
		return fmt.Errorf("%w: initialized backend is %s", ErrNonLocalBackend, cached.Type)
	}
	if cached.Type == config.BackendTypeLocal && cached.Config == nil {
		return fmt.Errorf("%w: initialized local backend is missing its configuration in %s", errUtils.ErrInvalidStackConfig, options.DataDir)
	}
	return applyCachedPaths(cached.Config, settings, cached.Type == config.BackendTypeLocal, options.UseCachedPaths)
}

func applyCachedPaths(config map[string]json.RawMessage, settings map[string]string, initialized, useCached bool) error {
	// The initialized backend supplies its own defaults for omitted or null
	// options. The current HCL may have been edited since the last init.
	defaults := defaultLocalSettings()
	for key, declared := range settings {
		var value string
		if raw := config[key]; raw != nil {
			if err := json.Unmarshal(raw, &value); err != nil {
				return err
			}
		}
		if value == "" && initialized {
			value = defaults[key]
		}
		if value == "" {
			continue
		}
		if useCached {
			settings[key] = value
		} else if filepath.Clean(value) != filepath.Clean(declared) {
			return fmt.Errorf("%w: cached backend %s differs from the root configuration; preserve the native init arguments before registration", errUtils.ErrInvalidStackConfig, key)
		}
	}
	return nil
}

func readLocalBlock(block *hcl.Block, settings map[string]string) error {
	if block.Type == "cloud" || block.Labels[0] != config.BackendTypeLocal {
		return fmt.Errorf("%w; use a path-based plan for this root", ErrNonLocalBackend)
	}
	attrs, diags := block.Body.JustAttributes()
	if diags.HasErrors() {
		return diags
	}
	for key := range settings {
		if attr := attrs[key]; attr != nil {
			value, diag := attr.Expr.Value(nil)
			if diag.HasErrors() || !value.Type().Equals(cty.String) || value.IsNull() {
				return fmt.Errorf("%w: backend %s must be a literal path to register this root", errUtils.ErrInvalidStackConfig, key)
			}
			settings[key] = value.AsString()
		}
	}
	return nil
}
