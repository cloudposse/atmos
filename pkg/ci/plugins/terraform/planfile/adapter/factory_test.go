package adapter

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ci/artifact"
	"github.com/cloudposse/atmos/pkg/ci/plugins/terraform/planfile"
)

// errStoreUnavailable stands in for a backend that cannot initialize in the
// current environment (e.g. GitHub Artifacts without a runtime token).
var errStoreUnavailable = errors.New("backend unavailable")

// stubBackends installs a backend factory that succeeds only for the listed types
// and records the options each attempt was made with.
func stubBackends(t *testing.T, available ...string) *[]planfile.StoreOptions {
	t.Helper()

	ctrl := gomock.NewController(t)
	attempts := &[]planfile.StoreOptions{}
	original := newBackend
	newBackend = func(opts artifact.StoreOptions) (artifact.Store, error) {
		*attempts = append(*attempts, opts)
		for _, storeType := range available {
			if opts.Type == storeType {
				// The generated mock reports the store type as its name so tests can
				// observe which candidate won.
				backend := artifact.NewMockStore(ctrl)
				backend.EXPECT().Name().Return(opts.Type).AnyTimes()
				return backend, nil
			}
		}
		return nil, errStoreUnavailable
	}
	t.Cleanup(func() { newBackend = original })

	return attempts
}

func candidate(name, storeType string, source planfile.StoreSource) planfile.StoreCandidate {
	return planfile.StoreCandidate{
		Name:    name,
		Source:  source,
		Options: planfile.StoreOptions{Type: storeType, Options: map[string]any{}},
	}
}

