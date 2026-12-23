package secrets

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

// recordingStore is an in-memory store that counts reads, keyed by "stack/component/key".
type recordingStore struct {
	values map[string]any
	gets   []string
}

func (s *recordingStore) Set(_, _, _ string, _ any) error { return nil }

func (s *recordingStore) Get(stack, component, key string) (any, error) {
	k := stack + "/" + component + "/" + key
	s.gets = append(s.gets, k)
	if v, ok := s.values[k]; ok {
		return v, nil
	}
	return nil, errors.New("not found")
}

func (s *recordingStore) GetKey(key string) (any, error) { return s.Get("", "", key) }

// batchStore adds store.BatchResolver to recordingStore and records each Prefetch call.
type batchStore struct {
	recordingStore
	prefetches  [][]store.KeyRef
	prefetchErr error
}

func (s *batchStore) Prefetch(refs []store.KeyRef) error {
	s.prefetches = append(s.prefetches, append([]store.KeyRef(nil), refs...))
	return s.prefetchErr
}

var _ store.BatchResolver = (*batchStore)(nil)

func storeDecl(storeName string, extra ...string) map[string]any {
	decl := map[string]any{"store": storeName}
	for i := 0; i+1 < len(extra); i += 2 {
		decl[extra[i]] = extra[i+1]
	}
	return decl
}

// newPrefetchConfig declares two batching stores (op-a, op-b) and one that cannot batch (ssm).
func newPrefetchConfig() (*schema.AtmosConfiguration, *batchStore, *batchStore, *recordingStore) {
	opA := &batchStore{recordingStore: recordingStore{values: map[string]any{}}}
	opB := &batchStore{recordingStore: recordingStore{values: map[string]any{}}}
	ssm := &recordingStore{values: map[string]any{}}
	cfg := &schema.AtmosConfiguration{
		StoresConfig: store.StoresConfig{
			"op-a": store.StoreConfig{Kind: store.KindOnePassword, Secret: true},
			"op-b": store.StoreConfig{Kind: store.KindOnePassword, Secret: true},
			"ssm":  store.StoreConfig{Type: "aws-ssm-parameter-store", Secret: true},
		},
		Stores: store.StoreRegistry{"op-a": opA, "op-b": opB, "ssm": ssm},
	}
	return cfg, opA, opB, ssm
}

// acceptSecrets stands in for the YAML walker's filter: it accepts every `!secret` string,
// tagged or encoded.
func acceptSecrets(value string) (string, bool) {
	if source, tagged := yamlsource.Decode(value); tagged {
		value = source.Expression()
	}
	return value, strings.HasPrefix(value, "!secret ")
}

func prefetchSection(vars map[string]any) map[string]any {
	return map[string]any{"secrets": map[string]any{"vars": vars}}
}

func TestPrefetch_GroupsByStoreOncePerStore(t *testing.T) {
	cfg, opA, opB, ssm := newPrefetchConfig()
	section := prefetchSection(map[string]any{
		"API_KEY": storeDecl("op-a", "reference", "op://Shared/Datadog/api_key"),
		"APP_KEY": storeDecl("op-a", "reference", "op://Shared/Datadog/app_key"),
		"DB_PASS": storeDecl("op-b", "reference", "op://Shared/Postgres/password"),
		"SSM_KEY": storeDecl("ssm"),
		"UNUSED":  storeDecl("op-a", "reference", "op://Shared/Unused/key"),
	})
	info := &schema.ConfigAndStacksInfo{Stack: "dev", Component: "api", ComponentSection: section}
	walked := map[string]any{
		"vars": map[string]any{
			"api_key":  "!secret API_KEY",
			"again":    "!secret API_KEY | default \"x\"",
			"app_key":  "!secret APP_KEY | path \".token\"",
			"list":     []any{"!secret DB_PASS", 42},
			"ssm":      "!secret SSM_KEY",
			"literal":  "not a !secret",
			"typo":     "!secret NOT_DECLARED",
			"malform":  "!secret",
			"tagLooks": "!secretive value",
		},
	}

	Prefetch(cfg, walked, "dev", info, acceptSecrets)

	require.Len(t, opA.prefetches, 1, "one request for op-a")
	assert.Equal(t, []store.KeyRef{
		{Stack: "dev", Component: "api", Key: "op://Shared/Datadog/api_key"},
		{Stack: "dev", Component: "api", Key: "op://Shared/Datadog/app_key"},
	}, opA.prefetches[0], "deduped, declared-and-used secrets only")
	require.Len(t, opB.prefetches, 1)
	assert.Equal(t, []store.KeyRef{{Stack: "dev", Component: "api", Key: "op://Shared/Postgres/password"}}, opB.prefetches[0])
	assert.Empty(t, ssm.gets, "a store without batching is not read during prefetch")
	assert.Empty(t, opA.gets, "prefetch never reads values through Get")
}

