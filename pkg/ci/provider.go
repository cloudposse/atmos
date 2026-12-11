package ci

import (
	"github.com/cloudposse/atmos/pkg/ci/internal/provider"
)

// Provider represents a CI/CD provider (GitHub Actions, GitLab CI, etc.).
type Provider = provider.Provider

// LabelReader is an optional CI capability for reading current review labels.
type LabelReader = provider.LabelReader

// EventMetadata is the read-only identity of the CI event that triggered the run.
type EventMetadata = provider.EventMetadata

// EventMetadataReader is an optional CI capability for reading event metadata without resolving a base.
type EventMetadataReader = provider.EventMetadataReader

// BaseResolution contains the resolved base commit for affected detection.
type BaseResolution = provider.BaseResolution

// SBOMReport is a serialized SBOM ready for publication through a CI provider.
type SBOMReport = provider.SBOMReport

// SBOMUpload identifies a CI-provider publication of an SBOM.
type SBOMUpload = provider.SBOMUpload

// SBOMUploader is an optional CI capability for publishing an SBOM.
type SBOMUploader = provider.SBOMUploader
