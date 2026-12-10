// Package packer reads the outputs of a Packer component for the output contract.
package packer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
	"github.com/cloudposse/atmos/pkg/component/output/sourceauth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Output keys of a Packer component (FR-002).
const (
	OutputKeyArtifactID = "artifact_id"
	OutputKeyBuiltAt    = "built_at"
	OutputKeyCommit     = "commit"
	OutputKeyTags       = "tags"
)

const defaultManifestName = "manifest.json"

// manifest is the file that Packer's `manifest` post-processor writes.
type manifest struct {
	Builds      []manifestBuild `json:"builds"`
	LastRunUUID string          `json:"last_run_uuid"`
}

type manifestBuild struct {
	ArtifactID  string         `json:"artifact_id"`
	BuilderType string         `json:"builder_type"`
	BuildTime   int64          `json:"build_time"`
	PackerRunID string         `json:"packer_run_uuid"`
	CustomData  map[string]any `json:"custom_data"`
}

// ArtifactVerifier confirms in the real system (a cloud image API or HCP Packer) that the artifact
// that the manifest names still exists. It is an interface so tests need no cloud account. A nil
// verifier skips the check.
type ArtifactVerifier interface {
	// Verify returns output.ErrOutputNotFound (wrapped) when the artifact does not exist.
	Verify(ctx context.Context, artifact Artifact) error
}

// manifestLocator finds the manifest file of a component.
type manifestLocator func(req *output.Request) (string, error)

// outputReader reads the outputs of a Packer component (FR-007).
type outputReader struct {
	locate   manifestLocator
	verifier ArtifactVerifier
}

// NewOutputReader returns the Packer output reader with the given manifest locator and verifier.
func NewOutputReader(locate manifestLocator, verifier ArtifactVerifier) output.Reader {
	return &outputReader{locate: locate, verifier: verifier}
}

func init() {
	output.Register(cfg.PackerComponentType, NewOutputReader(locateManifest, dispatchVerifier{}))
}

// locateManifest resolves the manifest path from the component directory and the
// `manifest_file_name` variable, as `atmos packer output` does.
func locateManifest(req *output.Request) (string, error) {
	final, _ := req.Section[cfg.ComponentSectionName].(string)
	if final == "" {
		final = req.Ref.Component
	}
	componentPath, err := u.GetComponentPath(req.AtmosConfig, cfg.PackerComponentType, "", final)
	if err != nil {
		return "", fmt.Errorf("%w: component path: %w", errUtils.ErrPathResolution, err)
	}
	name := defaultManifestName
	if vars, ok := req.Section[cfg.VarsSectionName].(map[string]any); ok {
		if configured, ok := vars["manifest_file_name"].(string); ok && configured != "" {
			name = configured
		}
	}
	return filepath.Join(componentPath, name), nil
}

// Contract returns the keys of a Packer component: the artifact identifies the result, and the build
// time, commit and tags describe it.
func (r *outputReader) Contract() output.Contract {
	return output.Contract{
		Type:        cfg.PackerComponentType,
		Identifying: []string{OutputKeyArtifactID},
		Metadata:    []string{OutputKeyBuiltAt, OutputKeyCommit, OutputKeyTags},
	}
}