func TestPrefetch_HonorsScope(t *testing.T) {
	cfg, opA, _, _ := newPrefetchConfig()
	section := prefetchSection(map[string]any{
		"STACK_KEY":  storeDecl("op-a", "reference", "op://S/stack/k", "scope", "stack"),
		"GLOBAL_KEY": storeDecl("op-a", "reference", "op://S/global/k", "scope", "global"),
	})
	info := &schema.ConfigAndStacksInfo{Stack: "dev", Component: "api", ComponentSection: section}

	Prefetch(cfg, map[string]any{"a": "!secret STACK_KEY", "b": "!secret GLOBAL_KEY"}, "dev", info, acceptSecrets)

	require.Len(t, opA.prefetches, 1)
	assert.Equal(t, []store.KeyRef{
		{Key: "op://S/global/k"},
		{Stack: "dev", Key: "op://S/stack/k"},
	}, opA.prefetches[0])
}

func TestPrefetch_DoesNothingWithoutRetrieval(t *testing.T) {
	section := prefetchSection(map[string]any{"API_KEY": storeDecl("op-a", "reference", "op://S/i/f")})
	walked := map[string]any{"v": "!secret API_KEY"}

	t.Run("mask-only inspection", func(t *testing.T) {
		cfg, opA, _, _ := newPrefetchConfig()
		Prefetch(cfg, walked, "dev", &schema.ConfigAndStacksInfo{ComponentSection: section, SecretsMaskOnly: true}, acceptSecrets)
		assert.Empty(t, opA.prefetches)
	})
	t.Run("no stack info", func(t *testing.T) {
		cfg, opA, _, _ := newPrefetchConfig()
		Prefetch(cfg, walked, "dev", nil, acceptSecrets)
		assert.Empty(t, opA.prefetches)
	})
	t.Run("no secret functions", func(t *testing.T) {
		cfg, opA, _, _ := newPrefetchConfig()
		Prefetch(cfg, map[string]any{"v": "plain"}, "dev", &schema.ConfigAndStacksInfo{ComponentSection: section}, acceptSecrets)
		assert.Empty(t, opA.prefetches)
	})
}

func TestPrefetch_SkipsSelectorAndSopsDeclarations(t *testing.T) {
	cfg, opA, _, _ := newPrefetchConfig()
	section := prefetchSection(map[string]any{
		"SELECTED": storeDecl("!aws.cloudformation.output stack output", "reference", "op://S/i/f"),
		"SOPS_KEY": map[string]any{"sops": "local"},
	})
	info := &schema.ConfigAndStacksInfo{Stack: "dev", ComponentSection: section}

	Prefetch(cfg, map[string]any{"a": "!secret SELECTED", "b": "!secret SOPS_KEY"}, "dev", info, acceptSecrets)

	assert.Empty(t, opA.prefetches)
}

