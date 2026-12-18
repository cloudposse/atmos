package terraform

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	core "github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Session deliberately has no token, import ID, configuration body or authorization.
// A digest records an observation. It never grants permission to execute.
type Session struct {
	Source                          core.Source
	Host, Pin, Organization         string
	Workspaces, Stacks, Deployments []string
	Destination                     Destination
	Originals                       []Original
	Observed, Phase                 string
}

const (
	sessionLimit = 1 << 20
	sessionPath  = ".atmos/migrations/guided/session.json"
)

func LoadSession(base string) (*Session, error) {
	defer perf.Track(nil, "migration.LoadSession")()
	if safePath(base, sessionPath) != nil {
		return nil, ErrCollision
	}
	path := filepath.Join(base, sessionPath)
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&otherPermissions != 0 || st.Size() > sessionLimit {
		return nil, ErrCollision
	}
	return readSession(path)
}

func readSession(path string) (*Session, error) {
	data, err := os.ReadFile(path)
	var s Session
	if err != nil || core.Decode(data, &s) != nil || !core.ValidID(s.Organization) || s.Pin == "" || len(s.Originals) == 0 {
		return nil, core.ErrInvalid
	}
	return &s, nil
}

func (s *Session) Save(base string) error {
	defer perf.Track(nil, "migration.Session.Save")()
	if safePath(base, sessionPath) != nil {
		return ErrCollision
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return saveReceipt(base, sessionPath, data)
}
