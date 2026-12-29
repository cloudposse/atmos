package migration

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	privateDirectory = 0o700
	privateFile      = 0o600
)

var projectName = regexp.MustCompile(`^[a-zA-Z0-9][-a-zA-Z0-9_]{0,63}$`)

func ValidProject(name string) bool {
	defer perf.Track(nil, "migration.ValidProject")()
	return projectName.MatchString(name)
}

// Open only real directories below the project. Never follow a checkout's .atmos symlink.
func storage(base, project string, create bool) (*os.Root, error) {
	if !ValidProject(project) {
		return nil, ErrInvalid
	}
	dir := base
	for _, part := range []string{".atmos", "migrations", project} {
		dir = filepath.Join(dir, part)
		if create {
			if err := os.Mkdir(dir, privateDirectory); err != nil && !os.IsExist(err) {
				return nil, err
			}
		}
		st, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !st.IsDir() {
			return nil, ErrInvalid
		}
	}
	return os.OpenRoot(dir)
}

func Save(base, project string, i *Inventory) error {
	defer perf.Track(nil, "migration.Save")()
	if err := i.Normalize(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(i, "", "  ")
	if err != nil || len(data) >= protocol.MaxSize {
		return ErrInvalid
	}
	root, err := storage(base, project, true)
	if err != nil {
		return err
	}
	defer root.Close()
	tmp := "inventory-" + rand.Text() + ".tmp"
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFile)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }()
	_, err = file.Write(append(data, '\n'))
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(tmp, "inventory.json")
}

func Load(base, project string) (*Inventory, error) {
	defer perf.Track(nil, "migration.Load")()
	root, err := storage(base, project, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open("inventory.json")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, protocol.MaxSize+1))
	if err != nil {
		return nil, err
	}
	i := new(Inventory)
	if err := Decode(data, i); err != nil {
		return nil, err
	}
	return i, i.Normalize()
}