func TestPrefetch_ReadsEncodedTags(t *testing.T) {
	cfg, opA, _, _ := newPrefetchConfig()
	section := prefetchSection(map[string]any{"API_KEY": storeDecl("op-a", "reference", "op://S/i/f")})
	info := &schema.ConfigAndStacksInfo{Stack: "dev", Component: "api", ComponentSection: section}
	encoded := (yamlsource.Source{Tag: "!secret", Argument: "API_KEY", File: "stack.yaml", Line: 3}).Encode()

	Prefetch(cfg, map[string]any{"v": encoded}, "dev", info, acceptSecrets)

	require.Len(t, opA.prefetches, 1)
	assert.Equal(t, "op://S/i/f", opA.prefetches[0][0].Key)
}

func TestPrefetch_FailureLeavesResolveUnchanged(t *testing.T) {
	require.NoError(t, iolib.Initialize())
	cfg, opA, _, _ := newPrefetchConfig()
	opA.prefetchErr = errors.New("rate limited")
	opA.values["dev/api/op://S/i/f"] = "prefetch-fallback-value"
	section := prefetchSection(map[string]any{"API_KEY": storeDecl("op-a", "reference", "op://S/i/f")})
	info := &schema.ConfigAndStacksInfo{Stack: "dev", Component: "api", ComponentSection: section}

	Prefetch(cfg, map[string]any{"v": "!secret API_KEY"}, "dev", info, acceptSecrets)
	require.Len(t, opA.prefetches, 1)

	got, err := Resolve(cfg, "!secret API_KEY", "dev", info)
	require.NoError(t, err)
	assert.Equal(t, "prefetch-fallback-value", got)
	assert.NotContains(t, iolib.GetContext().Masker().Mask("value=prefetch-fallback-value"), "prefetch-fallback-value",
		"values read after a prefetch are still registered with the masker")
}

func TestService_Prefetch(t *testing.T) {
	cfg, opA, _, ssm := newPrefetchConfig()
	section := prefetchSection(map[string]any{
		"API_KEY": storeDecl("op-a", "reference", "op://S/i/api"),
		"APP_KEY": storeDecl("op-a", "reference", "op://S/i/app"),
		"SSM_KEY": storeDecl("ssm"),
	})
	svc := NewService(cfg, "dev", "api", section)

	svc.Prefetch([]string{"API_KEY", "APP_KEY", "SSM_KEY", "UNDECLARED"})

	require.Len(t, opA.prefetches, 1)
	assert.Equal(t, []store.KeyRef{
		{Stack: "dev", Component: "api", Key: "op://S/i/api"},
		{Stack: "dev", Component: "api", Key: "op://S/i/app"},
	}, opA.prefetches[0])
	assert.Empty(t, ssm.gets)
}

// statusBatchStore adds store.BatchStatusStore to batchStore and counts Has calls.
type statusBatchStore struct {
	batchStore
	statusPrefetches [][]store.KeyRef
	has              []string
}

func (s *statusBatchStore) Has(_, _, key string) (bool, error) {
	s.has = append(s.has, key)
	return true, nil
}

func (s *statusBatchStore) PrefetchStatus(refs []store.KeyRef) error {
	s.statusPrefetches = append(s.statusPrefetches, append([]store.KeyRef(nil), refs...))
	return nil
}

var _ store.BatchStatusStore = (*statusBatchStore)(nil)

func newStatusConfig() (*schema.AtmosConfiguration, *statusBatchStore, map[string]any) {
	op := &statusBatchStore{batchStore: batchStore{recordingStore: recordingStore{values: map[string]any{}}}}
	cfg := &schema.AtmosConfiguration{
		StoresConfig: store.StoresConfig{"op": store.StoreConfig{Kind: store.KindOnePassword, Secret: true}},
		Stores:       store.StoreRegistry{"op": op},
	}
	section := prefetchSection(map[string]any{
		"API_KEY": storeDecl("op", "reference", "op://S/i/api"),
		"SHARED":  storeDecl("op", "reference", "op://S/i/shared", "scope", "stack"),
	})
	return cfg, op, section
}

