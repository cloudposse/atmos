package terraform

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
)

// LocalExport selects standalone state files before BindProject seals the review.
// Saved sessions without an export path keep their original internal keys.
func (p *Plan) LocalExport(base, pattern string, fresh bool) error {
	defer perf.Track(nil, "migration.Plan.LocalExport")()
	if !p.canExportLocally(pattern) {
		return ErrTarget
	}
	seen := map[string]bool{}
	for i := range p.Targets {
		t := &p.Targets[i]
		if t.Selection.Kind != workspaceUnit || t.Method != snapshotMethod {
			return ErrTarget
		}
		key := pattern
		if pattern == "{workspace}.tfstate" {
			if !safeSegment.MatchString(t.Selection.Name) {
				return ErrTarget
			}
			key = t.Selection.Name + ".tfstate"
		}
		if seen[strings.ToLower(key)] {
			return ErrCollision
		}
		seen[strings.ToLower(key)] = true
		if err := checkExportPath(base, key, fresh); err != nil {
			return err
		}
		t.Key, t.BackendKey = key, key
	}
	return nil
}

func checkExportPath(base, key string, fresh bool) error {
	if !validKey(key) || !strings.HasSuffix(key, ".tfstate") || !filepath.IsLocal(key) {
		return ErrTarget
	}
	if err := safePath(base, key); err != nil {
		return err
	}
	if fresh {
		if _, err := os.Lstat(filepath.Join(base, key)); !errors.Is(err, os.ErrNotExist) {
			return ErrCollision
		}
	}
	return checkExportDirectories(base, key)
}

func checkExportDirectories(base, key string) error {
	for _, part := range strings.Split(key, "/") {
		entries, err := os.ReadDir(base)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return ErrCollision
		}
		for _, entry := range entries {
			name := strings.ToLower(entry.Name())
			if name == ".terraform" || strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json") {
				return ErrCollision
			}
		}
		base = filepath.Join(base, part)
	}
	return nil
}

func (p *Plan) canExportLocally(pattern string) bool {
	d := &p.Destination
	return d.Backend == localBackend && !d.History && d.KeyTemplate == "" && len(p.Files) == 0 && (len(p.Targets) <= 1 || pattern == "{workspace}.tfstate")
}
