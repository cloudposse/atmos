package source

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/downloader"
	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terraform/autoinit"
	"github.com/cloudposse/atmos/pkg/vendor"
)

// ProvenanceFile is the marker the source provisioner writes inside every shared (non-workdir)
// component directory it populates: <component dir>/.atmos/source.json.
//
// `source delete` only removes directories that carry this marker (or, for workdir targets, the
// workdir metadata the provisioner already writes), so it can never delete a hand-written component
// directory that merely shares a name with a source-provisioned instance. Directories vendored by
// an Atmos version that predates the marker have none; re-run `source pull --force` to add it.
const ProvenanceFile = "source.json"

// provenanceFilePermissions is the mode of the marker file (rw-r--r--).
const provenanceFilePermissions = 0o644

// Provenance records which component instance the source provisioner placed into a directory.
type Provenance struct {
	// Component is the resolved component name that names the directory.
	Component string `json:"component"`
	// Stack is the stack the directory was provisioned for.
	Stack string `json:"stack,omitempty"`
	// Source is the credential-free form of the source URI.
	Source string `json:"source"`
	// Version is the source version, when one was declared separately.
	Version           string `json:"version,omitempty"`
	SourceFingerprint string `json:"source_fingerprint,omitempty"`
	SourceIdentity    string `json:"source_identity,omitempty"`
	SourceKind        string `json:"source_kind,omitempty"`
	// ProvisionedAt is the provisioning time.
	ProvisionedAt time.Time `json:"provisioned_at"`
}

// provenancePath returns the marker path inside a provisioned directory.
func provenancePath(dir string) string {
	return filepath.Join(dir, workdir.AtmosDir, ProvenanceFile)
}

// sharedSourceExpired applies remote-source TTLs to directories provisioned by Atmos.
// Unmarked directories may contain authored files; refresh them explicitly with source pull --force.
func sharedSourceExpired(dir string, spec *schema.VendorComponentSource) (bool, string) {
	if spec.TTL == "" || isLocalSource(spec.Uri) {
		return false, ""
	}
	data, err := os.ReadFile(provenancePath(dir))
	if err != nil {
		return false, ""
	}
	var provenance Provenance
	if err := json.Unmarshal(data, &provenance); err != nil || provenance.ProvisionedAt.IsZero() {
		return false, ""
	}
	return isSourceCacheExpired(spec.TTL, provenance.ProvisionedAt)
}

// WriteProvenance writes the provisioner marker into dir.
func WriteProvenance(dir string, p *Provenance) error {
	defer perf.Track(nil, "source.WriteProvenance")()

	if err := os.MkdirAll(filepath.Join(dir, workdir.AtmosDir), DirPermissions); err != nil {
		return errUtils.Build(errUtils.ErrSourceProvision).
			WithCause(err).
			WithExplanation("Failed to create the source provenance directory").
			WithContext("path", dir).
			Err()
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return errUtils.Build(errUtils.ErrSourceProvision).
			WithCause(err).
			WithExplanation("Failed to encode the source provenance marker").
			Err()
	}
	if err := filesystem.NewOSFileSystem().WriteFileAtomic(provenancePath(dir), data, provenanceFilePermissions); err != nil {
		return errUtils.Build(errUtils.ErrSourceProvision).
			WithCause(err).
			WithExplanation("Failed to write the source provenance marker").
			WithContext("path", provenancePath(dir)).
			Err()
	}
	return nil
}

// HasProvenance reports whether the source provisioner populated dir: it carries either the
// provenance marker or, for workdir targets, the workdir metadata the provisioner writes.
func HasProvenance(dir string) bool {
	defer perf.Track(nil, "source.HasProvenance")()

	if info, err := os.Stat(provenancePath(dir)); err == nil && info.Mode().IsRegular() {
		return true
	}
	metadata, err := workdir.ReadMetadata(dir)
	return err == nil && metadata != nil
}

