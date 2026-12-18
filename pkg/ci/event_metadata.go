package ci

import (
	"github.com/cloudposse/atmos/pkg/perf"
)

// LookupEventMetadata returns the CI event metadata of p without resolving a comparison base.
// A provider that implements EventMetadataReader is read directly, which runs no git operations.
// Any other provider falls back to ResolveBase and keeps only the metadata. It returns nil, nil
// when the provider has no metadata for the event.
func LookupEventMetadata(p Provider) (*EventMetadata, error) {
	defer perf.Track(nil, "ci.LookupEventMetadata")()

	if p == nil {
		return nil, nil
	}
	if reader, ok := p.(EventMetadataReader); ok {
		return reader.EventMetadata()
	}
	resolution, err := p.ResolveBase()
	if err != nil || resolution == nil {
		return nil, err
	}
	return &EventMetadata{HeadSHA: resolution.HeadSHA}, nil
}
