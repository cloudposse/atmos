package terraform

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	core "github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/migration/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Mapping names an operator-controlled root under components/terraform.
// Import IDs are private inputs. Only the digest is exposed by Plan.
type Mapping struct {
	Unit      string   `json:"unit"`
	Component string   `json:"component,omitempty"`
	Directory string   `json:"directory"`
	Stack     string   `json:"stack,omitempty"`
	Imports   []Import `json:"imports,omitempty"`
}

type Import struct {
	Address string `json:"address"`
	ID      string `json:"id"`
}

const (
	snapshotMethod = "opaque-snapshot"
	importMethod   = "reviewed-imports"
	missingMethod  = "needs-reviewed-imports"
)

func ReadInputs(path string) ([]Mapping, error) {
	defer perf.Track(nil, "migration.ReadInputs")()
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > protocol.MaxSize {
		return nil, ErrInputs
	}
	b, err := readPrivate(path, st, protocol.MaxSize)
	var inputs []Mapping
	if err != nil || core.Decode(b, &inputs) != nil || len(inputs) == 0 {
		return nil, ErrInputs
	}
	return inputs, nil
}

func (p *Plan) bindInputs(inputs []Mapping) error {
	used := map[string]bool{}
	for i := range inputs {
		m := &inputs[i]
		dir := strings.ToLower(m.Directory)
		if !core.ValidProject(m.Directory) || used[dir] || (m.Stack != "" && !core.ValidProject(m.Stack)) {
			return ErrInputs
		}
		target, err := p.findTarget(m)
		if err != nil {
			return err
		}
		if err = target.bind(m); err != nil {
			return err
		}
		used[dir] = true
	}
	p.setDefaultMethods()
	return nil
}

func (p *Plan) setDefaultMethods() {
	for j := range p.Targets {
		t := &p.Targets[j]
		if t.Method == archiveMethod {
			continue
		}
		if t.Component == "" {
			t.Method = snapshotMethod
		} else if t.Directory == "" {
			t.Method = missingMethod
		}
	}
}

func (p *Plan) findTarget(m *Mapping) (*Target, error) {
	var found *Target
	for n := range p.Targets {
		t := &p.Targets[n]
		if t.Method == archiveMethod || t.Selection.ID != m.Unit || t.Component != m.Component {
			continue
		}
		if found != nil || t.Directory != "" {
			return nil, ErrInputs
		}
		found = t
	}
	if found == nil {
		return nil, ErrInputs
	}
	return found, nil
}

func (t *Target) bind(m *Mapping) error {
	if len(m.Imports) != len(t.Addresses) {
		return ErrInputs
	}
	t.Directory = m.Directory
	t.Stack = m.Stack
	if t.Component == "" {
		return nil
	}
	t.imports = slices.Clone(m.Imports)
	slices.SortFunc(t.imports, func(a, b Import) int { return cmp.Compare(a.Address, b.Address) })
	for n, item := range t.imports {
		if t.Addresses[n] != item.Address || !validImport(item) {
			return ErrInputs
		}
	}
	b, err := json.Marshal(t.imports)
	if err != nil {
		return ErrInputs
	}
	t.ImportDigest = digest(b)
	t.Method = importMethod
	return nil
}

func validImport(item Import) bool {
	_, diags := hclsyntax.ParseTraversalAbs([]byte(item.Address), "address", hcl.InitialPos)
	return !diags.HasErrors() && strings.TrimSpace(item.ID) != "" && !strings.ContainsAny(item.Address+item.ID, "\r\n\x00")
}

func (p *Plan) ConfiguredCount() int {
	defer perf.Track(nil, "migration.Plan.ConfiguredCount")()
	count := 0
	for i := range p.Targets {
		if p.Targets[i].Directory != "" {
			count++
		}
	}
	return count
}

func (p *Plan) loadConfigurations(base string) error {
	for j := range p.Targets {
		t := &p.Targets[j]
		if t.Directory == "" {
			continue
		}
		if s := p.staged[t.Directory]; s != nil {
			t.config = s.files
			t.CopyFiles = slices.Sorted(maps.Keys(s.files))
			t.Adjustments = s.edits
			t.OriginalDigest = s.rawDigest
			raw, _ := json.Marshal(s.files)
			t.ConfigurationDigest = digest(raw)
			continue
		}
		files, sum, err := configuration(base, t.Directory)
		if err != nil {
			return err
		}
		t.config = files
		t.ConfigurationDigest = sum
	}
	return nil
}

