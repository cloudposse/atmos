package helm

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v2"
	"helm.sh/helm/v4/pkg/chart/v2/loader"
	"helm.sh/helm/v4/pkg/cli/values"
	"helm.sh/helm/v4/pkg/getter"
	sigsyaml "sigs.k8s.io/yaml"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/helm/valuesfile"
	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const defaultNamespace = "default"

// Registrations made with --values replay files with Helm's CLI semantics.
const nativeValuesKey = "helm_native_values"

const (
	flagValues     = "values"
	flagSet        = "set"
	flagSetString  = "set-string"
	flagSetFile    = "set-file"
	flagSetJSON    = "set-json"
	flagSetLiteral = "set-literal"
)

// buildChartSpec assembles the resolved chart specification from the merged
// component section. Local chart references are resolved relative to the
// component path.
func buildChartSpec(
	atmosConfig *schema.AtmosConfiguration,
	info *schema.ConfigAndStacksInfo,
	componentPath string,
	flags map[string]any,
) (*chartSpec, error) {
	defer perf.Track(atmosConfig, "helm.buildChartSpec")()

	section := info.ComponentSection

	releasePolicy, err := decodeReleasePolicy(section)
	if err != nil {
		return nil, err
	}

	chart, _ := section[cfg.ChartSectionName].(string)
	chart = resolveLocalChart(chart, componentPath)

	values, err := buildValues(atmosConfig, section, componentPath)
	if err != nil {
		return nil, err
	}

	kubeVersion, err := resolveKubeVersion(section, flags)
	if err != nil {
		return nil, err
	}

	apiVersions := asStringSlice(section[cfg.HelmAPIVersionsSectionName])
	if override, ok := flags[cfg.HelmAPIVersionsSectionName].([]string); ok {
		apiVersions = override
	}

	return &chartSpec{
		Chart:           chart,
		RepoURL:         stringField(section, "repository"),
		Version:         stringField(section, "version"),
		ReleaseName:     resolveReleaseName(section, info),
		Namespace:       resolveNamespace(section),
		CreateNamespace: resolveCreateNamespace(section),
		KubeVersion:     kubeVersion,
		APIVersions:     apiVersions,
		Values:          values,
		IncludeCRDs:     true,
		Repositories:    mergeRepositories(atmosConfig, section),
		Release:         releasePolicy,
	}, nil
}

// buildValues merges the inline `values:` map with any `values_files:` overlays.
// Precedence (low to high): values_files in listed order, then inline values.
func buildValues(atmosConfig *schema.AtmosConfiguration, section map[string]any, componentPath string) (map[string]any, error) {
	layers := make([]map[string]any, 0)

	metadata, _ := section[cfg.MetadataSectionName].(map[string]any)
	custom, _ := metadata["custom"].(map[string]any)
	native := boolField(custom, nativeValuesKey)
	for _, file := range asStringSlice(section[cfg.ValuesFilesSectionName]) {
		loaded, err := loadValuesFile(resolveLocalChart(file, componentPath), native)
		if err != nil {
			return nil, err
		}
		layers = append(layers, loaded)
	}

	if inline, ok := section[cfg.ValuesSectionName].(map[string]any); ok {
		layers = append(layers, inline)
	}

	if len(layers) == 0 {
		return map[string]any{}, nil
	}

	merged, err := merge.Merge(atmosConfig, layers)
	if err != nil {
		return nil, fmt.Errorf("failed to merge Helm values: %w", err)
	}
	return merged, nil
}

