package providers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	vault "github.com/hashicorp/vault/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/store"
)

// fakeVaultKV is an in-memory VaultKVClient for testing the VaultStore logic.
type fakeVaultKV struct {
	data     map[string]map[string]any
	metadata map[string]vault.KVVersionMetadata // Metadata for the latest version, retained on soft delete.

	putErr  error // returned by Put when set.
	getErr  error // returned by Get when set.
	delErr  error // returned by Delete when set.
	metaErr error // returned by HasMetadata when set.
	listErr error // returned by List when set.

	getCalls  int // number of secret-DATA reads (Get) performed.
	metaCalls int // number of metadata reads (HasMetadata) performed.
	putCalls  int // number of writes (Put) performed.
	delCalls  int // number of deletes (Delete) performed.
	listCalls int // number of listings (List) performed.
	token     string
}

func newFakeVaultKV() *fakeVaultKV {
	return &fakeVaultKV{
		data:     make(map[string]map[string]any),
		metadata: make(map[string]vault.KVVersionMetadata),
	}
}

func (f *fakeVaultKV) SetToken(token string) {
	f.token = token
}

func (f *fakeVaultKV) Put(_ context.Context, path string, data map[string]any) error {
	f.putCalls++
	if f.putErr != nil {
		return f.putErr
	}
	f.data[path] = data
	f.metadata[path] = vault.KVVersionMetadata{Version: f.metadata[path].Version + 1}
	return nil
}

func (f *fakeVaultKV) Get(_ context.Context, path string) (map[string]any, error) {
	f.getCalls++
	if f.getErr != nil {
		return nil, f.getErr
	}
	v, ok := f.data[path]
	if !ok || !f.metadata[path].DeletionTime.IsZero() {
		return nil, nil
	}
	return v, nil
}

// HasMetadata mirrors the KV v2 metadata read: it reports existence without returning any secret
// values. Missing and soft-deleted versions surface as vault.ErrSecretNotFound.
func (f *fakeVaultKV) HasMetadata(_ context.Context, path string) error {
	f.metaCalls++
	if f.metaErr != nil {
		return f.metaErr
	}
	if _, ok := f.data[path]; !ok || !f.metadata[path].DeletionTime.IsZero() {
		return vault.ErrSecretNotFound
	}
	return nil
}

// List mirrors Vault KV v2's LIST semantics: it returns only the immediate child names under
// path (folders end in "/"), not a full recursive listing.
func (f *fakeVaultKV) List(_ context.Context, path string) ([]string, error) {
	f.listCalls++
	if f.listErr != nil {
		return nil, f.listErr
	}
	prefix := strings.TrimSuffix(path, "/") + "/"
	seen := map[string]bool{}
	var keys []string
	for k := range f.data {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		rest := strings.TrimPrefix(k, prefix)
		entry := rest
		if idx := strings.Index(rest, "/"); idx >= 0 {
			entry = rest[:idx+1]
		}
		if !seen[entry] {
			seen[entry] = true
			keys = append(keys, entry)
		}
	}
	return keys, nil
}

func (f *fakeVaultKV) Delete(_ context.Context, path string) error {
	f.delCalls++
	if f.delErr != nil {
		return f.delErr
	}
	if _, ok := f.data[path]; ok {
		metadata := f.metadata[path]
		metadata.DeletionTime = time.Now()
		f.metadata[path] = metadata
	}
	return nil
}

// newTestVaultStore builds a VaultStore wired to an in-memory KV client.
func newTestVaultStore(client VaultKVClient) *VaultStore {
	delim := "/"
	return &VaultStore{
		client:         client,
		mount:          "secret",
		stackDelimiter: &delim,
	}
}

func TestVaultStore_SetGetDeleteHas(t *testing.T) {
	fake := newFakeVaultKV()
	s := newTestVaultStore(fake)

	require.NoError(t, s.Set("prod", "api", "API_KEY", "secret-value"))

	got, err := s.Get("prod", "api", "API_KEY")
	require.NoError(t, err)
	assert.Equal(t, "secret-value", got)

	has, err := s.Has("prod", "api", "API_KEY")
	require.NoError(t, err)
	assert.True(t, has)

	require.NoError(t, s.Delete("prod", "api", "API_KEY"))

	has, err = s.Has("prod", "api", "API_KEY")
	require.NoError(t, err)
	assert.False(t, has)
}

