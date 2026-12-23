package secrets

import "github.com/cloudposse/atmos/pkg/perf"

// StatusOption configures Service.Status.
type StatusOption func(*StatusOptions)

// StatusOptions holds the settings StatusOption functions apply. It is exported so test doubles
// of Service can honor the same options.
type StatusOptions struct {
	// Skip leaves out every declaration for which it returns true.
	Skip func(*Declaration) bool
}

// WithStatusSkip leaves out every declaration for which skip returns true: it is neither
// checked nor reported. `atmos secret list` uses it to check a stack-scoped or global secret
// once, not once per component instance that inherits it.
func WithStatusSkip(skip func(*Declaration) bool) StatusOption {
	defer perf.Track(nil, "secrets.WithStatusSkip")()

	return func(o *StatusOptions) { o.Skip = skip }
}

// ApplyStatusOptions returns the settings opts describe.
func ApplyStatusOptions(opts ...StatusOption) StatusOptions {
	defer perf.Track(nil, "secrets.ApplyStatusOptions")()

	var o StatusOptions
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// Filter returns decls without the skipped declarations.
func (o StatusOptions) Filter(decls []Declaration) []Declaration {
	defer perf.Track(nil, "secrets.StatusOptions.Filter")()

	if o.Skip == nil {
		return decls
	}
	kept := make([]Declaration, 0, len(decls))
	for i := range decls {
		if !o.Skip(&decls[i]) {
			kept = append(kept, decls[i])
		}
	}
	return kept
}