func (p *Plan) sameConfigurations(base string, require bool) error {
	for j := range p.Targets {
		t := &p.Targets[j]
		if t.Directory == "" {
			continue
		}
		if s := p.staged[t.Directory]; s != nil {
			if err := s.check(base, t.Directory, require); err != nil {
				return err
			}
			continue
		}
		_, sum, err := configuration(base, t.Directory)
		if err != nil || sum != t.ConfigurationDigest {
			return ErrChanged
		}
	}
	return nil
}

var errConfiguration = errors.New("use an original, self-contained Terraform root under components/terraform without a backend, cloud block, state, symlinks or external modules")

// Read the original configuration without exposing file contents in the plan.
// The engine receives a private copy and no original backend or state.
func configuration(base, directory string) (map[string][]byte, string, error) {
	rel := filepath.Join("components", "terraform", directory)
	if safePath(base, rel) != nil {
		return nil, "", ErrCollision
	}
	root, err := os.OpenRoot(filepath.Join(base, rel))
	if err != nil {
		return nil, "", errConfiguration
	}
	defer root.Close()
	return collectConfiguration(root)
}

func collectConfiguration(root *os.Root) (map[string][]byte, string, error) {
	files := map[string][]byte{}
	remaining := protocol.MaxSize
	err := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&os.ModeSymlink != 0 {
			return errConfiguration
		}
		if d.IsDir() {
			if d.Name() == ".terraform" || d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if path == "backend.tf.json" {
			return nil
		}
		b, err := readConfig(root, path, remaining)
		if err != nil {
			return err
		}
		remaining -= len(b)
		files[path] = b
		return nil
	})
	if err != nil || !hasRoot(files) {
		return nil, "", errConfiguration
	}
	raw, err := json.Marshal(files)
	return files, digest(raw), err
}

func hasRoot(files map[string][]byte) bool {
	for path := range files {
		if !strings.Contains(path, "/") && (strings.HasSuffix(path, ".tf") || strings.HasSuffix(path, ".tf.json")) {
			return true
		}
	}
	return false
}

func readConfig(root *os.Root, path string, remaining int) ([]byte, error) {
	st, err := root.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > int64(remaining) || strings.Contains(path, ".tfstate") {
		return nil, errConfiguration
	}
	b, err := root.ReadFile(path)
	if err != nil {
		return nil, errConfiguration
	}
	if strings.HasSuffix(path, ".tf") || strings.HasSuffix(path, ".tf.json") {
		if !safeConfiguration(path, b) {
			return nil, errConfiguration
		}
	}
	return b, nil
}

func safeConfiguration(path string, b []byte) bool {
	parser := hclparse.NewParser()
	parse := parser.ParseHCL
	if strings.HasSuffix(path, ".json") {
		parse = parser.ParseJSON
	}
	file, diags := parse(b, path)
	if diags.HasErrors() {
		return false
	}
	blocks, _, diags := file.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "terraform"}, {Type: "module", LabelNames: []string{"name"}}}})
	if diags.HasErrors() {
		return false
	}
	for _, block := range blocks.Blocks {
		if block.Type == "module" {
			if !localModule(filepath.Dir(path), block.Body) {
				return false
			}
			continue
		}
		tf, _, d := block.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "backend", LabelNames: []string{"type"}}, {Type: "cloud"}}})
		if d.HasErrors() || len(tf.Blocks) > 0 {
			return false
		}
	}
	return true
}

func localModule(dir string, body hcl.Body) bool {
	c, _, d := body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "source", Required: true}}})
	if d.HasErrors() {
		return false
	}
	value, diags := c.Attributes["source"].Expr.Value(nil)
	if diags.HasErrors() || !value.IsKnown() || value.IsNull() || value.Type().FriendlyName() != "string" {
		return false
	}
	path := value.AsString()
	return (strings.HasPrefix(path, "./") || strings.HasPrefix(path, "../")) && !strings.ContainsAny(path, `\:`) && filepath.IsLocal(filepath.Join(dir, path))
}

// Validate and read the same handle, including after a concurrent path replacement.
func readPrivate(path string, expected os.FileInfo, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil || !os.SameFile(st, expected) || !st.Mode().IsRegular() || !isPrivate(file, st) {
		return nil, ErrCollision
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, ErrCollision
	}
	return data, nil
}
