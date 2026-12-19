package terraform

import (
	"crypto/rand"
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

// CanRestartLocalCopy permits new review only when the previous local copy
// left neither destination files nor records that could require recovery.
func (s *Session) CanRestartLocalCopy(base string) bool {
	defer perf.Track(nil, "migration.Session.CanRestartLocalCopy")()
	if s.Phase != "copying" || s.Destination.Backend != localBackend || s.Destination.Final {
		return false
	}
	for _, name := range []string{"atmos.yaml", "components", "stacks", ".atmos/states", ".atmos/migrations/adoption.lock"} {
		if _, err := os.Lstat(filepath.Join(base, name)); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return hasOnlyGuidedReviewFiles(base)
}

func hasOnlyGuidedReviewFiles(base string) bool {
	if safePath(base, sessionPath) != nil {
		return false
	}
	entries, err := os.ReadDir(filepath.Dir(filepath.Join(base, sessionPath)))
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || (entry.Name() != "session.json" && entry.Name() != "inventory.json") {
			return false
		}
	}
	return true
}

// CanStartLocalEvaluation allows a separate state generation for completed local workspace copies.
func (s *Session) CanStartLocalEvaluation() bool {
	defer perf.Track(nil, "migration.Session.CanStartLocalEvaluation")()
	return s.Phase == "verified" && s.Destination.Backend == localBackend && !s.Destination.Final &&
		!s.Destination.History && len(s.Workspaces) > 0 && len(s.Stacks) == 0 && len(s.Deployments) == 0
}

// NewLocalEvaluation retains the source selection and uses a create-only state namespace.
func (s *Session) NewLocalEvaluation() *Session {
	defer perf.Track(nil, "migration.Session.NewLocalEvaluation")()
	next := *s
	next.Originals = nil
	next.Observed = ""
	next.Phase = "review"
	next.Destination.KeyTemplate = "evaluation/" + rand.Text() + "/{id}/terraform.tfstate"
	return &next
}

// ArchiveEvaluation retains a protected prior checkpoint before a new one is saved.
func (s *Session) ArchiveEvaluation(base string) error {
	defer perf.Track(nil, "migration.Session.ArchiveEvaluation")()
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return saveReceipt(base, filepath.Join(filepath.Dir(sessionPath), "evaluation-"+digest(data)+".json"), data)
}
