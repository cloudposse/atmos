package secrets

import (
	"sort"

	fntag "github.com/cloudposse/atmos/pkg/function/tag"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/secrets/providers"
)

// Prefetch loads, in one request per store, every declared secret that `!secret` references
// in section, for backends that can batch (providers.Prefetcher backed by a
// store.BatchResolver). The values go into the backend's cache, and the `!secret` lookups that
// follow read from it through the usual path, which still masks values and reports errors.
//
// It is best effort and never fails: a secret that cannot be prefetched is resolved on its own
// later, with today's error. It does nothing on inspection commands (SecretsMaskOnly), so they
// still make no backend requests. Declarations come from stackInfo.ComponentSection, the same
// source Resolve uses.
func Prefetch(atmosConfig *schema.AtmosConfiguration, section map[string]any, stack string, stackInfo *schema.ConfigAndStacksInfo) {
	defer perf.Track(atmosConfig, "secrets.Prefetch")()

	if stackInfo == nil || stackInfo.SecretsMaskOnly {
		return
	}
	names := map[string]bool{}
	collectSecretNames(section, names)
	if len(names) == 0 {
		return
	}
	req := providerRequest{
		atmosConfig: atmosConfig,
		section:     stackInfo.ComponentSection,
		stack:       stack,
		component:   componentName(stackInfo),
	}
	prefetchDeclared(&req, sortedNames(names))
}

// Prefetch loads the named secrets in one request per store that can batch, so the Get calls
// that follow are served from the backend's cache. It is best effort, like the package-level
// Prefetch.
func (s *Service) Prefetch(names []string) {
	defer perf.Track(s.atmosConfig, "secrets.Service.Prefetch")()

	req := providerRequest{
		atmosConfig: s.atmosConfig,
		section:     s.componentSection,
		stack:       s.stack,
		component:   s.component,
	}
	prefetchDeclared(&req, names)
}

// prefetchBatch is the coordinates to prefetch from one backend.
type prefetchBatch struct {
	provider   providers.Provider
	prefetcher providers.Prefetcher
	coords     []providers.Coordinate
}

// prefetchDeclared groups the named declarations by store and calls Prefetch once per store
// that supports it. Failures are only logged: the `!secret` lookups that follow report them.
func prefetchDeclared(req *providerRequest, names []string) {
	backends, batches := groupPrefetchBatches(req, names)
	for _, backend := range backends {
		batch := batches[backend]
		if batch == nil || len(batch.coords) == 0 {
			continue
		}
		if err := batch.prefetcher.Prefetch(batch.coords); err != nil {
			log.Debug("Secret prefetch failed; secrets will resolve one at a time", "store", backend, "error", err)
		}
	}
}

// groupPrefetchBatches returns the stores in first-use order and the coordinates to prefetch
// from each. Declarations that are undeclared, scope-conflicting, SOPS-backed or
// selector-backed are skipped; their `!secret` reports or resolves them as it does today. A
// store that cannot batch maps to nil.
func groupPrefetchBatches(req *providerRequest, names []string) ([]string, map[string]*prefetchBatch) {
	batches := map[string]*prefetchBatch{}
	var backends []string
	for _, name := range names {
		decl, ok := LookupDeclaration(req.section, name)
		if !ok || !prefetchable(&decl) {
			continue
		}
		batch, seen := batches[decl.BackendName]
		if !seen {
			batch = newPrefetchBatch(req, &decl)
			batches[decl.BackendName] = batch
			backends = append(backends, decl.BackendName)
		}
		if batch == nil {
			continue
		}
		if coord := coordinateForDeclaration(&decl, req.stack, req.component); batch.provider.SupportsScope(coord.Scope) {
			batch.coords = append(batch.coords, coord)
		}
	}
	return backends, batches
}

// prefetchable reports whether a declaration names a concrete store backend.
func prefetchable(decl *Declaration) bool {
	return decl.BackendType == BackendStore && !IsSelector(decl.BackendName) && decl.ScopeConflict() == nil
}

// newPrefetchBatch returns an empty batch for the declaration's store, or nil when the store
// cannot be built or cannot batch.
func newPrefetchBatch(req *providerRequest, decl *Declaration) *prefetchBatch {
	provider, err := req.provider(decl)
	if err != nil {
		return nil
	}
	prefetcher, ok := provider.(providers.Prefetcher)
	if !ok {
		return nil
	}
	return &prefetchBatch{provider: provider, prefetcher: prefetcher}
}

// collectSecretNames adds the name of every `!secret` expression found in value to names.
// Strings that do not parse are ignored; their own `!secret` evaluation reports the error.
func collectSecretNames(value any, names map[string]bool) {
	switch v := value.(type) {
	case string:
		// Explicit-tag editions carry the tag as an encoded source; read it as `!secret ...`.
		if source, tagged := yamlsource.Decode(v); tagged {
			v = source.Expression()
		}
		if !fntag.MatchesTag(v, secretTag) {
			return
		}
		if name, _, err := parseSecretArgs(v); err == nil {
			names[name] = true
		}
	case map[string]any:
		for _, item := range v {
			collectSecretNames(item, names)
		}
	case []any:
		for _, item := range v {
			collectSecretNames(item, names)
		}
	}
}

func sortedNames(names map[string]bool) []string {
	out := make([]string, 0, len(names))
	for name := range names {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