// Read returns the artifact of the last build, and checks that it still exists when a verifier is set.
func (r *outputReader) Read(ctx context.Context, req *output.Request) (output.Set, error) {
	defer perf.Track(req.AtmosConfig, "packer.outputReader.Read")()

	path, err := r.locate(req)
	if err != nil {
		return output.Set{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return output.Set{}, fmt.Errorf("%w: no Packer manifest %q; run `atmos packer build` first (component %q in stack %q)",
				errUtils.ErrOutputNotFound, path, req.Ref.Component, req.Ref.Stack)
		}
		return output.Set{}, fmt.Errorf("%w: %w", errUtils.ErrReadFile, err)
	}

	build, err := lastBuild(data, path)
	if err != nil {
		return output.Set{}, err
	}
	if build.ArtifactID == "" {
		return output.Set{}, fmt.Errorf("%w: the last build in %q has no artifact_id (component %q in stack %q)",
			errUtils.ErrOutputNotFound, path, req.Ref.Component, req.Ref.Stack)
	}

	if r.verifier != nil {
		artifact := Artifact{ID: build.ArtifactID, BuilderType: build.BuilderType, HCP: declaredHCP(req.Section)}
		// The lookup runs with the identity of the source component (FR-007d).
		verify := func() error { return r.verifier.Verify(ctx, artifact) }
		if err := sourceauth.Run(ctx, req, verify); err != nil {
			return output.Set{}, fmt.Errorf("verify artifact %q of component %q in stack %q: %w", build.ArtifactID, req.Ref.Component, req.Ref.Stack, err)
		}
	}

	return output.Set{
		Component: req.Ref.Component,
		Stack:     req.Ref.Stack,
		Type:      cfg.PackerComponentType,
		Values:    packerValues(&build),
		ReadAt:    time.Now(),
	}, nil
}

// declaredHCP returns the HCP Packer bucket and channel that `output.hcp_packer` declares, or nil.
func declaredHCP(section map[string]any) *HCPRef {
	declared, _ := section["output"].(map[string]any)
	hcp, _ := declared["hcp_packer"].(map[string]any)
	if hcp == nil {
		return nil
	}
	bucket, _ := hcp["bucket"].(string)
	channel, _ := hcp["channel"].(string)
	return &HCPRef{Bucket: bucket, Channel: channel}
}

// lastBuild picks the last build of the last run from the manifest.
func lastBuild(data []byte, path string) (manifestBuild, error) {
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return manifestBuild{}, fmt.Errorf("%w: parse Packer manifest %q: %w", errUtils.ErrInvalidComponent, path, err)
	}
	var selected *manifestBuild
	for i := range m.Builds {
		if m.LastRunUUID != "" && m.Builds[i].PackerRunID != m.LastRunUUID {
			continue
		}
		selected = &m.Builds[i]
	}
	if selected == nil {
		return manifestBuild{}, fmt.Errorf("%w: Packer manifest %q has no build", errUtils.ErrOutputNotFound, path)
	}
	return *selected, nil
}

// packerValues builds the output values. Metadata that the build did not record stays in the set,
// marked empty, so a read of the whole component works and a read of that key by name fails with a hint.
func packerValues(build *manifestBuild) map[string]output.Value {
	values := map[string]output.Value{
		OutputKeyArtifactID: {Value: build.ArtifactID, Kind: output.KeyIdentifying},
	}

	builtAt := output.Value{Kind: output.KeyMetadata, Empty: true}
	if build.BuildTime > 0 {
		builtAt = output.Value{Value: time.Unix(build.BuildTime, 0).UTC().Format(time.RFC3339), Kind: output.KeyMetadata}
	}
	values[OutputKeyBuiltAt] = builtAt

	values[OutputKeyCommit] = customString(build.CustomData, "commit")
	values[OutputKeyTags] = customTags(build.CustomData)
	return values
}

func customString(data map[string]any, key string) output.Value {
	if text, _ := data[key].(string); text != "" {
		return output.Value{Value: text, Kind: output.KeyMetadata}
	}
	return output.Value{Kind: output.KeyMetadata, Empty: true}
}

// customTags accepts a list or a comma-separated string, both as Packer's `custom_data` can hold.
func customTags(data map[string]any) output.Value {
	var tags []string
	switch raw := data["tags"].(type) {
	case string:
		for _, tag := range strings.Split(raw, ",") {
			if tag = strings.TrimSpace(tag); tag != "" {
				tags = append(tags, tag)
			}
		}
	case []any:
		for _, item := range raw {
			if text, ok := item.(string); ok && text != "" {
				tags = append(tags, text)
			}
		}
	}
	if len(tags) == 0 {
		return output.Value{Kind: output.KeyMetadata, Empty: true}
	}
	return output.Value{Value: tags, Kind: output.KeyMetadata}
}
