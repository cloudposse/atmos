package providers

import (
	"context"
	"errors"

	"github.com/cloudposse/atmos/pkg/store"
)

// Prefetch resolves every reference that is not cached yet with one ResolveAll request and
// caches the results. A reference that fails for a reason other than not-found is left uncached,
// so a later Resolve retries it alone and reports today's error.
func (c *sdkClient) Prefetch(ctx context.Context, references []string) error {
	pending := c.uncached(references)
	if len(pending) == 0 {
		return nil
	}
	api, err := c.get(ctx)
	if err != nil {
		return err
	}
	values, errs, err := api.ResolveAll(ctx, pending)
	if err != nil {
		return err
	}
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if c.cache == nil {
		c.cache = make(map[string]opResolved, len(values)+len(errs))
	}
	for ref, value := range values {
		c.cache[ref] = opResolved{value: value}
	}
	for ref, refErr := range errs {
		if errors.Is(refErr, store.ErrOnePasswordNotFound) {
			c.cache[ref] = opResolved{err: store.ErrOnePasswordNotFound}
		}
	}
	return nil
}

// uncached returns the distinct references that have no cached result, in input order. A TOTP
// reference is never returned: its value expires, so it is resolved on its own each time.
func (c *sdkClient) uncached(references []string) []string {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	seen := make(map[string]bool, len(references))
	var pending []string
	for _, ref := range references {
		if seen[ref] || isOPTOTP(ref) {
			continue
		}
		seen[ref] = true
		if _, ok := c.cache[ref]; !ok {
			pending = append(pending, ref)
		}
	}
	return pending
}

func (c *sdkClient) cached(reference string) (opResolved, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	r, ok := c.cache[reference]
	return r, ok
}

func (c *sdkClient) remember(reference string, r opResolved) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if c.cache == nil {
		c.cache = map[string]opResolved{}
	}
	c.cache[reference] = r
}

// forgetValues drops every cached result, so a write or delete is visible to the next Resolve.
// One field has several references (by title or ID, with or without its section), so dropping
// only the written reference could leave another spelling of it stale.
func (c *sdkClient) forgetValues() {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	c.cache = nil
}
