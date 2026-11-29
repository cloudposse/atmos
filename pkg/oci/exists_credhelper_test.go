package oci_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/docker/cli/cli/config"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/oci"
)

// resolveUser resolves registry credentials for a repository and returns the authorization.
func resolveUser(t *testing.T, keychain authn.Keychain, repo string) *authn.AuthConfig {
	t.Helper()
	target, err := name.NewRepository(repo)
	require.NoError(t, err)
	authenticator, err := keychain.Resolve(target)
	require.NoError(t, err)
	cfg, err := authenticator.Authorization()
	require.NoError(t, err)
	return cfg
}

// withFakeHelpersOnPath puts the fake credential helpers on the process PATH, as docker does when
// it looks a helper up.
func withFakeHelpersOnPath(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", fakeHelperPath(t)+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestKeychainFromEnvCredentialHelper(t *testing.T) {
	withFakeHelpersOnPath(t)
	t.Setenv(fakeHelperMarkerEnv, "process-value")

	t.Run("helper starts with the supplied environment, not the process one", func(t *testing.T) {
		dir := writeDockerConfig(t, `{"credsStore":"atmostest"}`)
		before := os.Environ()
		keychain := oci.KeychainFromEnv(map[string]string{"DOCKER_CONFIG": dir, fakeHelperMarkerEnv: "supplied-value"})

		cfg := resolveUser(t, keychain, "registry.example.com/team/app")

		assert.Equal(t, fakeHelperPrefix+":supplied-value", cfg.Username)
		assert.Equal(t, "secret:supplied-value", cfg.Password)
		assert.Equal(t, before, os.Environ(), "the process environment must not change")
		assert.Equal(t, "process-value", os.Getenv(fakeHelperMarkerEnv))
	})

	t.Run("the supplied map is copied so later edits do not leak in", func(t *testing.T) {
		dir := writeDockerConfig(t, `{"credsStore":"atmostest"}`)
		env := map[string]string{"DOCKER_CONFIG": dir, fakeHelperMarkerEnv: "first"}
		keychain := oci.KeychainFromEnv(env)
		env[fakeHelperMarkerEnv] = "second"

		assert.Equal(t, fakeHelperPrefix+":first", resolveUser(t, keychain, "registry.example.com/team/app").Username)
	})

	t.Run("process variables the supplied env omits stay visible to the helper", func(t *testing.T) {
		dir := writeDockerConfig(t, `{"credsStore":"atmostest"}`)
		keychain := oci.KeychainFromEnv(map[string]string{"DOCKER_CONFIG": dir})

		assert.Equal(t, fakeHelperPrefix+":process-value", resolveUser(t, keychain, "registry.example.com/team/app").Username)
	})

	t.Run("per-registry credHelpers beats credsStore", func(t *testing.T) {
		dir := writeDockerConfig(t, `{"credsStore":"atmostest","credHelpers":{"special.example.com":"atmostest-b"}}`)
		keychain := oci.KeychainFromEnv(map[string]string{"DOCKER_CONFIG": dir, fakeHelperMarkerEnv: "m"})

		assert.Equal(t, fakeHelperPrefix+"-b:m", resolveUser(t, keychain, "special.example.com/team/app").Username)
		assert.Equal(t, fakeHelperPrefix+":m", resolveUser(t, keychain, "other.example.com/team/app").Username)
	})

	t.Run("a helper that has no entry falls back to the static auths entry", func(t *testing.T) {
		// "dXNlcjpwYXNz" is base64("user:pass").
		dir := writeDockerConfig(t, `{"credsStore":"atmostest","auths":{"registry.example.com":{"auth":"dXNlcjpwYXNz"}}}`)
		keychain := oci.KeychainFromEnv(map[string]string{"DOCKER_CONFIG": dir, fakeHelperMarkerEnv: fakeHelperNotFound})

		cfg := resolveUser(t, keychain, "registry.example.com/team/app")
		assert.Equal(t, "user", cfg.Username)
		assert.Equal(t, "pass", cfg.Password)
	})

	t.Run("static auths still work when no helper is configured", func(t *testing.T) {
		dir := writeDockerConfig(t, `{"auths":{"registry.example.com":{"auth":"dXNlcjpwYXNz"}}}`)
		keychain := oci.KeychainFromEnv(map[string]string{"DOCKER_CONFIG": dir, fakeHelperMarkerEnv: "unused"})

		assert.Equal(t, "user", resolveUser(t, keychain, "registry.example.com/team/app").Username)
	})

	t.Run("a registry the config does not mention is anonymous", func(t *testing.T) {
		dir := writeDockerConfig(t, `{"auths":{"registry.example.com":{"auth":"dXNlcjpwYXNz"}}}`)
		keychain := oci.KeychainFromEnv(map[string]string{"DOCKER_CONFIG": dir})

		target, err := name.NewRepository("other.example.com/team/app")
		require.NoError(t, err)
		authenticator, err := keychain.Resolve(target)
		require.NoError(t, err)
		assert.Equal(t, authn.Anonymous, authenticator)
	})
}

