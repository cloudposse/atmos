package artifact

import (
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// testChecker is a simple EnvironmentChecker for testing.
type testChecker struct {
	available bool
}

func (c *testChecker) IsAvailable(_ context.Context) bool {
	return c.available
}

// testBackend is a minimal Backend implementation for testing.
type testBackend struct {
	name string
}

func (s *testBackend) Name() string { return s.name }
func (s *testBackend) Upload(_ context.Context, _ string, _ io.Reader, _ int64, _ *Metadata) error {
	return nil
}

func (s *testBackend) Download(_ context.Context, _ string) (io.ReadCloser, *Metadata, error) {
	return nil, nil, nil
}
func (s *testBackend) Delete(_ context.Context, _ string) error { return nil }

//nolint:gocritic // Query is passed by value to satisfy the Backend interface.
func (s *testBackend) List(_ context.Context, _ Query) ([]ArtifactInfo, error) { return nil, nil }

func (s *testBackend) Exists(_ context.Context, _ string) (bool, error) { return false, nil }

func (s *testBackend) GetMetadata(_ context.Context, _ string) (*Metadata, error) { return nil, nil }

func setupTestRegistry(t *testing.T, storeNames ...string) func() {
	t.Helper()
	registryMu.Lock()
	oldFactories := factories
	factories = make(map[string]BackendFactory)
	registryMu.Unlock()

	for _, name := range storeNames {
		n := name
		Register(n, func(opts StoreOptions) (Backend, error) {
			return &testBackend{name: n}, nil
		})
	}

	return func() {
		registryMu.Lock()
		factories = oldFactories
		registryMu.Unlock()
	}
}

func TestSelectStoreExplicitOverride(t *testing.T) {
	cleanup := setupTestRegistry(t, "aws/s3", "google/gcs")
	defer cleanup()

	stores := map[string]StoreOptions{
		"my-s3":  {Type: "aws/s3"},
		"my-gcs": {Type: "google/gcs"},
	}

	store, err := SelectStore(context.Background(), []string{"my-gcs", "my-s3"}, stores, nil, "my-s3", nil)
	require.NoError(t, err)
	assert.Equal(t, "aws/s3", store.Name())
}

func TestSelectStorePrioritySelection(t *testing.T) {
	cleanup := setupTestRegistry(t, "aws/s3", "google/gcs")
	defer cleanup()

	stores := map[string]StoreOptions{
		"primary":  {Type: "aws/s3"},
		"fallback": {Type: "google/gcs"},
	}
	checkers := map[string]EnvironmentChecker{
		"primary":  &testChecker{available: false},
		"fallback": &testChecker{available: true},
	}

	store, err := SelectStore(context.Background(), []string{"primary", "fallback"}, stores, checkers, "", nil)
	require.NoError(t, err)
	assert.Equal(t, "google/gcs", store.Name())
}

func TestSelectStorePriorityFirstAvailable(t *testing.T) {
	cleanup := setupTestRegistry(t, "aws/s3", "google/gcs")
	defer cleanup()

	stores := map[string]StoreOptions{
		"primary":  {Type: "aws/s3"},
		"fallback": {Type: "google/gcs"},
	}
	checkers := map[string]EnvironmentChecker{
		"primary":  &testChecker{available: true},
		"fallback": &testChecker{available: true},
	}

	store, err := SelectStore(context.Background(), []string{"primary", "fallback"}, stores, checkers, "", nil)
	require.NoError(t, err)
	assert.Equal(t, "aws/s3", store.Name())
}

func TestSelectStoreNoAvailableStore(t *testing.T) {
	cleanup := setupTestRegistry(t, "aws/s3")
	defer cleanup()

	stores := map[string]StoreOptions{
		"primary": {Type: "aws/s3"},
	}
	checkers := map[string]EnvironmentChecker{
		"primary": &testChecker{available: false},
	}

	_, err := SelectStore(context.Background(), []string{"primary"}, stores, checkers, "", nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrArtifactStoreNotFound)
}

func TestSelectStoreExplicitNotConfigured(t *testing.T) {
	stores := map[string]StoreOptions{}

	_, err := SelectStore(context.Background(), nil, stores, nil, "nonexistent", nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrArtifactStoreNotFound)
}

func TestSelectStoreNoCheckerMeansAvailable(t *testing.T) {
	cleanup := setupTestRegistry(t, "aws/s3")
	defer cleanup()

	stores := map[string]StoreOptions{
		"primary": {Type: "aws/s3"},
	}

	// No checkers — store should be considered available.
	store, err := SelectStore(context.Background(), []string{"primary"}, stores, nil, "", nil)
	require.NoError(t, err)
	assert.Equal(t, "aws/s3", store.Name())
}

func TestSelectStoreName(t *testing.T) {
	stores := map[string]StoreOptions{
		"primary":  {Type: "local/dir"},
		"fallback": {Type: "local/dir"},
	}
	unavailable := map[string]EnvironmentChecker{"primary": &testChecker{available: false}}

	t.Run("explicit override", func(t *testing.T) {
		name, err := SelectStoreName(context.Background(), []string{"primary"}, stores, unavailable, "fallback")
		require.NoError(t, err)
		assert.Equal(t, "fallback", name)
	})

	t.Run("first available priority entry", func(t *testing.T) {
		name, err := SelectStoreName(context.Background(), []string{"missing", "primary", "fallback"}, stores, unavailable, "")
		require.NoError(t, err)
		assert.Equal(t, "fallback", name)
	})

	t.Run("unknown override", func(t *testing.T) {
		_, err := SelectStoreName(context.Background(), nil, stores, nil, "nonexistent")
		assert.ErrorIs(t, err, errUtils.ErrArtifactStoreNotFound)
	})

	t.Run("exhausted priority", func(t *testing.T) {
		_, err := SelectStoreName(context.Background(), []string{"primary"}, stores, unavailable, "")
		assert.ErrorIs(t, err, errUtils.ErrArtifactStoreNotFound)
	})
}