// applyValueOverrides layers Helm CLI value overrides over the already resolved
// Atmos values. Helm's own values.Options preserves the CLI's parsing and
// precedence rules for -f/--values and every --set variant.
func applyValueOverrides(base map[string]any, flags map[string]any) (map[string]any, error) {
	overrides := &values.Options{
		ValueFiles:    stringArrayFlag(flags, flagValues),
		Values:        stringArrayFlag(flags, flagSet),
		StringValues:  stringArrayFlag(flags, flagSetString),
		FileValues:    stringArrayFlag(flags, flagSetFile),
		JSONValues:    stringArrayFlag(flags, flagSetJSON),
		LiteralValues: stringArrayFlag(flags, flagSetLiteral),
	}
	if len(overrides.ValueFiles) == 0 &&
		len(overrides.Values) == 0 &&
		len(overrides.StringValues) == 0 &&
		len(overrides.FileValues) == 0 &&
		len(overrides.JSONValues) == 0 &&
		len(overrides.LiteralValues) == 0 {
		return base, nil
	}

	settings := newSettings()
	parsed, err := overrides.MergeValues(getter.All(settings))
	if err != nil {
		return nil, fmt.Errorf("failed to resolve Helm CLI value overrides: %w", err)
	}
	return loader.MergeMaps(base, parsed), nil
}

func stringArrayFlag(flags map[string]any, name string) []string {
	values, _ := flags[name].([]string)
	return values
}

func loadValuesFile(path string, native bool) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read Helm values file %q: %w", path, err)
	}
	var values map[string]any
	if native {
		// Keep an unterminated line at an exact Kubernetes reader buffer boundary.
		if len(data) > 0 && data[len(data)-1] != '\n' {
			data = append(data, '\n')
		}
		values, err = loader.LoadValues(bytes.NewReader(data))
	} else {
		values, err = loadAtmosValues(data)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to parse Helm values file %q: %w", path, err)
	}
	return values, nil
}

// loadAtmosValues decodes the original bytes so a final block scalar retains
// its chomping semantics. Helm's document reader supplies a final newline.
func loadAtmosValues(data []byte) (map[string]any, error) {
	values := map[string]any{}
	if !bytes.Contains(data, []byte("\n---")) {
		err := sigsyaml.Unmarshal(data, &values)
		if values == nil {
			values = map[string]any{}
		}
		return values, err
	}
	// Merge complete YAML documents using the same JSON conversion as a
	// single values file, including nested maps and non-string YAML keys.
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var doc any
		err := decoder.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return values, nil
		}
		if err != nil {
			return nil, err
		}
		raw, err := yaml.Marshal(doc)
		if err != nil {
			return nil, err
		}
		var overlay map[string]any
		if err := sigsyaml.Unmarshal(raw, &overlay); err != nil {
			return nil, err
		}
		values = loader.MergeMaps(values, overlay)
	}
}

// resolveLocalChart resolves a relative chart/value path against the component
// path. Absolute paths, OCI refs, and repo/name references pass through. A
// reference is treated as local when it begins with "./" or "../", or it
// resolves on disk relative to the component path. The rules live in
// valuesfile.Resolve so `describe affected` watches the same values files.
func resolveLocalChart(ref, componentPath string) string {
	return valuesfile.Resolve(ref, componentPath)
}

func resolveReleaseName(section map[string]any, info *schema.ConfigAndStacksInfo) string {
	if name := stringField(section, "name"); name != "" {
		return name
	}
	// Use the last path segment of the component name as the release name.
	return filepath.Base(info.ComponentFromArg)
}

func resolveNamespace(section map[string]any) string {
	if ns := stringField(section, "namespace"); ns != "" {
		return ns
	}
	return defaultNamespace
}

// resolveCreateNamespace reports whether Helm should create the target namespace
// during install when it does not exist. It defaults to true, preserving the
// existing native-helm behavior of creating the configured namespace
// automatically. Set `create_namespace: false` on the component to install into a
// pre-existing namespace instead, so an identity that lacks cluster-level
// namespace-create permission can run the install.
func resolveCreateNamespace(section map[string]any) bool {
	return boolFieldDefault(section, "create_namespace", true)
}

// repositoriesMap converts a `repositories:` list of {name,url} into a name->url
// map for callers that only need chart reference lookup.
func repositoriesMap(section map[string]any) map[string]string {
	out := make(map[string]string)
	repositories := repositoriesFromSection(section, repositorySourceComponent)
	for i := range repositories {
		repo := &repositories[i]
		out[repo.Name] = repo.URL
	}
	return out
}