func TestServiceStatus_VerifyBatchesExistenceOncePerStore(t *testing.T) {
	cfg, op, section := newStatusConfig()

	statuses := NewService(cfg, "dev", "api", section).Status(true)

	require.Len(t, statuses, 2)
	require.Len(t, op.statusPrefetches, 1, "one existence batch for the store")
	assert.Equal(t, []store.KeyRef{
		{Stack: "dev", Component: "api", Key: "op://S/i/api"},
		{Stack: "dev", Key: "op://S/i/shared"},
	}, op.statusPrefetches[0])
	assert.Equal(t, []string{"op://S/i/api", "op://S/i/shared"}, op.has)
	assert.Empty(t, op.gets, "verification never reads values")
	assert.Empty(t, op.prefetches, "verification never prefetches values")
}

func TestServiceStatus_WithoutVerifyMakesNoRequests(t *testing.T) {
	cfg, op, section := newStatusConfig()

	statuses := NewService(cfg, "dev", "api", section).Status(false)

	require.Len(t, statuses, 2)
	assert.True(t, statuses[0].Unknown)
	assert.Empty(t, op.statusPrefetches)
	assert.Empty(t, op.has)
}

func TestServiceStatus_SkipOption(t *testing.T) {
	cfg, op, section := newStatusConfig()
	skipShared := WithStatusSkip(func(d *Declaration) bool { return d.Scope == ScopeStack })

	statuses := NewService(cfg, "dev", "api", section).Status(true, skipShared)

	require.Len(t, statuses, 1)
	assert.Equal(t, "API_KEY", statuses[0].Declaration.Name)
	require.Len(t, op.statusPrefetches, 1)
	assert.Equal(t, []store.KeyRef{{Stack: "dev", Component: "api", Key: "op://S/i/api"}}, op.statusPrefetches[0],
		"a skipped secret is neither batched nor checked")
	assert.Equal(t, []string{"op://S/i/api"}, op.has)
}

func TestStatusOptions_Filter(t *testing.T) {
	decls := []Declaration{{Name: "A"}, {Name: "B"}, {Name: "C"}}
	assert.Equal(t, decls, ApplyStatusOptions().Filter(decls), "no options keeps everything")
	kept := ApplyStatusOptions(WithStatusSkip(func(d *Declaration) bool { return d.Name == "B" })).Filter(decls)
	assert.Equal(t, []Declaration{{Name: "A"}, {Name: "C"}}, kept)
}

// TestPrefetch_OnlyWhatFilterAccepts checks that the filter decides what is read: values it
// rejects are not prefetched, and without a filter nothing is.
func TestPrefetch_OnlyWhatFilterAccepts(t *testing.T) {
	section := prefetchSection(map[string]any{
		"KEPT":     storeDecl("op-a", "reference", "op://S/i/kept"),
		"REJECTED": storeDecl("op-a", "reference", "op://S/i/rejected"),
	})
	info := &schema.ConfigAndStacksInfo{Stack: "dev", Component: "api", ComponentSection: section}
	values := map[string]any{"a": "!secret KEPT", "b": "!secret REJECTED"}

	cfg, opA, _, _ := newPrefetchConfig()
	Prefetch(cfg, values, "dev", info, func(value string) (string, bool) {
		return value, value == "!secret KEPT"
	})
	require.Len(t, opA.prefetches, 1)
	require.Len(t, opA.prefetches[0], 1)
	assert.Equal(t, "op://S/i/kept", opA.prefetches[0][0].Key)

	cfg, opA, _, _ = newPrefetchConfig()
	Prefetch(cfg, values, "dev", info, nil)
	assert.Empty(t, opA.prefetches, "without a filter nothing is prefetched")
}