// recordProvenance marks a freshly provisioned target. Workdir targets get the full workdir
// metadata (which also drives re-provisioning decisions); shared directories get the minimal marker.
func recordProvenance(target *Target, stack string, spec *schema.VendorComponentSource, receipts ...*downloader.ResolvedArtifact) error {
	if target.IsWorkdir {
		instance := target.Instance
		if instance == "" {
			instance = target.Component
		}
		metadata := buildWorkdirMetadata(target.Dir, instance, stack, spec, receipts...)
		metadata.ComponentType = target.kind
		if target.policy == terraformRuntime {
			metadata.ComponentType = cfg.TerraformComponentType
		}
		return workdir.WriteMetadata(target.Dir, metadata)
	}
	p := &Provenance{
		Component:         target.Component,
		Stack:             stack,
		Source:            downloader.RedactSource(spec.Uri),
		SourceFingerprint: sourceSelection(spec),
		Version:           spec.Version,
		ProvisionedAt:     time.Now().UTC(),
	}
	if len(receipts) > 0 && receipts[0] != nil {
		p.SourceIdentity, p.SourceKind = receipts[0].Identity, receipts[0].Kind
	}
	return WriteProvenance(target.Dir, p)
}

// withProvenance prepares receipts in staging so source files and provenance share
// the same rollback journal. Existing creation time is carried forward explicitly.
func withProvenance(target *Target, stack string, spec *schema.VendorComponentSource, receipt *downloader.ResolvedArtifact) VendorSourceOption {
	return func(opts *vendorSourceOptions) {
		var stamp string
		if target.IsWorkdir {
			opts.beforeCopy = func() { stamp = localSourceStamp(spec) }
		}
		opts.metadata = func(stage string) error {
			if err := validateTargetOwner(target, stack); err != nil {
				return err
			}
			if target.IsWorkdir {
				return stageRuntimeOwner(stage, target, stack, sourceSnapshot{spec: spec, stamp: stamp}, receipt)
			}
			stagedTarget := *target
			stagedTarget.Dir = stage
			return recordProvenance(&stagedTarget, stack, spec, receipt)
		}
	}
}

// Only the verified checkout writer historically recorded SourceSelection.
// Explicit untyped workdirs need separate legacy evidence before runtime use.
func matchesOwnerKind(target *Target, owner *workdir.WorkdirMetadata) bool {
	if owner.ComponentType != "" {
		return owner.ComponentType == target.kind || (target.kind == "" && policyFor(owner.ComponentType) == target.policy && target.policy != directCopy)
	}
	if owner.SourceSelection != "" {
		return target.policy == verifiedCheckout
	}
	if !target.customWorkdir {
		return true
	}
	return target.policy == terraformRuntime && legacyRuntimeOwner(target, owner)
}

// Older Terraform state and output callers wrote only the instance and stack.
// For source-bearing receipts, require runtime state outside the source inventory.
func legacyRuntimeOwner(target *Target, owner *workdir.WorkdirMetadata) bool {
	if !target.EnforceOwner || owner.Component == "" || owner.Stack == "" {
		return false
	}
	if owner.Source == "" && owner.SourceURI == "" && owner.SourceType == "" {
		return !owner.RefreshPending
	}
	return hasRuntimeState(target)
}

func hasRuntimeState(target *Target) bool {
	dir := target.Dir
	inventory, err := readSourceInventory(dir)
	if err != nil || len(inventory.Files) == 0 {
		return false
	}
	root := target.runtimeRoot
	if root == "" {
		root = dir
	}
	const stateName = "terraform.tfstate"
	local, err := filepath.Rel(dir, filepath.Join(root, stateName))
	if err == nil && filepath.IsLocal(local) && runtimeEvidence(dir, inventory.Files, filepath.ToSlash(local), false) {
		return true
	}
	// External data directories can be shared and cannot prove checkout ownership.
	dataDir := target.runtimeDataDir
	if dataDir == "" {
		dataDir = autoinit.DataDir(root, nil)
	}
	relative, err := filepath.Rel(dir, filepath.Join(dataDir, stateName))
	return err == nil && filepath.IsLocal(relative) && runtimeEvidence(dir, inventory.Files, filepath.ToSlash(relative), true)
}

