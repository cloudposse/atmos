// Package basepath resolves the stack-level `components.terraform.base_path` setting.
//
// A stack manifest can set `components.terraform.base_path` to a string to select the directory that
// holds its Terraform components, for example a release track such as `components/terraform/prod`.
// The setting changes only where Atmos finds component files: it is expressed as a track folder
// relative to the `components.terraform.base_path` in `atmos.yaml`, and it is prepended to the component
// folder only where a directory is resolved. Component identity (workspace, `workspace_key_prefix`,
// `component`, planfile and varfile names) stays the same, so moving a stack to another track does not
// move its state.
package basepath

import (
	"path"
	"path/filepath"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// SectionName is the key of the setting under `components.terraform` and in a processed component section.
const SectionName = "base_path"

// Split removes a string `base_path` setting from a stack's `components.terraform` section.
//
// It returns the setting and the components without it. A map value under `base_path` is a component
// named `base_path` and is left in place. Any other value type, or an empty string, is an error.
// The input map is never modified.
func Split(components map[string]any) (string, map[string]any, error) {
	defer perf.Track(nil, "basepath.Split")()

	value, ok := components[SectionName]
	if !ok {
		return "", components, nil
	}

	switch typed := value.(type) {
	case map[string]any:
		// A component named `base_path`.
		return "", components, nil
	case string:
		if strings.TrimSpace(typed) == "" {
			return "", nil, errUtils.Build(errUtils.ErrInvalidComponentsBasePath).
				WithExplanation("The value must not be empty.").
				WithHint("Remove `base_path` or set it to a directory such as `components/terraform/prod`.").
				Err()
		}
		rest := make(map[string]any, len(components)-1)
		for name, component := range components {
			if name != SectionName {
				rest[name] = component
			}
		}
		return typed, rest, nil
	default:
		return "", nil, errUtils.Build(errUtils.ErrInvalidComponentsBasePath).
			WithExplanationf("The value must be a string, got %T.", value).
			Err()
	}
}

// Track returns the folder of a stack base path relative to the Terraform components directory.
//
// The value is relative to the project base path unless it is absolute. It must resolve to the
// Terraform components directory or a directory inside it, so that describe affected sees changes to
// the track's files. The result uses forward slashes and is empty when the value names the
// Terraform components directory itself.
func Track(projectBase, terraformBase, value string) (string, error) {
	defer perf.Track(nil, "basepath.Track")()

	resolved := value
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(projectBase, value)
	}

	rel, err := filepath.Rel(filepath.Clean(terraformBase), filepath.Clean(resolved))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errUtils.Build(errUtils.ErrInvalidComponentsBasePath).
			WithExplanationf("`%s` is not inside the Terraform components directory `%s`.", value, terraformBase).
			WithHint("Point `base_path` at a directory under `components.terraform.base_path` from `atmos.yaml`, such as `components/terraform/prod`.").
			Err()
	}
	if rel == "." {
		return "", nil
	}
	return filepath.ToSlash(rel), nil
}

// FromSection returns the track folder recorded in a processed Terraform component section.
func FromSection(atmosConfig *schema.AtmosConfiguration, section map[string]any) (string, error) {
	defer perf.Track(atmosConfig, "basepath.FromSection")()

	value, _ := section[SectionName].(string)
	if value == "" || atmosConfig == nil {
		return "", nil
	}
	return Track(atmosConfig.BasePathAbsolute, atmosConfig.TerraformDirAbsolutePath, value)
}

// Folder prepends the track recorded in a processed Terraform component section to a component folder.
//
// The result uses the OS path separator and is relative to the Terraform components directory.
func Folder(atmosConfig *schema.AtmosConfiguration, section map[string]any, folder string) (string, error) {
	defer perf.Track(atmosConfig, "basepath.Folder")()

	track, err := FromSection(atmosConfig, section)
	if err != nil {
		return "", err
	}
	if track == "" {
		return folder, nil
	}
	return filepath.Join(filepath.FromSlash(track), folder), nil
}

// Join prepends a track folder to a component folder path that uses forward slashes.
func Join(track, folder string) string {
	switch {
	case track == "":
		return folder
	case folder == "":
		return track
	default:
		return path.Join(track, folder)
	}
}

// Annotate records the stack base path in every processed component section.
//
// Components that are not maps are skipped. Nothing is recorded when the stack sets no base path.
func Annotate(components map[string]any, value string) {
	defer perf.Track(nil, "basepath.Annotate")()

	if value == "" {
		return
	}
	for _, component := range components {
		if section, ok := component.(map[string]any); ok {
			section[SectionName] = value
		}
	}
}
