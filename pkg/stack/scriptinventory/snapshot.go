// Package scriptinventory transports computed stack declarations across a lifecycle invocation.
package scriptinventory

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Env carries the digest and path of the invocation's private manifest snapshot.
const Env = "ATMOS_INTERNAL_STACK_SNAPSHOT"

// ValidName accepts a single portable filename segment for the virtual manifest.
func ValidName(name string) bool {
	defer perf.Track(nil, "scriptinventory.ValidName")()
	return filepath.IsLocal(name) && name != "." && !strings.ContainsAny(name, "/\\:\x00") && strings.TrimSpace(name) != ""
}

// Write returns a reference that children can verify, and a cleanup function for the caller.
func Write(definitions map[string]json.RawMessage) (string, func(), error) {
	defer perf.Track(nil, "scriptinventory.Write")()
	data, err := json.Marshal(definitions)
	if err != nil {
		return "", nil, err
	}
	dir, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", nil, err
	}
	f, err := os.CreateTemp(dir, "atmos-stack-snapshot-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.Remove(f.Name()) }
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		cleanup()
		return "", nil, writeErr
	}
	if closeErr != nil {
		cleanup()
		return "", nil, closeErr
	}
	return fmt.Sprintf("%x:%s", sha256.Sum256(data), f.Name()), cleanup, nil
}

// Read verifies the snapshot before passing any declarations to the normal stack loader.
func Read(ref string) (map[string]map[string]any, error) {
	defer perf.Track(nil, "scriptinventory.Read")()
	if ref == "" {
		return nil, nil
	}
	digest, path, ok := strings.Cut(ref, ":")
	if !ok {
		return nil, fmt.Errorf("%w: malformed script inventory reference", errUtils.ErrInvalidStackManifest)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: read script inventory: %w", errUtils.ErrInvalidStackManifest, err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return nil, fmt.Errorf("%w: script inventory changed during execution", errUtils.ErrInvalidStackManifest)
	}
	var defs map[string]map[string]any
	if err := yaml.Unmarshal(data, &defs); err != nil {
		return nil, fmt.Errorf("%w: decode script inventory: %w", errUtils.ErrInvalidStackManifest, err)
	}
	for name, doc := range defs {
		if !ValidName(name) || doc["name"] != name {
			return nil, fmt.Errorf("%w: invalid computed stack name %q", errUtils.ErrInvalidStackManifest, name)
		}
	}
	return defs, nil
}

// ReadEnvironment loads the private child-process binding independently of project configuration.
func ReadEnvironment() (map[string]map[string]any, error) {
	defer perf.Track(nil, "scriptinventory.ReadEnvironment")()
	v := viper.New()
	if err := v.BindEnv(Env, Env); err != nil {
		return nil, err
	}
	return Read(v.GetString(Env))
}
