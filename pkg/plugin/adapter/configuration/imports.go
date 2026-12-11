package configuration

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/protobuf/proto"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/configuration"
	"github.com/cloudposse/atmos/pkg/perf"
	adapter "github.com/cloudposse/atmos/pkg/plugin/adapter/component"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
	"github.com/cloudposse/atmos/pkg/schema"
)

// importRejectedCharacters cannot appear in a provider import path.
const importRejectedCharacters = `\?#*[{`

// ImportComponents resolves an explicit provider import into Terraform components of the
// importing stack. The provider evaluates only the imported roots; automatic discovery
// scope (included_paths and excluded_paths) never filters an explicit import. The units
// keep their provider names but drop the provider's derived stack, so the same unit can be
// imported by several stacks, or through a mixin, and each stack gets its own component.
func (s *Session) ImportComponents(ctx context.Context, uri string) (map[string]any, bool, error) {
	defer perf.Track(nil, "configuration.Session.ImportComponents")()

	return s.importComponents(ctx, uri, false, "", nil)
}

func (s *Session) importComponents(ctx context.Context, uri string, validation bool, deployment string, inputs map[string]any) (map[string]any, bool, error) {
	name, path, found := strings.Cut(uri, "://")
	if !found {
		return nil, false, nil
	}
	template := s.importProviders[name]
	if template == nil {
		// A configured provider with invalid settings reports them, not a remote download error.
		if err := s.settingsErrs[name]; err != nil {
			return nil, true, err
		}
		return nil, false, nil
	}
	// Capability loading and discovery share the caller's deadline and the session's lifetime.
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	defer cancel()
	key, err := s.importKey(ctx, name, template.Provider, path)
	if err != nil {
		return nil, true, err
	}

	cacheKey := key
	if deployment != "" || inputs != nil {
		var digest string
		template, digest, err = s.bindImport(ctx, template, uri, deployment, inputs)
		if err != nil {
			return nil, true, err
		}
		cacheKey = key + "#" + digest
	}
	instances, err := s.resolveCachedImport(ctx, template, key, cacheKey, validation)
	if err != nil {
		return nil, true, err
	}
	components, err := importedComponents(instances)
	return components, true, err
}

// resolveCachedImport serializes import evaluation and orders executable imports
// before discovery starts. Validation reads share results without changing inventory.
func (s *Session) resolveCachedImport(ctx context.Context, template *pluginv1.DiscoverComponentsRequest, key, cacheKey string, validation bool) ([]*pluginv1.DiscoveredComponent, error) {
	if err := s.importMu.lockContext(ctx, s.ctx); err != nil {
		return nil, err
	}
	defer s.importMu.unlock()
	// Another import may have run while this one waited; a caller that gave up meanwhile gets its
	// cancellation, not that import's cached result.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	instances, resolved := s.cachedInstances(cacheKey, validation)
	if resolved {
		return instances, nil
	}
	if s.started && !validation {
		return nil, fmt.Errorf("%w: cannot add import %q after configuration discovery", errUtils.ErrPluginInvalidConfig, key)
	}
	instances, err := s.resolveImport(ctx, template, key)
	if err != nil {
		return nil, err
	}
	s.cacheImport(cacheKey, instances, validation)
	if !validation && key != cacheKey {
		s.cacheBoundRequest(template, key, cacheKey)
	}
	return instances, nil
}

// cacheImport stores successful results under importMu. Validation-only units must
// never become discovery exclusions or preparation sources.
func (s *Session) cacheImport(key string, instances []*pluginv1.DiscoveredComponent, validation bool) {
	if validation {
		if s.validationImports == nil {
			s.validationImports = make(map[string][]*pluginv1.DiscoveredComponent)
		}
		s.validationImports[key] = instances
		return
	}
	s.importResults[key] = instances
	for _, instance := range instances {
		s.imported[instance.Source] = instance
	}
}

// importedComponents translates resolved units without changing the cached provider results.
func importedComponents(instances []*pluginv1.DiscoveredComponent) (map[string]any, error) {
	components := make(map[string]any, len(instances))
	for _, instance := range instances {
		config, err := instanceConfig(instance, true)
		if err != nil {
			return nil, err
		}
		components[instance.Address.Component] = config
	}
	return components, nil
}

