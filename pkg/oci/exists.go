package oci

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/docker/cli/cli/config"
	"github.com/docker/cli/cli/config/configfile"
	"github.com/docker/cli/cli/config/types"
	"github.com/docker/docker-credential-helpers/client"
	"github.com/docker/docker-credential-helpers/credentials"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	// The dockerConfigEnv variable names the directory Docker clients read registry credentials from.
	dockerConfigEnv = "DOCKER_CONFIG"
	// The credentialHelperPrefix is the executable name prefix of Docker credential helpers.
	credentialHelperPrefix = "docker-credential-"
	// The credentialHelperTokenUser is the username a helper returns when the secret is an identity token.
	credentialHelperTokenUser = "<token>"
)

// ImageExists reports whether an image reference resolves in its registry.
//
// Only a definite not-found answer (a missing tag or repository) is reported as "does not
// exist". An authentication or transport failure is returned as an error, so a credentials
// problem never looks like a missing image and never triggers a rebuild that overwrites it.
func ImageExists(ctx context.Context, config *schema.AtmosConfiguration, reference string, keychain authn.Keychain) (bool, error) {
	defer perf.Track(config, "oci.ImageExists")()

	trimmed := strings.TrimSpace(reference)
	if trimmed == "" {
		return false, fmt.Errorf("%w: image reference is empty", errUtils.ErrOCIRegistry)
	}
	ref, err := name.ParseReference(trimmed)
	if err != nil {
		return false, errors.Join(errUtils.ErrOCIRegistry, fmt.Errorf("invalid image reference %q: %w", trimmed, err))
	}
	if keychain == nil {
		keychain = authn.DefaultKeychain
	}
	if _, err := NewClient(config, WithKeychain(keychain)).Head(ctx, ref); err != nil {
		if IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("cannot determine whether image %q exists: %w", trimmed, err)
	}
	return true, nil
}

// KeychainFromEnv returns the registry keychain a container CLI started with env would use.
//
// A step can carry its own environment, for example the DOCKER_CONFIG an Atmos Auth registry
// integration writes for the step identity, or AWS_PROFILE and the AWS credential file variables
// an identity sets for a credential helper such as ecr-login. The default keychain reads only the
// process environment, so a step needs its own keychain.
//
// The returned keychain keeps env. When the Docker config names a credential helper for the
// registry (a per-registry credHelpers entry, then credsStore), the helper starts with env merged
// over the process environment: supplied values win and other process variables stay visible, as
// they would to a step subprocess. The process environment itself is never modified. Like docker,
// the helper executable is located through the process PATH. Registries without a helper use the
// static auths entries.
//
// DOCKER_CONFIG in env selects the config directory. Without it, a non-empty env still applies to
// helpers of the default Docker config directory; when that directory has no config file the
// default keychain (Podman auth files, then anonymous) answers. When the config file exists but
// yields no credentials, the result is anonymous: the default keychain is never consulted, because
// it would rerun the same helper with the process environment. Without env, the default keychain
// applies.
func KeychainFromEnv(env map[string]string) authn.Keychain {
	defer perf.Track(nil, "oci.KeychainFromEnv")()

	dir := strings.TrimSpace(env[dockerConfigEnv])
	if dir == "" && !hasEnvBeyondDockerConfig(env) {
		return authn.DefaultKeychain
	}
	supplied := make(map[string]string, len(env))
	for key, value := range env {
		supplied[key] = value
	}
	return dockerConfigKeychain{dir: dir, env: supplied}
}

// hasEnvBeyondDockerConfig reports whether env carries any variable other than DOCKER_CONFIG.
func hasEnvBeyondDockerConfig(env map[string]string) bool {
	for key := range env {
		if key != dockerConfigEnv {
			return true
		}
	}
	return false
}

// dockerConfigKeychain resolves credentials from a Docker config directory, including any
// credential helper that config names, started with the supplied environment.
type dockerConfigKeychain struct {
	// dir is the config directory; empty selects the default Docker config directory.
	dir string
	// env is the supplied environment applied to credential helpers.
	env map[string]string
}

