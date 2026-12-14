package exec

import (
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	m "github.com/cloudposse/atmos/pkg/merge"
)

// stackImportCycleError reports an import of a manifest that is already being processed higher up the
// import chain. The chain lists every manifest from the root to the repeated one.
func stackImportCycleError(mergeContext *m.MergeContext, relativeFilePath string) error {
	chain := append(append([]string{}, mergeContext.ImportChain...), relativeFilePath)
	return errUtils.Build(fmt.Errorf("%w: %s", errUtils.ErrStackImportCycle, strings.Join(chain, " -> "))).
		WithHintf("Remove the import of `%s` from one of the manifests in the chain, or move the shared configuration into a manifest that none of them imports back.", relativeFilePath).
		WithContext("file", relativeFilePath).
		Err()
}