func TestKeychainFromEnvDefaultConfigDir(t *testing.T) {
	withFakeHelpersOnPath(t)
	t.Setenv(fakeHelperMarkerEnv, "process-value")

	original := config.Dir()
	t.Cleanup(func() { config.SetDir(original) })

	t.Run("env without DOCKER_CONFIG still reaches the helper of the default config", func(t *testing.T) {
		config.SetDir(writeDockerConfig(t, `{"credsStore":"atmostest"}`))
		keychain := oci.KeychainFromEnv(map[string]string{fakeHelperMarkerEnv: "supplied-value"})

		require.NotEqual(t, authn.DefaultKeychain, keychain)
		assert.Equal(t, fakeHelperPrefix+":supplied-value", resolveUser(t, keychain, "registry.example.com/team/app").Username)
	})

	t.Run("a default config directory without a config file falls back to the default keychain", func(t *testing.T) {
		empty := t.TempDir()
		config.SetDir(empty)
		t.Setenv("DOCKER_CONFIG", empty)
		t.Setenv("REGISTRY_AUTH_FILE", filepath.Join(empty, "missing.json"))
		t.Setenv("XDG_RUNTIME_DIR", empty)
		keychain := oci.KeychainFromEnv(map[string]string{fakeHelperMarkerEnv: "supplied-value"})

		target, err := name.NewRepository("registry.example.com/team/app")
		require.NoError(t, err)
		authenticator, err := keychain.Resolve(target)
		require.NoError(t, err)
		assert.Equal(t, authn.Anonymous, authenticator)
	})

	t.Run("a default config file whose helper finds nothing stays anonymous", func(t *testing.T) {
		// The process environment would make the helper answer. If the default keychain were
		// consulted after the supplied environment found nothing, it would return that answer.
		dir := writeDockerConfig(t, `{"credsStore":"atmostest"}`)
		config.SetDir(dir)
		t.Setenv("DOCKER_CONFIG", dir)
		// The home directory is HOME on Unix and USERPROFILE on Windows.
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		t.Setenv("REGISTRY_AUTH_FILE", filepath.Join(dir, "missing.json"))
		keychain := oci.KeychainFromEnv(map[string]string{fakeHelperMarkerEnv: fakeHelperNotFound})

		target, err := name.NewRepository("registry.example.com/team/app")
		require.NoError(t, err)
		authenticator, err := keychain.Resolve(target)
		require.NoError(t, err)
		assert.Equal(t, authn.Anonymous, authenticator)
	})

	t.Run("an absent default config file delegates to the default keychain", func(t *testing.T) {
		// A Podman auth file is reachable only through the default keychain.
		empty := t.TempDir()
		config.SetDir(empty)
		t.Setenv("DOCKER_CONFIG", empty)
		// The home directory is HOME on Unix and USERPROFILE on Windows.
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		podman := filepath.Join(t.TempDir(), "auth.json")
		require.NoError(t, os.WriteFile(podman, []byte(`{"auths":{"registry.example.com":{"auth":"`+base64.StdEncoding.EncodeToString([]byte("podman:fake"))+`"}}}`), 0o600))
		t.Setenv("REGISTRY_AUTH_FILE", podman)
		keychain := oci.KeychainFromEnv(map[string]string{fakeHelperMarkerEnv: "supplied-value"})

		assert.Equal(t, "podman", resolveUser(t, keychain, "registry.example.com/team/app").Username)
	})
}
