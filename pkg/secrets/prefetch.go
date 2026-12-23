package secrets

import (
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/secrets/providers"
)

// PrefetchFilter returns the `!secret` expression YAML function evaluation would run for a string
// value, or false when evaluation would not run it (a literal, a skipped function, or one the
// policy gate denies). The caller that evaluates the values supplies it, so a prefetch reads only
// what evaluation would read.
type PrefetchFilter func(value string) (expression string, ok bool)

// Prefetch loads, in one request per store, every declared secret that `!secret` references
// in section, for backends that can batch (providers.Prefetcher backed by a
// store.BatchResolver). The values go into the backend's cache, and the `!secret` lookups that
// follow read from it through the usual path, which still masks values and reports errors.
//
// It is best effort and never fails: a secret that cannot be prefetched is resolved on its own
// later, with today's error. It does nothing on inspection commands (SecretsMaskOnly), so they
// still make no backend requests. Declarations come from stackInfo.ComponentSection, the same
// source Resolve uses. Only the values filter accepts are prefetched; without a filter, nothing is.
func Prefetch(atmosConfig *schema.AtmosConfiguration, section map[string]any, stack string, stackInfo *schema.ConfigAndStacksInfo, filter PrefetchFilter) {
	defer perf.Track(atmosConfig, "secrets.Prefetch")()

	if stackInfo == nil || stackInfo.SecretsMaskOnly || filter == nil {
		return
	}
	// Without declarations there is nothing to batch, so skip walking the section.
	declared := ExtractDeclarations(stackInfo.ComponentSection)
	if len(declared) == 0 {
		return
	}
	names := map[string]bool{}
	collectSecretNames(section, filter, names)
	req := providerRequest{
		atmosConfig: atmosConfig,
		section:     stackInfo.ComponentSection,
		stack:       stack,
		component:   componentName(stackInfo),
	}
	prefetchDeclared(&req, pickDeclarations(declared, sortedKeys(names)), sendValuePrefetch)
}

// Prefetch loads the named secrets in one request per store that can batch, so the Get calls
// that follow are served from the backend's cache. It is best effort, like the package-level
// Prefetch.
func (s *Service) Prefetch(names []string) {
	defer perf.Track(s.atmosConfig, "secrets.Service.Prefetch")()

	req := s.request()
	prefetchDeclared(&req, pickDeclarations(ExtractDeclarations(s.componentSection), names), sendValuePrefetch)
}

// prefetchStatus prepares the existence checks for decls with one batch per store that
// supports it, without retrieving any value. Without verify, remote stores are not checked, so
// it does nothing.
func (s *Service) prefetchStatus(decls []Declaration, verify bool) {
	if !verify {
		return
	}
	req := s.request()
	prefetchDeclared(&req, decls, sendStatusPrefetch)
}

// pickDeclarations returns the declarations of names, in order, leaving out undeclared names.
func pickDeclarations(declared map[string]Declaration, names []string) []Declaration {
	decls := make([]Declaration, 0, len(names))
	for _, name := range names {
		if decl, ok := declared[name]; ok {
			decls = append(decls, decl)
		}
	}
	return decls
}

// prefetchBatch is the coordinates to prefetch from one backend.
type prefetchBatch struct {
	provider providers.Provider
	coords   []providers.Coordinate
}

// prefetchSender sends one store's batch if its provider supports the capability; otherwise it
// does nothing.
type prefetchSender func(provider providers.Provider, coords []providers.Coordinate) error

// sendValuePrefetch loads values for a provider that implements providers.Prefetcher.
func sendValuePrefetch(provider providers.Provider, coords []providers.Coordinate) error {
	if p, ok := provider.(providers.Prefetcher); ok {
		return p.Prefetch(coords)
	}
	return nil
}

// sendStatusPrefetch prepares existence checks for a provider that implements
// providers.StatusPrefetcher. It never retrieves values.
func sendStatusPrefetch(provider providers.Provider, coords []providers.Coordinate) error {
	if p, ok := provider.(providers.StatusPrefetcher); ok {
		return p.PrefetchStatus(coords)
	}
	return nil
}

// prefetchDeclared groups decls by store and sends one batch per store with send. Failures are
// only logged: the lookups that follow report them.
func prefetchDeclared(req *providerRequest, decls []Declaration, send prefetchSender) {
	backends, batches := groupPrefetchBatches(req, decls)
	for _, backend := range backends {
		batch := batches[backend]
		if batch == nil || len(batch.coords) == 0 {
			continue
		}
		if err := send(batch.provider, batch.coords); err != nil {
			log.Debug("Secret prefetch failed; secrets will be looked up one at a time", "store", backend, "error", err)
		}
	}
}

// groupPrefetchBatches returns the stores in first-use order and the coordinates to prefetch
// from each. Declarations that are scope-conflicting, SOPS-backed or selector-backed are
// skipped; their lookup reports or resolves them as it does today. A store whose provider cannot
// be built maps to nil.
func groupPrefetchBatches(req *providerRequest, decls []Declaration) ([]string, map[string]*prefetchBatch) {
	batches := map[string]*prefetchBatch{}
	var backends []string
	for i := range decls {
		decl := &decls[i]
		if !prefetchable(decl) {
			continue
		}
		batch, seen := batches[decl.BackendName]
		if !seen {
			batch = newPrefetchBatch(req, decl)
			batches[decl.BackendName] = batch
			backends = append(backends, decl.BackendName)
		}
		if batch == nil {
			continue
		}
		if coord := coordinateForDeclaration(decl, req.stack, req.component); batch.provider.SupportsScope(coord.Scope) {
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
// cannot be built.
func newPrefetchBatch(req *providerRequest, decl *Declaration) *prefetchBatch {
	provider, err := req.provider(decl)
	if err != nil {
		return nil
	}
	return &prefetchBatch{provider: provider}
}

// collectSecretNames adds the name of every `!secret` expression in value that filter accepts to
// names. Strings that do not parse are ignored; their own `!secret` evaluation reports the error.
func collectSecretNames(value any, filter PrefetchFilter, names map[string]bool) {
	switch v := value.(type) {
	case string:
		expression, ok := filter(v)
		if !ok {
			return
		}
		if name, _, err := parseSecretArgs(expression); err == nil {
			names[name] = true
		}
	case map[string]any:
		for _, item := range v {
			collectSecretNames(item, filter, names)
		}
	case []any:
		for _, item := range v {
			collectSecretNames(item, filter, names)
		}
	}
}