// Resolve implements authn.Keychain. It mirrors the lookup order of the default keychain: the
// full repository first, then the registry host.
func (k dockerConfigKeychain) Resolve(target authn.Resource) (authn.Authenticator, error) {
	defer perf.Track(nil, "oci.dockerConfigKeychain.Resolve")()

	useDefaultDir := k.dir == ""
	dir := k.dir
	if useDefaultDir {
		dir = config.Dir()
	}
	file, err := config.Load(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot read Docker config in %s: %w", dir, err)
	}
	authenticator, err := k.resolveFromConfig(file, target)
	if err != nil {
		return nil, err
	}
	if authenticator == authn.Anonymous && useDefaultDir && !dockerConfigFileExists(dir) {
		// No Docker config file at all: let the default keychain try Podman auth files.
		//
		// The default keychain is used only in this case. When the config file exists, it has
		// already been consulted with the supplied environment (including any credential helper
		// it names), and the default keychain would reload the same file and run the helper with
		// the process environment, which can return credentials the step environment did not
		// select. In go-containerregistry the Podman lookup is reached only when no Docker config
		// file exists. Remaining limitation: that Podman lookup reads REGISTRY_AUTH_FILE and
		// XDG_RUNTIME_DIR from the process environment, not from the supplied one.
		return authn.DefaultKeychain.Resolve(target)
	}
	return authenticator, nil
}

// dockerConfigFileExists reports whether dir holds a Docker config.json.
func dockerConfigFileExists(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, config.ConfigFileName))
	return err == nil && !info.IsDir()
}

// resolveFromConfig looks the repository, then its registry, up in file.
func (k dockerConfigKeychain) resolveFromConfig(file *configfile.ConfigFile, target authn.Resource) (authn.Authenticator, error) {
	var empty types.AuthConfig
	for _, key := range []string{target.String(), target.RegistryStr()} {
		if key == name.DefaultRegistry {
			key = authn.DefaultAuthKey
		}
		found, err := k.authConfig(file, key, target.RegistryStr())
		if err != nil {
			return nil, fmt.Errorf("cannot resolve registry credentials for %s: %w", key, err)
		}
		// The lookup always sets ServerAddress; clear it so an entry with no credentials
		// compares equal to the empty value.
		found.ServerAddress = ""
		if found == empty {
			continue
		}
		return authn.FromConfig(authn.AuthConfig{
			Username:      found.Username,
			Password:      found.Password,
			Auth:          found.Auth,
			IdentityToken: found.IdentityToken,
			RegistryToken: found.RegistryToken,
		}), nil
	}
	return authn.Anonymous, nil
}

// authConfig returns the credentials for key. A credential helper configured for the registry is
// started with the supplied environment; otherwise the static entry in the config applies.
func (k dockerConfigKeychain) authConfig(file *configfile.ConfigFile, key, registry string) (types.AuthConfig, error) {
	helper := credentialHelperFor(file, registry)
	if helper == "" {
		return file.GetAuthConfig(key)
	}
	// Mirror docker's native store: keep the static entry's fields, then overlay the helper's answer.
	auth := file.GetAuthConfigs()[key]
	env := k.env
	creds, err := client.Get(client.NewShellProgramFuncWithEnv(credentialHelperPrefix+helper, &env), key)
	if err != nil {
		if credentials.IsErrCredentialsNotFound(err) {
			return auth, nil
		}
		return auth, err
	}
	auth.Username, auth.Password, auth.IdentityToken = "", "", ""
	if creds.Username == credentialHelperTokenUser {
		auth.IdentityToken = creds.Secret
	} else {
		auth.Username, auth.Password = creds.Username, creds.Secret
	}
	auth.ServerAddress = key
	return auth, nil
}

// credentialHelperFor returns the credential helper suffix configured for a registry host: a
// per-registry credHelpers entry first, then the default credsStore. It is empty when neither is set.
func credentialHelperFor(file *configfile.ConfigFile, registry string) string {
	hosts := []string{registry}
	if registry == name.DefaultRegistry {
		hosts = []string{authn.DefaultAuthKey, registry}
	}
	for _, host := range hosts {
		if helper := file.CredentialHelpers[host]; helper != "" {
			return helper
		}
	}
	return file.CredentialsStore
}