// importKey validates an import path and returns its canonical URI. The path must be a
// project-relative file or directory that exists. The scheme may be a configuration alias, so
// errors name the import as written while the key uses the provider's own name, the only one
// the provider recognizes.
func (s *Session) importKey(ctx context.Context, scheme, provider, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := s.ctx.Err(); err != nil {
		return "", err
	}
	// Providers read the path as a pattern root, so glob and escape characters are rejected
	// here, naming the import and the reason, even inside a literal directory name.
	if !filepath.IsLocal(path) || strings.ContainsAny(path, importRejectedCharacters) {
		return "", fmt.Errorf("%w: provider import %s must name a project-relative file or directory without any of the characters %s", errUtils.ErrPluginInvalidConfig, scheme+"://"+path, importRejectedCharacters)
	}
	clean := filepath.ToSlash(filepath.Clean(path))
	key := provider + "://" + clean
	_, err := os.Stat(filepath.Join(s.root, filepath.FromSlash(clean)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		// Only a missing path is reported as missing; other failures keep their cause.
		return "", fmt.Errorf("%w: import %q: cannot read %s: %w", errUtils.ErrPluginInvalidConfig, scheme+"://"+clean, clean, err)
	}
	if err != nil {
		return "", errUtils.Build(fmt.Errorf("%w: import %q: %s does not exist in the project", errUtils.ErrPluginInvalidConfig, scheme+"://"+clean, clean)).
			WithHint("Provider imports name a file or directory relative to the Atmos base path (`base_path` in `atmos.yaml`), not to the importing stack file").
			Err()
	}
	return key, nil
}

// resolveImport asks the provider for the units under one import. The caller holds importMu.
func (s *Session) resolveImport(ctx context.Context, template *pluginv1.DiscoverComponentsRequest, key string) ([]*pluginv1.DiscoveredComponent, error) {
	// Cancellation may have happened while this import waited for importMu.
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	provider, err := s.importProvider(ctx, template.Provider)
	if err != nil {
		return nil, err
	}
	request := proto.Clone(template).(*pluginv1.DiscoverComponentsRequest)
	request.IncludePaths, request.ExcludePaths, request.Imports = nil, nil, []string{key}
	discovered, err := provider.Discover(ctx, request)
	if err != nil {
		return nil, err
	}
	adapter.RenderLogs(adapter.LogScope{Provider: request.Provider, Warnings: &s.warnings}, discovered.GetLogs())
	if err := importDiagnostics(discovered.Diagnostics, &s.warnings); err != nil {
		return nil, err
	}
	if len(discovered.Components) == 0 {
		return nil, emptyProviderImport(key, request.Provider)
	}
	names := make(map[string]*pluginv1.DiscoveredComponent, len(discovered.Components))
	for _, instance := range discovered.Components {
		if previous := names[instance.Address.Component]; previous != nil {
			return nil, configuration.ImportConflict(instance.Address.Component, previous.Source, instance.Source, key)
		}
		names[instance.Address.Component] = instance
	}
	return discovered.Components, nil
}

// importProvider starts the providers and returns the Terraform provider an import names.
func (s *Session) importProvider(ctx context.Context, name string) (Provider, error) {
	registry, err := s.providers(ctx)
	if err != nil {
		return nil, err
	}
	provider, exists := registry[name]
	if !exists || provider.ComponentType() != terraformType {
		return nil, errUtils.ErrPluginUnsupportedExtension
	}
	return provider, nil
}

// importDiagnostics fails an import on a broken unit, naming the unit: the user asked for it by
// name. Other diagnostics are shown as warnings.
func importDiagnostics(diagnostics []*pluginv1.Diagnostic, warnings *adapter.WarningDeduper) error {
	for _, diagnostic := range diagnostics {
		if err := adapter.DiagnosticError(diagnostic); err != nil {
			return err
		}
		adapter.WarnDiagnostic(diagnostic, warnings)
	}
	return nil
}

// ForValidation shares cached imports but never registers additional executable units.
func (s *Session) ForValidation() schema.ComponentConfigurationRuntime {
	defer perf.Track(nil, "configuration.Session.ForValidation")()
	return &validationSession{Session: s}
}

type validationSession struct{ *Session }

func (s *validationSession) ImportComponents(ctx context.Context, uri string) (map[string]any, bool, error) {
	defer perf.Track(nil, "configuration.validationSession.ImportComponents")()
	return s.importComponents(ctx, uri, true, "", nil)
}

func (s *Session) ImportWithBindings(ctx context.Context, uri, deployment string, inputs map[string]any) (map[string]any, bool, error) {
	defer perf.Track(nil, "configuration.Session.ImportWithBindings")()
	return s.importComponents(ctx, uri, false, deployment, inputs)
}

func (s *validationSession) ImportWithBindings(ctx context.Context, uri, deployment string, inputs map[string]any) (map[string]any, bool, error) {
	defer perf.Track(nil, "configuration.validationSession.ImportWithBindings")()
	return s.importComponents(ctx, uri, true, deployment, inputs)
}

func acceptsImportField(provider Provider, field string) bool {
	p, ok := provider.(interface{ SupportsImportField(string) bool })
	return ok && p.SupportsImportField(field)
}

func (s *Session) bindImport(ctx context.Context, template *pluginv1.DiscoverComponentsRequest, uri, deployment string, inputs map[string]any) (*pluginv1.DiscoverComponentsRequest, string, error) {
	provider, err := s.importProvider(ctx, template.Provider)
	if err != nil {
		return nil, "", err
	}
	bindings, err := importBindings(provider, template.Provider, uri, deployment, inputs)
	if err != nil {
		return nil, "", err
	}
	data, err := json.Marshal(bindings)
	if err != nil {
		return nil, "", fmt.Errorf("%w: cannot encode bindings for import %q: %w", errUtils.ErrPluginInvalidConfig, uri, err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	template = proto.Clone(template).(*pluginv1.DiscoverComponentsRequest)
	if template.Operation == nil {
		template.Operation = &pluginv1.ComponentOperation{}
	}
	if template.Operation.Options == nil {
		template.Operation.Options = map[string]*pluginv1.ComponentValue{}
	}
	template.Operation.Options["import_bindings"], err = adapter.EncodeObject(bindings)
	if err != nil {
		return nil, "", err
	}
	return template, digest, nil
}

func (s *Session) cacheBoundRequest(template *pluginv1.DiscoverComponentsRequest, key, cacheKey string) {
	request := proto.Clone(template).(*pluginv1.DiscoverComponentsRequest)
	request.Imports = []string{key}
	request.IncludePaths = nil
	request.ExcludePaths = nil
	if s.boundImports == nil {
		s.boundImports = map[string]*pluginv1.DiscoverComponentsRequest{}
	}
	s.boundImports[cacheKey] = request
}

func (s *Session) cachedInstances(cacheKey string, validation bool) ([]*pluginv1.DiscoveredComponent, bool) {
	instances, resolved := s.importResults[cacheKey]
	if validation && !resolved {
		instances, resolved = s.validationImports[cacheKey]
	}
	return instances, resolved
}

func importBindings(provider Provider, providerName, uri, deployment string, inputs map[string]any) (map[string]any, error) {
	bindings := map[string]any{}
	if deployment != "" {
		if !acceptsImportField(provider, "deployment") {
			err := fmt.Errorf("%w: import %q does not support the %q field", errUtils.ErrPluginUnsupportedExtension, uri, "deployment")
			if providerName == "tfcomponent" {
				return nil, errUtils.Build(err).WithHint("Use a tfdeploy:// import to select a deployment, or remove the deployment field to import the components.").Err()
			}
			return nil, err
		}
		bindings["deployment"] = deployment
	}
	if inputs != nil {
		if !acceptsImportField(provider, "inputs") {
			return nil, fmt.Errorf("%w: import %q does not support the %q field", errUtils.ErrPluginUnsupportedExtension, uri, "inputs")
		}
		bindings["inputs"] = inputs
	}
	return bindings, nil
}

// emptyProviderImport gives the remedy for the provider that owns the import scheme.
func emptyProviderImport(uri, provider string) error {
	hint := fmt.Sprintf("Point the import at a configuration that declares components for the %s provider.", provider)
	if provider == "terragrunt" {
		hint = "Point the import at a terragrunt.hcl with a Terraform source, a terragrunt.stack.hcl, or a directory containing those files."
	}
	return errUtils.Build(fmt.Errorf("%w: %s", errUtils.ErrConfigurationImportEmpty, uri)).WithContext("import", uri).WithHint(hint).Err()
}
