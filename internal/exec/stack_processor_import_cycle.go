package exec

import (
	"fmt"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	m "github.com/cloudposse/atmos/pkg/merge"
)

// stackImportCycleError reports an import of a manifest that is already being processed higher up the
// import chain. The chain lists every manifest from the root to the repeated one.
func stackImportCycleError(mergeContext *m.MergeContext, relativeFilePath string) error {
	chain := append(activeImportChain(mergeContext), relativeFilePath)
	return errUtils.Build(fmt.Errorf("%w: %s", errUtils.ErrStackImportCycle, strings.Join(chain, " -> "))).
		WithHintf("Remove the import of `%s` from one of the manifests in the chain, or move the shared configuration into a manifest that none of them imports back.", relativeFilePath).
		WithContext("file", relativeFilePath).
		Err()
}

// activeImportChain returns the manifests being processed, from the root to the current one. It follows the
// parent contexts rather than ImportChain, to which provenance tracking also adds the imports an importer has
// already finished, such as an earlier sibling of the current manifest.
func activeImportChain(mergeContext *m.MergeContext) []string {
	var chain []string
	for current := mergeContext; current != nil; current = current.ParentContext {
		if current.CurrentFile != "" {
			chain = append(chain, current.CurrentFile)
		}
	}
	slices.Reverse(chain)
	return chain
}
