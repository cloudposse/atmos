package ansible

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/argon2"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/provisioner/source"
)

const (
	inputPrefix     = "argon2id-v1:"
	saltSize        = 16
	digestSize      = 32
	inputMemoryKiB  = 64 * 1024
	inputIterations = 2
	inputTempPrefix = ".ansible-input-"
)

// A rendered input can consist entirely of a password. Even after deletion,
// a receipt must not provide a fast oracle for guessing its contents.
func inputDigest(data []byte) string {
	salt := make([]byte, saltSize)
	_, _ = rand.Read(salt)
	return inputPrefix + hex.EncodeToString(salt) + hex.EncodeToString(deriveInput(data, salt))
}

func deriveInput(data, salt []byte) []byte {
	return argon2.IDKey(data, salt, inputIterations, inputMemoryKiB, 1, digestSize)
}

func matchesInput(data []byte, encoded string) bool {
	if !strings.HasPrefix(encoded, inputPrefix) {
		if len(encoded) != hex.EncodedLen(sha256.Size) {
			return false
		}
		// Legacy receipts are read only. A successful generation upgrades them.
		old := sha256.Sum256(data)
		return subtle.ConstantTimeCompare([]byte(encoded), []byte(hex.EncodeToString(old[:]))) == 1
	}
	raw, err := hex.DecodeString(strings.TrimPrefix(encoded, inputPrefix))
	if err != nil || len(raw) != saltSize+digestSize {
		return false
	}
	return subtle.ConstantTimeCompare(raw[saltSize:], deriveInput(data, raw[:saltSize])) == 1
}

type inputChange struct {
	Key     string `json:"key"`
	Digest  string `json:"digest"`
	Temp    string `json:"temp"`
	Cleanup bool   `json:"cleanup,omitempty"`
	Writing bool   `json:"writing,omitempty"`
}

func restrictInput(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	mode := st.Mode().Perm() & generatedInputMode
	if mode == st.Mode().Perm() {
		return nil
	}
	return os.Chmod(path, mode)
}

// Record the intent before replacing the output. The atomic rename consumes
// the staging name, distinguishing an interrupted write from an installed file.
func (g *generatedInputs) install(root, key string, data []byte) error {
	path := filepath.Join(root, filepath.FromSlash(key))
	digest := inputDigest(data)
	temp, err := stageInput(path, data, func(name string) error {
		g.Pending = &inputChange{Key: key, Digest: digest, Temp: filepath.Base(name), Writing: true}
		return g.save(root)
	})
	if err != nil {
		return err
	}
	if err := g.checkDestination(path, key); err != nil {
		return err
	}
	// Only a durable, fully written stage can be promoted by recovery.
	g.Pending.Writing = false
	if err := g.save(root); err != nil {
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		return err
	}
	g.Files[key] = g.Pending.Digest
	g.Pending = nil
	return g.save(root)
}

func stageInput(path string, data []byte, reserve func(string) error) (string, error) {
	mode := os.FileMode(generatedInputMode)
	if st, err := os.Lstat(path); err == nil {
		mode &= st.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), inputTempPrefix)
	if err != nil {
		return "", err
	}
	if err := reserve(f.Name()); err != nil {
		return "", errors.Join(err, f.Close(), os.Remove(f.Name()))
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Chmod(mode), f.Sync(), f.Close()); err != nil {
		return "", errors.Join(err, os.Remove(f.Name()))
	}
	return f.Name(), nil
}

func (g *generatedInputs) recoverChange(root string) error {
	c := g.Pending
	if c == nil {
		return nil
	}
	if c.Key == "" || filepath.Base(c.Key) == c.Temp || !strings.HasPrefix(c.Temp, inputTempPrefix) || strings.ContainsAny(c.Temp, "/\\") || !strings.HasPrefix(c.Digest, inputPrefix) {
		return fmt.Errorf("%w: invalid generation journal", errUtils.ErrFileOperation)
	}
	key := filepath.FromSlash(c.Key)
	temp := filepath.Join(filepath.Dir(key), c.Temp)
	if err := source.ValidateGeneratedPaths(root, root, []string{key, temp}); err != nil {
		return err
	}
	staged := filepath.Join(root, temp)
	return g.reconcileInput(root, staged)
}

func (g *generatedInputs) reconcileInput(root, staged string) error {
	c := g.Pending
	data, err := os.ReadFile(staged)
	switch {
	case err == nil:
		if !c.Writing && !matchesInput(data, c.Digest) {
			return fmt.Errorf("%w: modified staging file", errUtils.ErrFileOperation)
		}
		c.Cleanup = true
		if err := g.save(root); err != nil {
			return err
		}
		if err := os.Remove(staged); err != nil {
			return err
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if c.Cleanup || c.Writing {
		g.Pending = nil
		return g.save(root)
	}
	data, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(c.Key)))
	if err == nil && matchesInput(data, c.Digest) {
		g.Files[c.Key] = c.Digest
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	g.Pending = nil
	return g.save(root)
}
