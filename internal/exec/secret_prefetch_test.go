package exec

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/secrets"
	"github.com/cloudposse/atmos/pkg/store"
	tfoutput "github.com/cloudposse/atmos/pkg/terraform/output"
)

// batchingSecretStore behaves like the 1Password service-account client: Prefetch loads many
// keys in one request into a cache, and Get makes a request only for a key that is not cached.
type batchingSecretStore struct {
	mu       sync.Mutex
	values   map[string]string
	cache    map[string]string
	batches  [][]store.KeyRef
	requests int
}

func (s *batchingSecretStore) Set(_, _, _ string, _ any) error { return nil }

func (s *batchingSecretStore) GetKey(key string) (any, error) { return s.Get("", "", key) }

func (s *batchingSecretStore) Get(_, _, key string) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.cache[key]; ok {
		return v, nil
	}
	s.requests++
	if v, ok := s.values[key]; ok {
		return v, nil
	}
	return nil, errors.New("1Password reference not found")
}

func (s *batchingSecretStore) Prefetch(refs []store.KeyRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests++
	s.batches = append(s.batches, refs)
	for _, ref := range refs {
		if v, ok := s.values[ref.Key]; ok {
			s.cache[ref.Key] = v
		}
	}
	return nil
}

var _ store.BatchResolver = (*batchingSecretStore)(nil)

const (
	prefetchDDKey  = "synthetic-dd-key-4b1e"
	prefetchAppKey = "synthetic-app-key-9c2d"
	prefetchDBPass = "synthetic-db-pass-7a3f"
)

// setupSecretPrefetch loads a stack whose component uses three secrets from one batching store,
// one of them twice, plus one whose field is missing.
func setupSecretPrefetch(t *testing.T) (*schema.AtmosConfiguration, *batchingSecretStore) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"atmos.yaml": `base_path: "."
components:
  terraform:
    base_path: components/terraform
stacks:
  base_path: stacks
  included_paths: ["**/*"]
settings:
  terminal:
    mask:
      enabled: true
`,
		"components/terraform/app/main.tf": "",
		"stacks/dev.yaml": `components:
  terraform:
    app:
      secrets:
        vars:
          DD_KEY:
            store: op
            reference: op://Shared/Datadog/api_key
          APP_KEY:
            store: op
            reference: op://Shared/Datadog/app_key
          DB_PASS:
            store: op
            reference: op://Shared/Postgres/password
          MISSING:
            store: op
            reference: op://Shared/Postgres/missing
      vars:
        dd_key: !secret DD_KEY
        app_key: !secret APP_KEY
        db_pass: !secret DB_PASS
        missing: !secret MISSING | default "fallback"
      env:
        DD_API_KEY: !secret DD_KEY
`,
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
	t.Setenv("ATMOS_BASE_PATH", dir)
	t.Setenv("ATMOS_MASK", "true")
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	backend := &batchingSecretStore{
		values: map[string]string{
			"op://Shared/Datadog/api_key":   prefetchDDKey,
			"op://Shared/Datadog/app_key":   prefetchAppKey,
			"op://Shared/Postgres/password": prefetchDBPass,
		},
		cache: map[string]string{},
	}
	atmosConfig.StoresConfig = store.StoresConfig{"op": {Kind: store.KindOnePassword, Secret: true}}
	atmosConfig.Stores = store.StoreRegistry{"op": backend}
	iolib.Reset()
	require.NoError(t, iolib.Initialize())
	iolib.ApplyMaskingConfig(&iolib.Config{AtmosConfig: atmosConfig})
	t.Cleanup(func() {
		ResetStateCache()
		tfoutput.ResetOutputsCache()
		iolib.Reset()
	})
	return &atmosConfig, backend
}

// TestSecretPrefetch_ExecutionPathBatchesOncePerStore checks the path Terraform commands take:
// all of the instance's secrets are fetched in one request and each `!secret` reads the cache.
func TestSecretPrefetch_ExecutionPathBatchesOncePerStore(t *testing.T) {
	config, backend := setupSecretPrefetch(t)

	sections, err := (&componentDescriberAdapter{}).DescribeComponent(&tfoutput.DescribeComponentParams{
		AtmosConfig: config, Component: "app", Stack: "dev", ProcessTemplates: true, ProcessYamlFunctions: true,
	})
	require.NoError(t, err)

	vars := sections["vars"].(map[string]any)
	assert.Equal(t, prefetchDDKey, vars["dd_key"])
	assert.Equal(t, prefetchAppKey, vars["app_key"])
	assert.Equal(t, prefetchDBPass, vars["db_pass"])
	assert.Equal(t, "fallback", vars["missing"], "a missing field fails only its own `!secret`")
	assert.Equal(t, prefetchDDKey, sections["env"].(map[string]any)["DD_API_KEY"])

	require.Len(t, backend.batches, 1, "one batch for the instance")
	keys := make([]string, 0, len(backend.batches[0]))
	for _, ref := range backend.batches[0] {
		keys = append(keys, ref.Key)
	}
	assert.ElementsMatch(t, []string{
		"op://Shared/Datadog/api_key", "op://Shared/Datadog/app_key",
		"op://Shared/Postgres/password", "op://Shared/Postgres/missing",
	}, keys, "each reference is sent once, even when two values use it")
	// One request for the batch, plus one single lookup for the uncached missing field.
	assert.Equal(t, 2, backend.requests)

	for _, value := range []string{prefetchDDKey, prefetchAppKey, prefetchDBPass} {
		assert.Equal(t, iolib.MaskReplacement, iolib.MaskString(value), "batched values are masked")
	}
}

// TestSecretPrefetch_InspectionMakesNoRequests checks that `describe component` (masked,
// no --resolve-secrets) neither batches nor reads.
func TestSecretPrefetch_InspectionMakesNoRequests(t *testing.T) {
	config, backend := setupSecretPrefetch(t)
	executor := &DescribeComponentExec{
		IsTTYSupportForStdout:    func() bool { return false },
		initCliConfig:            func(schema.ConfigAndStacksInfo, bool) (schema.AtmosConfiguration, error) { return *config, nil },
		executeDescribeComponent: ExecuteDescribeComponent,
		printOrWriteToFile:       printOrWriteToFile,
	}
	output := filepath.Join(t.TempDir(), "description.yaml")

	err := executor.ExecuteDescribeComponentCmd(DescribeComponentParams{
		Component: "app", Stack: "dev", ProcessTemplates: true, ProcessYamlFunctions: true, Format: "yaml",
		File: output,
	})
	require.NoError(t, err)

	content, err := os.ReadFile(output)
	require.NoError(t, err)
	assert.Contains(t, string(content), iolib.MaskReplacement)
	assert.NotContains(t, string(content), prefetchDDKey)
	assert.Empty(t, backend.batches)
	assert.Zero(t, backend.requests)
}

// TestSecretPrefetch_SkippedSecretFunction checks that skipping `!secret` also skips the batch.
func TestSecretPrefetch_SkippedSecretFunction(t *testing.T) {
	config, backend := setupSecretPrefetch(t)

	_, err := (&componentDescriberAdapter{}).DescribeComponent(&tfoutput.DescribeComponentParams{
		AtmosConfig: config, Component: "app", Stack: "dev", ProcessTemplates: true,
		ProcessYamlFunctions: true, Skip: []string{"secret"},
	})
	require.NoError(t, err)
	assert.Empty(t, backend.batches)
	assert.Zero(t, backend.requests)
}

// Compile-time guard: the collector this test exercises is the public secrets entry point.
var _ = secrets.Prefetch