func mergeRepositories(atmosConfig *schema.AtmosConfiguration, section map[string]any) []chartRepository {
	out := make([]chartRepository, 0)
	positions := make(map[string]int)

	global := globalRepositories(atmosConfig)
	for i := range global {
		repo := &global[i]
		if repo.Name == "" || repo.URL == "" {
			continue
		}
		positions[repo.Name] = len(out)
		out = append(out, *repo)
	}

	componentRepositories := repositoriesFromSection(section, repositorySourceComponent)
	for i := range componentRepositories {
		repo := &componentRepositories[i]
		if repo.Name == "" || repo.URL == "" {
			continue
		}
		if pos, ok := positions[repo.Name]; ok {
			out[pos] = *repo
			continue
		}
		positions[repo.Name] = len(out)
		out = append(out, *repo)
	}

	return out
}

func globalRepositories(atmosConfig *schema.AtmosConfiguration) []chartRepository {
	if atmosConfig == nil {
		return nil
	}
	out := make([]chartRepository, 0, len(atmosConfig.Components.Helm.Repositories))
	for i := range atmosConfig.Components.Helm.Repositories {
		repo := &atmosConfig.Components.Helm.Repositories[i]
		out = append(out, chartRepository{
			Name:                  repo.Name,
			URL:                   repo.URL,
			Username:              repo.Username,
			Password:              repo.Password,
			PassCredentialsAll:    repo.PassCredentialsAll,
			CertFile:              repo.CertFile,
			KeyFile:               repo.KeyFile,
			CAFile:                repo.CAFile,
			InsecureSkipTLSVerify: repo.InsecureSkipTLSVerify,
			Source:                repositorySourceGlobal,
		})
	}
	return out
}

func repositoriesFromSection(section map[string]any, source repositorySource) []chartRepository {
	out := make([]chartRepository, 0)
	for _, entry := range asAnySlice(section[cfg.RepositoriesSectionName]) {
		repo, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		item := chartRepository{
			Name:                  stringField(repo, "name"),
			URL:                   stringField(repo, "url"),
			Username:              stringField(repo, "username"),
			Password:              stringField(repo, "password"),
			PassCredentialsAll:    boolField(repo, "pass_credentials_all"),
			CertFile:              stringField(repo, "cert_file"),
			KeyFile:               stringField(repo, "key_file"),
			CAFile:                stringField(repo, "ca_file"),
			InsecureSkipTLSVerify: boolField(repo, "insecure_skip_tls_verify"),
			Source:                source,
		}
		if item.Name != "" && item.URL != "" {
			out = append(out, item)
		}
	}
	return out
}

func findRepository(repositories []chartRepository, name string) (chartRepository, bool) {
	for i := range repositories {
		repo := &repositories[i]
		if repo.Name == name {
			return *repo, true
		}
	}
	return chartRepository{}, false
}

func stringField(section map[string]any, key string) string {
	value, _ := section[key].(string)
	return value
}

func boolField(section map[string]any, key string) bool {
	value, _ := section[key].(bool)
	return value
}

// boolFieldDefault reads a bool config key, returning fallback when the key is
// absent or not a bool. This distinguishes an unset key from an explicit false.
func boolFieldDefault(section map[string]any, key string, fallback bool) bool {
	if value, ok := section[key].(bool); ok {
		return value
	}
	return fallback
}

func asStringSlice(value any) []string {
	values := make([]string, 0)
	for _, item := range asAnySlice(value) {
		if str, ok := item.(string); ok && str != "" {
			values = append(values, str)
		}
	}
	return values
}

func asAnySlice(value any) []any {
	switch typed := value.(type) {
	case nil:
		return nil
	case []any:
		return typed
	case []string:
		result := make([]any, 0, len(typed))
		for _, item := range typed {
			result = append(result, item)
		}
		return result
	case string:
		return []any{typed}
	default:
		return nil
	}
}
