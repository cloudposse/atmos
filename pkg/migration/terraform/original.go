package terraform

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	core "github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/migration/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
)

const terraformDir = "terraform"

// Original identifies a reviewed root. Its contents never enter the checkpoint.
type Original struct {
	Path      string
	Directory string
	Unit      string
	Component string
}

type stagedRoot struct {
	path      string
	rawDigest string
	files     map[string][]byte
	edits     []string
}

// BindOriginals keeps copies in memory until Execute publishes the approved files.
func (p *Plan) BindOriginals(base string, originals []Original) error {
	defer perf.Track(nil, "migration.Plan.BindOriginals")()
	if len(originals) != p.ConfiguredCount() {
		return ErrInputs
	}
	p.staged = map[string]*stagedRoot{}
	for _, o := range originals {
		if !p.matchesOriginal(base, o) || p.staged[o.Directory] != nil {
			return ErrInputs
		}
		root, err := stageOriginal(o.Path)
		if err != nil {
			return err
		}
		p.staged[o.Directory] = root
	}
	return p.BindProject(base)
}

func stageOriginal(path string) (*stagedRoot, error) {
	if !filepath.IsAbs(path) {
		return nil, errConfiguration
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != filepath.Clean(path) {
		return nil, errConfiguration
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, errConfiguration
	}
	defer root.Close()
	return readOriginal(root, path)
}

func readOriginal(root *os.Root, path string) (*stagedRoot, error) {
	s := &stagedRoot{path: path, files: map[string][]byte{}}
	originals := map[string]string{}
	limit := protocol.MaxSize
	err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		copyFile, skip := sourceFile(name, d, walkErr)
		if !copyFile {
			return skip
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() || info.Size() > int64(limit) {
			return errConfiguration
		}
		b, e := root.ReadFile(name)
		if e != nil || len(b) > limit {
			return errConfiguration
		}
		limit -= len(b)
		originals[name] = digest(b)
		return s.add(name, b)
	})
	if err != nil || !hasRoot(s.files) {
		return nil, errConfiguration
	}
	raw, _ := json.Marshal(originals)
	s.rawDigest = digest(raw)
	return s, nil
}

func (s *stagedRoot) add(name string, b []byte) error {
	if !strings.Contains(name, "/") && strings.HasSuffix(name, ".tf") {
		file, d := hclsyntax.ParseConfig(b, name, hcl.InitialPos)
		if d.HasErrors() {
			return errConfiguration
		}
		remove := s.adjustments(file, name)
		for _, r := range slices.Backward(remove) {
			b = slices.Concat(b[:r.Start.Byte], b[r.End.Byte:])
		}
	}
	if name == "backend.tf.json" || name != ".terraform.lock.hcl" && !safeConfiguration(name, b) {
		return errConfiguration
	}
	s.files[name] = b
	return nil
}

func (s *stagedRoot) check(base, dir string, require bool) error {
	now, err := stageOriginal(s.path)
	if err != nil || now.rawDigest != s.rawDigest {
		return ErrChanged
	}
	rel := filepath.Join("components", terraformDir, dir)
	if safePath(base, rel) != nil {
		return ErrCollision
	}
	dest := filepath.Join(base, rel)
	if _, err = os.Lstat(dest); errors.Is(err, os.ErrNotExist) && !require {
		return nil
	}
	if err != nil {
		return ErrCollision
	}
	return s.checkCopy(dest, require)
}

func (s *stagedRoot) checkCopy(dest string, require bool) error {
	seen := 0
	err := fs.WalkDir(os.DirFS(dest), ".", func(name string, d fs.DirEntry, e error) error {
		if e != nil || d.Type()&os.ModeSymlink != 0 {
			return ErrCollision
		}
		if d.IsDir() {
			return nil
		}
		if name == "backend.tf.json" {
			return nil
		}
		if err := s.matchFile(dest, name, d); err != nil {
			return err
		}
		seen++
		return nil
	})
	if err != nil || require && seen != len(s.files) {
		return ErrCollision
	}
	return nil
}

func (p *Plan) publishOriginals(base string) error {
	for dir, s := range p.staged {
		for name, b := range s.files {
			rel := filepath.Join("components", terraformDir, dir, name)
			if safePath(base, rel) != nil {
				return ErrCollision
			}
			if got, err := os.ReadFile(filepath.Join(base, rel)); err == nil && bytes.Equal(got, b) {
				continue
			}
			if err := createFile(base, rel, b); err != nil {
				return err
			}
		}
		if err := s.check(base, dir, true); err != nil {
			return err
		}
	}
	return nil
}

func (p *Plan) matchesOriginal(base string, o Original) bool {
	return separateRoot(base, o) && p.hasMapping(o)
}

func separateRoot(base string, o Original) bool {
	project, err := filepath.Abs(base)
	if err != nil || !core.ValidProject(o.Directory) {
		return false
	}
	project, err = filepath.EvalSymlinks(project)
	if err != nil {
		return false
	}
	// Never publish into or below a selected checkout.
	rel, err := filepath.Rel(o.Path, project)
	if err != nil || filepath.IsLocal(rel) {
		return false
	}
	// A checkout under the project could overlap a sibling target, state or scaffold.
	rel, err = filepath.Rel(project, o.Path)
	return err == nil && !filepath.IsLocal(rel)
}

func (p *Plan) hasMapping(o Original) bool {
	for j := range p.Targets {
		t := &p.Targets[j]
		if t.Directory == o.Directory && t.Selection.ID == o.Unit && t.Component == o.Component {
			return true
		}
	}
	return false
}

func sourceFile(name string, d fs.DirEntry, walkErr error) (bool, error) {
	if walkErr != nil || d.Type()&os.ModeSymlink != 0 {
		return false, errConfiguration
	}
	if d.IsDir() {
		if d.Name() == ".terraform" || d.Name() == ".git" || d.Name() == ".atmos" {
			return false, fs.SkipDir
		}
		return false, nil
	}
	return strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json") || name == ".terraform.lock.hcl", nil
}

func (s *stagedRoot) adjustments(file *hcl.File, name string) []hcl.Range {
	var remove []hcl.Range
	for _, block := range file.Body.(*hclsyntax.Body).Blocks {
		if block.Type != "terraform" {
			continue
		}
		for _, inner := range block.Body.Blocks {
			if inner.Type == "backend" || inner.Type == "cloud" {
				remove = append(remove, inner.Range())
				s.edits = append(s.edits, fmt.Sprintf("%s line %d: remove %s from copy", name, inner.Range().Start.Line, inner.Type))
			}
		}
	}
	return remove
}

func (s *stagedRoot) matchFile(dest, name string, d fs.DirEntry) error {
	expected, ok := s.files[name]
	if !ok || !d.Type().IsRegular() {
		return ErrCollision
	}
	got, e := os.ReadFile(filepath.Join(dest, name))
	if e != nil || !bytes.Equal(got, expected) {
		return ErrCollision
	}
	return nil
}
