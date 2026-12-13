package oci_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/oci"
	"github.com/cloudposse/atmos/pkg/oci/ocitest"
)

func TestImageExists(t *testing.T) {
	ref := ocitest.NewRegistry(t, "team/app:v1", map[string]string{"a.txt": "a"})
	repo, err := name.ParseReference(ref)
	require.NoError(t, err)
	host := repo.Context().RegistryStr()

	tests := []struct {
		name      string
		reference string
		want      bool
		wantErr   bool
	}{
		{"existing tag", ref, true, false},
		{"existing tag with surrounding whitespace", "  " + ref + " ", true, false},
		{"missing tag", host + "/team/app:other", false, false},
		{"missing repository", host + "/nobody/nothing:v1", false, false},
		{"invalid reference", "not a valid reference!!", false, true},
		{"empty reference", "  ", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := oci.ImageExists(t.Context(), nil, tt.reference, staticKeychain{authn.Anonymous})
			if tt.wantErr {
				require.ErrorIs(t, err, errUtils.ErrOCIRegistry)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestImageExists_NilKeychainFallsBackToDefault(t *testing.T) {
	ref := ocitest.NewRegistry(t, "team/app:v1", map[string]string{"a.txt": "a"})
	got, err := oci.ImageExists(t.Context(), nil, ref, nil)
	require.NoError(t, err)
	assert.True(t, got)
}

func TestImageExists_AuthFailureIsAnErrorNotMissing(t *testing.T) {
	server := ocitest.NewServer(t, &ocitest.Credential{Username: "publisher", Password: "secret"})
	reference := server.Host + "/team/app:v1"

	// Negative path: no credential must be an error, never "does not exist".
	got, err := oci.ImageExists(t.Context(), nil, reference, staticKeychain{authn.Anonymous})
	require.Error(t, err)
	assert.False(t, got)

	// Positive counterpart: with the right credential the registry answers a definite not-found.
	keychain := staticKeychain{authn.FromConfig(authn.AuthConfig{Username: "publisher", Password: "secret"})}
	got, err = oci.ImageExists(t.Context(), nil, reference, keychain)
	require.NoError(t, err)
	assert.False(t, got)
}

type staticKeychain struct{ auth authn.Authenticator }

func (k staticKeychain) Resolve(authn.Resource) (authn.Authenticator, error) { return k.auth, nil }

func writeDockerConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), []byte(content), 0o600))
	return dir
}

func TestKeychainFromEnv(t *testing.T) {
	t.Run("no DOCKER_CONFIG uses the default keychain", func(t *testing.T) {
		assert.Equal(t, authn.DefaultKeychain, oci.KeychainFromEnv(nil))
		assert.Equal(t, authn.DefaultKeychain, oci.KeychainFromEnv(map[string]string{"DOCKER_CONFIG": "  "}))
	})

	// "dXNlcjpwYXNz" is base64("user:pass").
	dir := writeDockerConfig(t, `{"auths":{"registry.example.com":{"auth":"dXNlcjpwYXNz"}}}`)
	keychain := oci.KeychainFromEnv(map[string]string{"DOCKER_CONFIG": dir})

	t.Run("DOCKER_CONFIG directory resolves its credentials", func(t *testing.T) {
		require.NotEqual(t, authn.DefaultKeychain, keychain)
		target, err := name.NewRepository("registry.example.com/team/app")
		require.NoError(t, err)
		authenticator, err := keychain.Resolve(target)
		require.NoError(t, err)
		cfg, err := authenticator.Authorization()
		require.NoError(t, err)
		assert.Equal(t, "user", cfg.Username)
		assert.Equal(t, "pass", cfg.Password)
	})

	t.Run("registry absent from the file is anonymous", func(t *testing.T) {
		target, err := name.NewRepository("other.example.com/team/app")
		require.NoError(t, err)
		authenticator, err := keychain.Resolve(target)
		require.NoError(t, err)
		assert.Equal(t, authn.Anonymous, authenticator)
	})
}