func TestNewStoreFromCandidates(t *testing.T) {
	t.Run("uses the first candidate that initializes", func(t *testing.T) {
		attempts := stubBackends(t, planfile.LocalStoreType)

		candidates := []planfile.StoreCandidate{
			candidate("github", planfile.GitHubStoreType, planfile.StoreSourcePriority),
			candidate("s3", planfile.S3StoreType, planfile.StoreSourcePriority),
			candidate("local", planfile.LocalStoreType, planfile.StoreSourcePriority),
		}

		store, selected, err := NewStoreFromCandidates(candidates, nil)
		require.NoError(t, err)
		assert.Equal(t, planfile.LocalStoreType, store.Name())
		assert.Equal(t, "local", selected.Name)
		assert.Equal(t, planfile.StoreSourcePriority, selected.Source)

		// Every earlier candidate was attempted, in order.
		require.Len(t, *attempts, 3)
		assert.Equal(t, planfile.GitHubStoreType, (*attempts)[0].Type)
		assert.Equal(t, planfile.LocalStoreType, (*attempts)[2].Type)
	})

	t.Run("stops at the first success without trying later candidates", func(t *testing.T) {
		attempts := stubBackends(t, planfile.S3StoreType, planfile.LocalStoreType)

		candidates := []planfile.StoreCandidate{
			candidate("s3", planfile.S3StoreType, planfile.StoreSourcePriority),
			candidate("local", planfile.LocalStoreType, planfile.StoreSourcePriority),
		}

		store, selected, err := NewStoreFromCandidates(candidates, nil)
		require.NoError(t, err)
		assert.Equal(t, planfile.S3StoreType, store.Name())
		assert.Equal(t, "s3", selected.Name)
		require.Len(t, *attempts, 1)
		assert.Equal(t, planfile.S3StoreType, (*attempts)[0].Type)
	})

	t.Run("joins the failures when no candidate initializes", func(t *testing.T) {
		stubBackends(t)

		candidates := []planfile.StoreCandidate{
			candidate("github", planfile.GitHubStoreType, planfile.StoreSourcePriority),
			candidate("s3", planfile.S3StoreType, planfile.StoreSourcePriority),
		}

		store, selected, err := NewStoreFromCandidates(candidates, nil)
		require.Error(t, err)
		assert.Nil(t, store)
		assert.Empty(t, selected.Name)
		require.ErrorIs(t, err, errUtils.ErrPlanfileStoreUnavailable)
		require.ErrorIs(t, err, errStoreUnavailable)
		// Both attempts are described so the user can see why each was rejected.
		assert.Contains(t, err.Error(), "github (github/artifacts)")
		assert.Contains(t, err.Error(), "s3 (aws/s3)")
	})

	t.Run("no candidates is an error", func(t *testing.T) {
		stubBackends(t, planfile.LocalStoreType)

		store, _, err := NewStoreFromCandidates(nil, nil)
		require.ErrorIs(t, err, errUtils.ErrPlanfileStoreUnavailable)
		assert.Nil(t, store)
	})

	t.Run("decorator is applied to the constructed options", func(t *testing.T) {
		attempts := stubBackends(t, planfile.S3StoreType)

		candidates := []planfile.StoreCandidate{candidate("s3", planfile.S3StoreType, planfile.StoreSourceDefault)}

		_, selected, err := NewStoreFromCandidates(candidates, func(_ planfile.StoreSource, opts *planfile.StoreOptions) error {
			opts.Identity = "core-gbl-root-admin"
			return nil
		})
		require.NoError(t, err)
		require.Len(t, *attempts, 1)
		assert.Equal(t, "core-gbl-root-admin", (*attempts)[0].Identity)
		// The returned candidate reflects the decorated options.
		assert.Equal(t, "core-gbl-root-admin", selected.Options.Identity)
	})

	t.Run("decorator does not mutate the caller's candidates", func(t *testing.T) {
		stubBackends(t, planfile.S3StoreType)

		candidates := []planfile.StoreCandidate{candidate("s3", planfile.S3StoreType, planfile.StoreSourceDefault)}

		_, _, err := NewStoreFromCandidates(candidates, func(_ planfile.StoreSource, opts *planfile.StoreOptions) error {
			opts.Identity = "core-gbl-root-admin"
			return nil
		})
		require.NoError(t, err)
		assert.Empty(t, candidates[0].Options.Identity)
	})

	t.Run("decorator error skips the candidate for the next one", func(t *testing.T) {
		attempts := stubBackends(t, planfile.S3StoreType, planfile.LocalStoreType)

		candidates := []planfile.StoreCandidate{
			candidate("s3", planfile.S3StoreType, planfile.StoreSourcePriority),
			candidate("plans", planfile.LocalStoreType, planfile.StoreSourcePriority),
		}

		var sources []planfile.StoreSource
		store, selected, err := NewStoreFromCandidates(candidates, func(source planfile.StoreSource, opts *planfile.StoreOptions) error {
			sources = append(sources, source)
			if opts.Type == planfile.S3StoreType {
				return errStoreUnavailable
			}
			return nil
		})
		require.NoError(t, err)
		assert.Equal(t, planfile.LocalStoreType, store.Name())
		assert.Equal(t, "plans", selected.Name)
		// The rejected candidate never reaches the backend constructor.
		require.Len(t, *attempts, 1)
		assert.Equal(t, planfile.LocalStoreType, (*attempts)[0].Type)
		assert.Equal(t, []planfile.StoreSource{planfile.StoreSourcePriority, planfile.StoreSourcePriority}, sources)
	})

	t.Run("decorator error on every candidate is reported", func(t *testing.T) {
		stubBackends(t, planfile.S3StoreType)

		candidates := []planfile.StoreCandidate{candidate("s3", planfile.S3StoreType, planfile.StoreSourcePriority)}

		store, _, err := NewStoreFromCandidates(candidates, func(planfile.StoreSource, *planfile.StoreOptions) error {
			return errStoreUnavailable
		})
		require.ErrorIs(t, err, errUtils.ErrPlanfileStoreUnavailable)
		require.ErrorIs(t, err, errStoreUnavailable)
		assert.Nil(t, store)
	})

	t.Run("decorator does not mutate the caller's options map", func(t *testing.T) {
		attempts := stubBackends(t, planfile.S3StoreType)

		candidates := []planfile.StoreCandidate{candidate("s3", planfile.S3StoreType, planfile.StoreSourceDefault)}
		candidates[0].Options.Options["bucket"] = "original"

		_, selected, err := NewStoreFromCandidates(candidates, func(_ planfile.StoreSource, opts *planfile.StoreOptions) error {
			opts.Options["bucket"] = "decorated"
			opts.Options["region"] = "us-east-1"
			return nil
		})
		require.NoError(t, err)
		require.Len(t, *attempts, 1)
		assert.Equal(t, "decorated", (*attempts)[0].Options["bucket"])
		assert.Equal(t, "decorated", selected.Options.Options["bucket"])
		// The caller-owned map is untouched.
		assert.Equal(t, map[string]any{"bucket": "original"}, candidates[0].Options.Options)
	})
}