func TestVaultStore_HTTPKVv2Integration(t *testing.T) {
	data := map[string]map[string]any{}
	deletionTimes := map[string]string{}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/secret/data/", func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/v1/secret/data/")
		switch r.Method {
		case http.MethodPut, http.MethodPost:
			var body struct {
				Data map[string]any `json:"data"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writeVaultJSON(w, http.StatusBadRequest, map[string]any{"errors": []string{"invalid json"}})
				return
			}
			data[path] = body.Data
			deletionTimes[path] = ""
			writeVaultJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"version": 1}})
		case http.MethodGet:
			value, ok := data[path]
			if !ok || deletionTimes[path] != "" {
				writeVaultJSON(w, http.StatusNotFound, map[string]any{"errors": []string{"missing secret"}})
				return
			}
			writeVaultJSON(w, http.StatusOK, map[string]any{
				"data": map[string]any{
					"data":     value,
					"metadata": map[string]any{"version": 1},
				},
			})
		case http.MethodDelete:
			deletionTimes[path] = time.Now().UTC().Format(time.RFC3339Nano)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	// Metadata endpoint backs Has(): it reports existence without returning any secret values.
	mux.HandleFunc("/v1/secret/metadata/", func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/v1/secret/metadata/")
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if _, ok := data[path]; !ok {
			writeVaultJSON(w, http.StatusNotFound, map[string]any{"errors": []string{"missing secret"}})
			return
		}
		// Note: no secret data is included, only metadata.
		writeVaultJSON(w, http.StatusOK, map[string]any{
			"data": map[string]any{
				"versions": map[string]any{"1": map[string]any{
					"deletion_time": deletionTimes[path],
					"destroyed":     false,
				}},
				"current_version": 1,
			},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	t.Setenv("VAULT_ADDR", "")
	t.Setenv("VAULT_TOKEN", "")

	prefix := "atmos"
	delim := "-"
	raw, err := NewVaultStore(&VaultStoreOptions{
		Address:        srv.URL,
		Token:          "test-token",
		Mount:          "secret",
		Prefix:         &prefix,
		StackDelimiter: &delim,
	}, "")
	require.NoError(t, err)
	s := raw.(*VaultStore)

	require.NoError(t, s.Set("plat-prod", "api", "API_KEY", "secret-value"))
	assert.Equal(t, map[string]any{vaultValueKey: "secret-value"}, data["atmos/plat/prod/api/API_KEY"])

	got, err := s.Get("plat-prod", "api", "API_KEY")
	require.NoError(t, err)
	assert.Equal(t, "secret-value", got)

	data["shared/token"] = map[string]any{vaultValueKey: "shared-token"}
	got, err = s.GetKey("shared/token")
	require.NoError(t, err)
	assert.Equal(t, "shared-token", got)

	has, err := s.Has("plat-prod", "api", "API_KEY")
	require.NoError(t, err)
	assert.True(t, has)

	require.NoError(t, s.Delete("plat-prod", "api", "API_KEY"))
	assert.Contains(t, data, "atmos/plat/prod/api/API_KEY", "soft delete retains the underlying data and metadata")
	assert.NotEmpty(t, deletionTimes["atmos/plat/prod/api/API_KEY"])

	has, err = s.Has("plat-prod", "api", "API_KEY")
	require.NoError(t, err)
	assert.False(t, has)
}

func TestVaultStore_HTTPKVv2Integration_ServerErrorWrapped(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/secret/data/prod/api/API_KEY", func(w http.ResponseWriter, _ *http.Request) {
		writeVaultJSON(w, http.StatusInternalServerError, map[string]any{"errors": []string{"boom"}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	t.Setenv("VAULT_ADDR", "")
	t.Setenv("VAULT_TOKEN", "")

	raw, err := NewVaultStore(&VaultStoreOptions{Address: srv.URL, Token: "test-token", Mount: "secret"}, "")
	require.NoError(t, err)

	_, err = raw.Get("prod", "api", "API_KEY")
	require.Error(t, err)
	assert.ErrorIs(t, err, store.ErrVaultRead)
}

func writeVaultJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func TestVaultStore_Set_Validation(t *testing.T) {
	s := newTestVaultStore(newFakeVaultKV())
	assert.ErrorIs(t, s.Set("prod", "api", "", "v"), store.ErrEmptyKey)
	assert.ErrorIs(t, s.Set("prod", "api", "k", nil), store.ErrNilValue)
}

func TestVaultStore_ImplementsInterfaces(t *testing.T) {
	var s store.Store = newTestVaultStore(newFakeVaultKV())
	_, ok := s.(store.DeletableStore)
	assert.True(t, ok)
	_, ok = s.(store.StatusStore)
	assert.True(t, ok)
}

func TestVaultStore_Get_Validation(t *testing.T) {
	s := newTestVaultStore(newFakeVaultKV())
	_, err := s.Get("prod", "api", "")
	assert.ErrorIs(t, err, store.ErrEmptyKey)
}

func TestVaultStore_Delete_Validation(t *testing.T) {
	s := newTestVaultStore(newFakeVaultKV())
	assert.ErrorIs(t, s.Delete("prod", "api", ""), store.ErrEmptyKey)
}

func TestVaultStore_KeyBuilding(t *testing.T) {
	fake := newFakeVaultKV()
	prefix := "atmos"
	delim := "-"
	s := &VaultStore{client: fake, mount: "secret", prefix: prefix, stackDelimiter: &delim}

	require.NoError(t, s.Set("plat-prod-ue1", "vpc/flow-logs", "API_KEY", "v"))
	// stack split on "-", component split on "/", joined with "/" final delimiter.
	const wantPath = "atmos/plat/prod/ue1/vpc/flow-logs/API_KEY"
	_, ok := fake.data[wantPath]
	assert.True(t, ok, "expected key %q, have %v", wantPath, fake.data)
}

func TestVaultStore_GetKey(t *testing.T) {
	t.Run("prefix is not added to key", func(t *testing.T) {
		fake := newFakeVaultKV()
		fake.data["api/token"] = map[string]any{vaultValueKey: "tok"}
		s := &VaultStore{client: fake, mount: "secret", prefix: "atmos"}

		got, err := s.GetKey("api/token")
		require.NoError(t, err)
		assert.Equal(t, "tok", got)
	})

	t.Run("empty key rejected", func(t *testing.T) {
		s := newTestVaultStore(newFakeVaultKV())
		_, err := s.GetKey("")
		assert.ErrorIs(t, err, store.ErrEmptyKey)
	})

	t.Run("missing path reports empty data", func(t *testing.T) {
		s := newTestVaultStore(newFakeVaultKV())
		_, err := s.GetKey("nope")
		assert.ErrorIs(t, err, store.ErrVaultEmptyData)
	})
}

func TestVaultStore_GetByPath_FallbackWholeMap(t *testing.T) {
	// A secret not written by Atmos has no "value" field; the whole data map is returned.
	fake := newFakeVaultKV()
	fake.data["external"] = map[string]any{"username": "admin", "password": "p"}
	s := &VaultStore{client: fake, mount: "secret"}

	got, err := s.GetKey("external")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"username": "admin", "password": "p"}, got)
}

func TestVaultStore_Set_WriteErrorWrapped(t *testing.T) {
	fake := newFakeVaultKV()
	fake.putErr = errors.New("permission denied")
	s := newTestVaultStore(fake)

	err := s.Set("prod", "api", "k", "v")
	assert.ErrorIs(t, err, store.ErrVaultWrite)
}

func TestVaultStore_Get_ReadErrorWrapped(t *testing.T) {
	fake := newFakeVaultKV()
	fake.getErr = errors.New("connection refused")
	s := newTestVaultStore(fake)

	_, err := s.Get("prod", "api", "k")
	assert.ErrorIs(t, err, store.ErrVaultRead)
}

func TestVaultStore_Delete_ErrorWrapped(t *testing.T) {
	fake := newFakeVaultKV()
	fake.delErr = errors.New("permission denied")
	s := newTestVaultStore(fake)

	err := s.Delete("prod", "api", "k")
	assert.ErrorIs(t, err, store.ErrVaultDelete)
}

func TestVaultStore_Has_EmptyDataMapsToFalse(t *testing.T) {
	// The common "not found" path: Get returns store.ErrVaultEmptyData for a missing path, which Has
	// treats as absence.
	s := newTestVaultStore(newFakeVaultKV())

	has, err := s.Has("prod", "api", "missing")
	require.NoError(t, err)
	assert.False(t, has)
}

func TestVaultStore_Has_TransportErrorPropagates(t *testing.T) {
	fake := newFakeVaultKV()
	fake.metaErr = errors.New("connection refused")
	s := newTestVaultStore(fake)

	_, err := s.Has("prod", "api", "k")
	require.Error(t, err)
	assert.ErrorIs(t, err, store.ErrVaultRead)
}

// TestVaultStore_Has_UsesMetadataNotData verifies Has checks existence via the metadata endpoint
// and never reads (decrypts) the secret data, for both present and absent secrets.
func TestVaultStore_Has_UsesMetadataNotData(t *testing.T) {
	t.Run("existing secret returns true via metadata only", func(t *testing.T) {
		fake := newFakeVaultKV()
		s := newTestVaultStore(fake)
		require.NoError(t, s.Set("prod", "api", "API_KEY", "secret-value"))

		has, err := s.Has("prod", "api", "API_KEY")
		require.NoError(t, err)
		assert.True(t, has)
		assert.Equal(t, 1, fake.metaCalls, "Has must read metadata")
		assert.Equal(t, 0, fake.getCalls, "Has must NOT read the secret data")
	})

	t.Run("missing secret returns false via metadata only", func(t *testing.T) {
		fake := newFakeVaultKV()
		s := newTestVaultStore(fake)

		has, err := s.Has("prod", "api", "missing")
		require.NoError(t, err)
		assert.False(t, has)
		assert.Equal(t, 1, fake.metaCalls, "Has must read metadata")
		assert.Equal(t, 0, fake.getCalls, "Has must NOT read the secret data")
	})

	t.Run("soft-deleted secret retains metadata but returns false", func(t *testing.T) {
		fake := newFakeVaultKV()
		s := newTestVaultStore(fake)
		require.NoError(t, s.Set("prod", "api", "API_KEY", "secret-value"))
		require.NoError(t, s.Delete("prod", "api", "API_KEY"))
		assert.Contains(t, fake.data, "/prod/api/API_KEY")
		metadata := fake.metadata["/prod/api/API_KEY"]
		assert.Equal(t, 1, metadata.Version)
		assert.False(t, metadata.DeletionTime.IsZero())

		has, err := s.Has("prod", "api", "API_KEY")
		require.NoError(t, err)
		assert.False(t, has)
		assert.Equal(t, 1, fake.metaCalls)
		assert.Zero(t, fake.getCalls)

		require.NoError(t, s.Set("prod", "api", "API_KEY", "new-secret-value"))
		has, err = s.Has("prod", "api", "API_KEY")
		require.NoError(t, err)
		assert.True(t, has, "a new version is readable after a soft delete")
		assert.Equal(t, 2, fake.metadata["/prod/api/API_KEY"].Version)
		assert.Equal(t, 2, fake.metaCalls)
		assert.Zero(t, fake.getCalls)
	})
}

func TestVaultStore_Has_Validation(t *testing.T) {
	s := newTestVaultStore(newFakeVaultKV())
	_, err := s.Has("prod", "api", "")
	assert.ErrorIs(t, err, store.ErrEmptyKey)
}

func TestVaultStore_SetAuthContext(t *testing.T) {
	s := newTestVaultStore(newFakeVaultKV())
	s.SetAuthContext(nil, "aws/admin")
	assert.Equal(t, "aws/admin", s.identityName)
	// Empty identity name leaves the existing one untouched.
	s.SetAuthContext(nil, "")
	assert.Equal(t, "aws/admin", s.identityName)
}

func TestIsVaultNotFound(t *testing.T) {
	assert.True(t, isVaultNotFound(vault.ErrSecretNotFound))
	assert.True(t, isVaultNotFound(&vault.ResponseError{StatusCode: vaultHTTPNotFound}))
	assert.False(t, isVaultNotFound(&vault.ResponseError{StatusCode: 500}))
	assert.False(t, isVaultNotFound(errors.New("plain error")))
}

func TestVaultStore_GetKey_StackDelimiterNotSet(t *testing.T) {
	s := &VaultStore{client: newFakeVaultKV(), mount: "secret", stackDelimiter: nil}
	_, err := s.Get("prod", "api", "k")
	assert.ErrorIs(t, err, store.ErrGetKey)
}

func TestFirstNonEmpty(t *testing.T) {
	assert.Equal(t, "b", firstNonEmpty("", "b", "c"))
	assert.Equal(t, "", firstNonEmpty("", ""))
	assert.Equal(t, "a", firstNonEmpty("a"))
}

// TestVaultStore_Keys proves Keys lists the immediate children under a stack/component scope
// and strips Vault's trailing "/" folder marker from deeper entries.
func TestVaultStore_Keys(t *testing.T) {
	fake := newFakeVaultKV()
	s := newTestVaultStore(fake)

	require.NoError(t, s.Set("prod", "vpc", "image_tag", "sha256:abc"))
	require.NoError(t, s.Set("prod", "vpc", "region", "us-east-1"))
	require.NoError(t, s.Set("prod", "ecs", "image_tag", "sha256:def")) // Different component: excluded.

	keys, err := s.Keys("prod", "vpc")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"image_tag", "region"}, keys)
}

func TestVaultStore_Keys_Error(t *testing.T) {
	fake := newFakeVaultKV()
	fake.listErr = assert.AnError
	s := newTestVaultStore(fake)

	_, err := s.Keys("prod", "vpc")
	require.Error(t, err)
	assert.ErrorIs(t, err, store.ErrVaultList)
}