// A remote backend stores its initialization record in the data directory.
// Never use a vendored file or a symlink as proof of runtime ownership.
func runtimeEvidence(dir string, files []string, name string, remote bool) bool {
	vendored := slices.ContainsFunc(files, func(entry string) bool {
		return strings.EqualFold(filepath.ToSlash(entry), name)
	})
	if vendored || rejectSourceSymlinkAncestors(dir, name) != nil {
		return false
	}
	path := filepath.Join(dir, name)
	state, err := os.Lstat(path)
	if err != nil || !state.Mode().IsRegular() {
		return false
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	var header struct {
		Version int    `json:"version"`
		Lineage string `json:"lineage"`
		Backend struct {
			Type   string                     `json:"type"`
			Config map[string]json.RawMessage `json:"config"`
		} `json:"backend"`
	}
	if json.NewDecoder(file).Decode(&header) != nil || header.Version <= 0 {
		return false
	}
	if remote {
		return header.Backend.Type != "" && header.Backend.Config != nil
	}
	return header.Lineage != ""
}

// validateTargetOwner also runs under the publication lock before a new receipt is
// staged, so two instances cannot race to claim one explicit working directory.
func validateTargetOwner(target *Target, stack string) error {
	if target.policy == verifiedCheckout && target.IsWorkdir {
		_, err := checkoutWorkdirOwner(target, stack)
		return err
	}
	if !target.EnforceOwner && (!target.IsWorkdir || target.policy != terraformRuntime) {
		return nil
	}
	metadata, err := workdir.ReadMetadata(target.Dir)
	if err != nil || metadata == nil {
		if !target.EnforceOwner || !isNonEmptyDir(target.Dir) {
			return nil
		}
		return errUtils.Build(errUtils.ErrWorkdirProvision).WithExplanation("Explicit source working directory has files but no verifiable instance owner").WithContext("path", target.Dir).Err()
	}
	if !matchesOwnerKind(target, metadata) || (target.EnforceOwner && (metadata.Component != target.Instance || metadata.Stack != stack)) {
		return errUtils.Build(errUtils.ErrWorkdirProvision).WithExplanation("Explicit source working directory belongs to another component instance").WithContext("path", target.Dir).WithContext("owner_component", metadata.Component).WithContext("owner_stack", metadata.Stack).Err()
	}
	return nil
}

// SourceFingerprint binds public revision selectors. The source address is
// compared separately. Never derive a receipt from credentials or signed URLs.
func SourceFingerprint(uri string) string {
	defer perf.Track(nil, "source.SourceFingerprint")()
	return sourceSelection(&schema.VendorComponentSource{Uri: uri})
}

func sharedSourceIdentifiable(uri string) bool {
	// Only the directory copier preserves literal delimiters. Falling back to
	// the downloader could silently interpret part of the name as a selector.
	if vendor.IsLocalPath(uri) && strings.ContainsAny(uri, "?#") {
		_, ok, err := localDirectorySource(uri)
		return err == nil && ok
	}
	return SourceFingerprint(uri) != ""
}

// A versioned selection distinguishes receipts that predate file filtering.
// Preserve rule order because the vendor is responsible for pattern semantics.
func sourceSelection(spec *schema.VendorComponentSource) string {
	_, query, _ := strings.Cut(spec.Uri, "?")
	local := vendor.IsLocalPath(spec.Uri)
	if local {
		query = ""
	}
	query, _, _ = strings.Cut(query, "#")
	values, err := url.ParseQuery(query)
	if err != nil {
		return ""
	}
	pins := url.Values{}
	for key, entries := range values {
		switch key {
		case "ref", "rev", "version", "versionId", "generation", "checksum", "archive", "file", "path", "branch", "tag", "commit", "depth", "submodules", "region":
			pins[key] = entries
		default:
			if !credentialQueryKey(key) {
				// Unknown query fields may select content or contain secrets. Do
				// not persist them or authorize reuse under an ambiguous identity.
				return ""
			}
		}
	}
	// Local copying treats query and fragment delimiters literally. Bind their
	// exact bytes without adding the raw suffix to the on-disk receipt.
	if local && strings.ContainsAny(spec.Uri, "?#") {
		pins.Set("local_path", spec.Uri)
	}
	pins["included_paths"] = spec.IncludedPaths
	pins["excluded_paths"] = spec.ExcludedPaths
	// codeql[go/weak-sensitive-data-hashing] -- public revision selectors and file filters enter this cache identity. The reported inputs are a home directory and provider names.
	sum := sha256.Sum256([]byte(pins.Encode()))
	return "v2:" + hex.EncodeToString(sum[:])
}

func credentialQueryKey(key string) bool {
	key = strings.ToLower(key)
	switch key {
	case "token", "access_token", "password", "signature", "sig", "api_key", "auth", "sshkey", "awsaccesskeyid", "expires":
		return true
	}
	return strings.HasPrefix(key, "x-amz-") || strings.HasPrefix(key, "x-goog-")
}

func matchesCheckoutPin(dir string, spec *schema.VendorComponentSource) bool {
	data, err := os.ReadFile(provenancePath(dir))
	var marker Provenance
	if err != nil || json.Unmarshal(data, &marker) != nil || marker.ProvisionedAt.IsZero() {
		return false
	}
	return marker.Source == downloader.RedactSource(spec.Uri) && marker.SourceFingerprint != "" &&
		marker.SourceFingerprint == sourceSelection(spec) && marker.Version == spec.Version
}

// validateProvisionTarget checks ownership and protects shared checkouts from a mismatched source.
// Never replace an unmarked directory or a different pin on the user's behalf.
func validateProvisionTarget(target *Target, stack string, spec *schema.VendorComponentSource) error {
	if err := validateTargetOwner(target, stack); err != nil {
		return err
	}
	if target.policy == verifiedCheckout && target.IsWorkdir {
		_, err := checkCheckoutWorkdir(target, stack, spec, false)
		return err
	}
	if target.policy != verifiedCheckout || !isNonEmptyDir(target.Dir) {
		return nil
	}
	if matchesCheckoutPin(target.Dir, spec) {
		return nil
	}
	return errUtils.Build(errUtils.ErrSourceProvision).
		WithExplanation("Cannot verify the shared checkout against the requested source, version and file filters").
		WithContext("path", target.Dir).
		WithHint("Enable provision.workdir.enabled or inspect the directory before refreshing it with source pull --force").
		Err()
}

// Build checkout metadata from the previous timestamps without copying a
// legacy credential-bearing compatibility field into staging.
func withCheckoutWorkdir(target *Target, stack string, spec *schema.VendorComponentSource, receipt *downloader.ResolvedArtifact) VendorSourceOption {
	return func(opts *vendorSourceOptions) {
		var stamp string
		opts.beforeCopy = func() { stamp = localSourceStamp(spec) }
		opts.metadata = func(stage string) error {
			metadata := buildStampedWorkdirMetadata(stage, target.Instance, stack, sourceSnapshot{spec: spec, stamp: stamp}, receipt)
			if previous, err := checkoutWorkdirOwner(target, stack); err != nil {
				return err
			} else if previous != nil && !previous.CreatedAt.IsZero() {
				metadata.CreatedAt = previous.CreatedAt
			}
			metadata.Source = downloader.RedactSource(spec.Uri)
			metadata.SourceURI = downloader.RedactSource(metadata.SourceURI)
			metadata.SourceResolved = downloader.RedactSource(metadata.SourceResolved)
			metadata.ComponentType = cfg.AnsibleComponentType
			metadata.SourceSelection = sourceSelection(spec)
			if metadata.SourceSelection == "" {
				// Unknown selectors are allowed in isolated workdirs, but cannot be reused.
				metadata.SourceSelection = "unverifiable"
			}
			return workdir.WriteMetadata(stage, metadata)
		}
	}
}

// Publish the pre-copy stamp with its owner in the same locked rollback journal.
// A publisher returning late must never update a newer owner's metadata.
func stageRuntimeOwner(stage string, target *Target, stack string, snapshot sourceSnapshot, receipt *downloader.ResolvedArtifact) error {
	instance := target.Instance
	if instance == "" {
		instance = target.Component
	}
	metadata := buildStampedWorkdirMetadata(stage, instance, stack, snapshot, receipt)
	metadata.ComponentType = cfg.TerraformComponentType
	if prior, err := workdir.ReadMetadata(target.Dir); err == nil && prior != nil && !prior.CreatedAt.IsZero() {
		metadata.CreatedAt = prior.CreatedAt
	}
	return workdir.WriteMetadata(stage, metadata)
}
