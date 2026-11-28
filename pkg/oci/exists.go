package oci

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/docker/cli/cli/config"
	"github.com/docker/cli/cli/config/types"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// dockerConfigEnv names the directory Docker clients read registry credentials from.
const dockerConfigEnv = "DOCKER_CONFIG"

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
// A step can carry its own DOCKER_CONFIG, for example the one an Atmos Auth registry
// integration writes for the step identity. The default keychain reads only the process
// environment, so a step-specific directory needs its own keychain. Without one, the default
// keychain applies (Docker config, then Podman auth files, then anonymous).
func KeychainFromEnv(env map[string]string) authn.Keychain {
	defer perf.Track(nil, "oci.KeychainFromEnv")()

	dir := strings.TrimSpace(env[dockerConfigEnv])
	if dir == "" {
		return authn.DefaultKeychain
	}
	return dockerConfigKeychain{dir: dir}
}

// dockerConfigKeychain resolves credentials from the Docker config in one directory, including
// any credential helper that config names.
type dockerConfigKeychain struct {
	dir string
}

// Resolve implements authn.Keychain. It mirrors the lookup order of the default keychain: the
// full repository first, then the registry host.
func (k dockerConfigKeychain) Resolve(target authn.Resource) (authn.Authenticator, error) {
	defer perf.Track(nil, "oci.dockerConfigKeychain.Resolve")()

	file, err := config.Load(k.dir)
	if err != nil {
		return nil, fmt.Errorf("cannot read Docker config in %s: %w", k.dir, err)
	}
	var empty types.AuthConfig
	for _, key := range []string{target.String(), target.RegistryStr()} {
		if key == name.DefaultRegistry {
			key = authn.DefaultAuthKey
		}
		found, err := file.GetAuthConfig(key)
		if err != nil {
			return nil, fmt.Errorf("cannot resolve registry credentials for %s: %w", key, err)
		}
		// GetAuthConfig always sets ServerAddress; clear it so an entry with no credentials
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
