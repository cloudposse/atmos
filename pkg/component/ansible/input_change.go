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
	"github.com/cloudposse/atmos/pkg/artifact/materialize"
	"github.com/cloudposse/atmos/pkg/provisioner/source"
)

const (
	inputPrefix       = "argon2id-v1:"
	saltSize          = 16
	digestSize        = 32
	inputMemoryKiB    = 64 * 1024
	inputIterations   = 2
	inputTempPrefix   = ".ansible-input-"
	inputBackupPrefix = ".ansible-previous-"
	inputBackupLimit  = 4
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
	Backup  string `json:"backup,omitempty"`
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
	return g.installWithPublish(root, key, data, publishInput)
}

func (g *generatedInputs) installWithPublish(root, key string, data []byte, publish func(string, string, string, func(string) error) error) error {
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
	if err := publish(temp, path, g.Files[key], func(name string) error {
		g.Pending.Backup = name
		return g.save(root)
	}); err != nil {
		return err
	}
	g.Files[key] = g.Pending.Digest
	g.Pending = nil
	return g.save(root)
}

// Preserve the exact file displaced by the update, including writes through
// an editor's already-open handle. Install the new file only into a free name.
func publishInput(staged, path, previous string, reserveBackup func(string) error) error {
	if previous == "" {
		return linkInput(staged, path)
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return linkInput(staged, path)
	} else if err != nil {
		return err
	}
	backup, err := reserveInputBackup(path, reserveBackup)
	if err != nil {
		return err
	}
	saved := filepath.Join(backup, filepath.Base(path))
	if err := os.Rename(path, saved); err != nil {
		return errors.Join(err, os.Remove(backup))
	}
	if err := checkDisplacedInput(saved, previous); err != nil {
		return errors.Join(err, restoreDisplacedInput(saved, path))
	}
	if err := linkInput(staged, path); err != nil {
		return fmt.Errorf("previous input preserved at %s: %w", saved, err)
	}
	return nil
}

// Refuse another displacement at the limit. A match against the old digest
// cannot tell us whether an editor still has a writable handle to a backup.
func reserveInputBackup(path string, record func(string) error) (string, error) {
	parent, key := filepath.Dir(path), filepath.Base(path)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return "", err
	}
	count := 0
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), inputBackupPrefix) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(parent, entry.Name(), key)); !errors.Is(err, os.ErrNotExist) {
			count++
		}
	}
	if count >= inputBackupLimit {
		return "", fmt.Errorf("%w: retained backups for %s reached their limit; inspect and archive them before retrying", errUtils.ErrFileOperation, path)
	}
	backup, err := os.MkdirTemp(parent, inputBackupPrefix)
	if err != nil {
		return "", err
	}
	if err := record(filepath.Base(backup)); err != nil {
		return "", errors.Join(err, os.Remove(backup))
	}
	return backup, nil
}

func checkDisplacedInput(path, previous string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: displaced input is not a regular file: %s", errUtils.ErrFileOperation, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !matchesInput(data, previous) {
		return fmt.Errorf("%w: generated input changed during publication: %s", errUtils.ErrFileOperation, path)
	}
	return nil
}

func restoreDisplacedInput(saved, path string) error {
	if _, err := linkOrMoveInput(saved, path, os.Link); err != nil {
		return fmt.Errorf("previous input preserved at %s: %w", saved, err)
	}
	// Keep the displaced inode private and reachable for any open editor.
	return nil
}

func linkInput(staged, path string) error {
	return linkInputWith(staged, path, os.Link)
}

func linkInputWith(staged, path string, link func(string, string) error) error {
	linked, err := linkOrMoveInput(staged, path, link)
	if err != nil || !linked {
		return err
	}
	return os.Remove(staged)
}

func linkOrMoveInput(from, to string, link func(string, string) error) (bool, error) {
	err := link(from, to)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err == nil, err
	}
	// The fallback has the same no-clobber guarantee as a hard link.
	if moveErr := materialize.RenameExclusive(from, to); moveErr != nil {
		return false, errors.Join(err, moveErr)
	}
	return false, nil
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
	if err := g.reconcileStagedInput(root, staged); err != nil {
		return err
	}
	if err := recoverDisplacedInput(root, c); err != nil {
		return err
	}
	if c.Cleanup || c.Writing {
		g.Pending = nil
		return g.save(root)
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(c.Key)))
	if err == nil && matchesInput(data, c.Digest) {
		g.Files[c.Key] = c.Digest
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	g.Pending = nil
	return g.save(root)
}

func (g *generatedInputs) reconcileStagedInput(root, staged string) error {
	c := g.Pending
	data, err := os.ReadFile(staged)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !c.Writing && !c.Cleanup && samePublishedInput(root, staged, c.Key) {
		return os.Remove(staged)
	}
	if !c.Writing && !matchesInput(data, c.Digest) {
		return fmt.Errorf("%w: modified staging file", errUtils.ErrFileOperation)
	}
	c.Cleanup = true
	if err := g.save(root); err != nil {
		return err
	}
	return os.Remove(staged)
}

func recoverDisplacedInput(root string, c *inputChange) error {
	if c.Backup == "" {
		return nil
	}
	if !strings.HasPrefix(c.Backup, inputBackupPrefix) || strings.ContainsAny(c.Backup, "/\\") {
		return fmt.Errorf("%w: invalid generated input backup name", errUtils.ErrFileOperation)
	}
	key := filepath.FromSlash(c.Key)
	backup := filepath.Join(filepath.Dir(key), c.Backup, filepath.Base(key))
	if err := source.ValidateGeneratedPaths(root, root, []string{key, backup}); err != nil {
		return err
	}
	path := filepath.Join(root, key)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	saved := filepath.Join(root, backup)
	info, err := os.Lstat(saved)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: invalid generated input backup: %s", errUtils.ErrFileOperation, saved)
	}
	return restoreDisplacedInput(saved, path)
}

// A crash between linking and unlinking leaves both names on the same inode.
func samePublishedInput(root, staged, key string) bool {
	stage, stageErr := os.Lstat(staged)
	destination, destinationErr := os.Lstat(filepath.Join(root, filepath.FromSlash(key)))
	return stageErr == nil && destinationErr == nil && stage.Mode().IsRegular() &&
		destination.Mode().IsRegular() && os.SameFile(stage, destination)
}
