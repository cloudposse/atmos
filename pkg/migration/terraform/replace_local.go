package terraform

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/perf"
)

const missingGeneratedFile = "missing"

type localReplacement struct {
	stateKey string
	stateSum string
	files    map[string][]byte
}

type localStateRecord struct {
	Workspace string `json:"workspace"`
	Name      string `json:"name"`
	Key       string `json:"key"`
	SHA256    string `json:"sha256"`
	State     struct {
		ID string `json:"id"`
	} `json:"state"`
}

// ReviewLocalReplacement authorizes review of generated files from a single
// verified local workspace copy. It reads the old state but never replaces it.
func (p *Plan) ReviewLocalReplacement(base string, previous *Session) error {
	defer perf.Track(nil, "terraform.Plan.ReviewLocalReplacement")()
	if !previous.CanStartLocalEvaluation() || len(previous.Originals) != 1 || len(p.Targets) != 1 || p.Destination.Backend != localBackend {
		return ErrCollision
	}
	t := &p.Targets[0]
	o := &previous.Originals[0]
	if !matchesPreviousCopy(t, o) {
		return ErrCollision
	}
	before, err := p.readLocalReplacement(base, t, previous)
	if err != nil {
		return err
	}
	p.replacement = before
	p.Replaces = map[string]string{before.stateKey: before.stateSum}
	for path, data := range before.files {
		p.Replaces[path] = missingGeneratedFile
		if data != nil {
			p.Replaces[path] = digest(data)
		}
	}
	return nil
}

func matchesPreviousCopy(t *Target, o *Original) bool {
	return t.Method == snapshotMethod && t.Selection.ID == o.Unit && t.Directory == o.Directory &&
		stackName(t.Stack, t.Directory) == stackName(o.Stack, o.Directory)
}

func stackName(stack, directory string) string {
	if stack != "" {
		return stack
	}
	return directory
}

func (p *Plan) readLocalReplacement(base string, t *Target, previous *Session) (*localReplacement, error) {
	backendFile := "components/terraform/" + t.Directory + "/backend.tf.json"
	stackFile := "stacks/deploy/" + stackName(t.Stack, t.Directory) + ".yaml"
	key, err := p.previousLocalKey(t, previous)
	if err != nil || key == t.Key {
		return nil, ErrCollision
	}
	backend, err := readOptionalReplacementFile(base, backendFile)
	if err != nil {
		return nil, err
	}
	if !matchesPriorBackend(backend, key) {
		return nil, fmt.Errorf("%w: %q is no longer the generated backend", ErrCollision, backendFile)
	}
	sum, err := p.verifyPriorLocalState(base, key, t, previous)
	if err != nil {
		return nil, err
	}
	stack, err := readOptionalReplacementFile(base, stackFile)
	if err != nil {
		return nil, err
	}
	if stack != nil && !matchesPriorStack(stack, t, previous, key) {
		return nil, fmt.Errorf("%w: %q is no longer the generated stack", ErrCollision, stackFile)
	}
	return &localReplacement{stateKey: key, stateSum: sum, files: map[string][]byte{backendFile: backend, stackFile: stack}}, nil
}

// BindVerifiedReplacement reviews the project against its newly published files.
func (p *Plan) BindVerifiedReplacement(base string) error {
	defer perf.Track(nil, "terraform.Plan.BindVerifiedReplacement")()
	p.replacement = nil
	p.Replaces = nil
	return p.BindProject(base)
}

func (p *Plan) previousLocalKey(t *Target, previous *Session) (string, error) {
	prior := *t
	prior.Key = ".atmos/states/" + t.Name + "/terraform.tfstate"
	plan := Plan{Destination: previous.Destination, Organization: p.Organization}
	err := plan.resolveKey(&prior)
	return prior.Key, err
}

// IsReplacingLocalEvaluation reports whether adoption will switch a verified local evaluation.
func (p *Plan) IsReplacingLocalEvaluation() bool {
	defer perf.Track(nil, "terraform.Plan.IsReplacingLocalEvaluation")()
	return p.replacement != nil
}

// RestoresGeneratedFiles reports whether replacement will recreate a removed generated file.
func (p *Plan) RestoresGeneratedFiles() bool {
	defer perf.Track(nil, "terraform.Plan.RestoresGeneratedFiles")()
	for _, value := range p.Replaces {
		if value == missingGeneratedFile {
			return true
		}
	}
	return false
}

func matchesPriorBackend(data []byte, key string) bool {
	if data == nil {
		return true
	}
	actual, err := priorLocalStateKey(data)
	return err == nil && actual == key
}

func priorLocalStateKey(data []byte) (string, error) {
	var config struct {
		Terraform struct {
			Backend struct {
				Local struct{ Path string } `json:"local"`
			} `json:"backend"`
		} `json:"terraform"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if !json.Valid(data) || decoder.Decode(&config) != nil {
		return "", ErrCollision
	}
	key := strings.TrimPrefix(config.Terraform.Backend.Local.Path, "../../../")
	if !strings.HasPrefix(config.Terraform.Backend.Local.Path, "../../../.atmos/states/") ||
		!validKey(strings.TrimPrefix(key, ".atmos/states/")) || !strings.HasSuffix(key, "/terraform.tfstate") {
		return "", ErrCollision
	}
	return key, nil
}

func (p *Plan) verifyPriorLocalState(base, key string, t *Target, previous *Session) (string, error) {
	raw, err := readReplacementFile(base, key+".metadata.json")
	if err != nil {
		return "", err
	}
	var record localStateRecord
	if json.Unmarshal(raw, &record) != nil || record.Workspace != t.Selection.ID || record.Name != t.Selection.Name || record.Key != key || !safeSegment.MatchString(record.State.ID) {
		return "", ErrCollision
	}
	prior := *t
	prior.Key = key
	prior.Selection.Revision = record.State.ID
	prior.Fingerprint = record.SHA256
	priorPlan := *p
	priorPlan.Destination = previous.Destination
	receipt, err := readReplacementFile(base, priorPlan.receipt(&prior))
	if err != nil || string(receipt) != record.SHA256 {
		return "", ErrCollision
	}
	if err = checkPriorStateBytes(base, key, record.SHA256); err != nil {
		return "", err
	}
	return record.SHA256, nil
}

func checkPriorStateBytes(base, key, want string) error {
	if _, err := os.Lstat(filepath.Join(base, filepath.Dir(key), "."+filepath.Base(key)+".lock.info")); !errors.Is(err, os.ErrNotExist) {
		return ErrLocked
	}
	state, err := readReplacementFile(base, key)
	if err != nil || digest(state) != want {
		return fmt.Errorf("%w: prior local state %q changed", ErrCollision, key)
	}
	return nil
}

func matchesPriorStack(data []byte, t *Target, previous *Session, key string) bool {
	var got map[string]any
	if yaml.Unmarshal(data, &got) != nil {
		return false
	}
	priorPlan := Plan{Destination: previous.Destination, Files: map[string]string{}}
	prior := *t
	prior.BackendKey = key
	component, err := priorPlan.renderComponent(&prior)
	if err != nil {
		return false
	}
	name := stackName(t.Stack, t.Directory)
	want := map[string]any{"name": name, "components": map[string]any{"terraform": map[string]any{t.Directory: component}}}
	if equalStackMaps(got, want) {
		return true
	}
	delete(want, "name")
	want["vars"] = map[string]any{"stage": name}
	if equalStackMaps(got, want) {
		return true
	}
	delete(component, "command")
	return equalStackMaps(got, want)
}

func equalStackMaps(got, want map[string]any) bool {
	raw, err := yaml.Marshal(want)
	if err != nil {
		return false
	}
	var normalized map[string]any
	return yaml.Unmarshal(raw, &normalized) == nil && reflect.DeepEqual(got, normalized)
}

func readReplacementFile(base, path string) ([]byte, error) {
	b, err := readOptionalReplacementFile(base, path)
	if err == nil && b == nil {
		err = fmt.Errorf("%w: cannot read %q", ErrCollision, path)
	}
	return b, err
}

func readOptionalReplacementFile(base, path string) ([]byte, error) {
	if err := safePath(base, path); err != nil {
		return nil, fmt.Errorf("%w: unsafe path %q", err, path)
	}
	b, err := os.ReadFile(filepath.Join(base, path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read %q", ErrCollision, path)
	}
	return b, nil
}

func unchangedGeneratedFile(prior, current []byte) bool {
	return (prior == nil) == (current == nil) && bytes.Equal(prior, current)
}

func (p *Plan) publishReplacement(base string) error {
	prior := p.replacement
	if err := checkPriorStateBytes(base, prior.stateKey, prior.stateSum); err != nil {
		return err
	}
	if err := p.checkFiles(base, false); err != nil {
		return err
	}
	backup := filepath.Join(".atmos", "migrations", p.Project, "replacement-"+p.Digest)
	if err := backUpGeneratedFiles(base, backup, prior.files); err != nil {
		return err
	}
	if err := p.publish(base); err != nil {
		return err
	}
	for _, path := range slices.Sorted(maps.Keys(prior.files)) {
		if err := p.replaceGeneratedFile(base, path, backup); err != nil {
			return err
		}
	}
	return nil
}

func (p *Plan) replaceGeneratedFile(base, path, backup string) error {
	prior := p.replacement.files[path]
	current, err := readOptionalReplacementFile(base, path)
	if err != nil || !unchangedGeneratedFile(prior, current) {
		return fmt.Errorf("%w: %q changed during replacement, review backup %q", ErrCollision, path, backup)
	}
	data := []byte(p.Files[path])
	if prior == nil {
		return createFile(base, path, data)
	}
	return displaceGeneratedFile(base, path, backup, prior, data)
}

func backUpGeneratedFiles(base, backup string, files map[string][]byte) error {
	for path, data := range files {
		if data == nil {
			continue
		}
		out := filepath.Join(backup, path)
		existing, err := readReplacementFile(base, out)
		if err == nil && bytes.Equal(existing, data) {
			continue
		}
		if err := createFile(base, out, data); err != nil {
			return err
		}
	}
	return nil
}

// CheckPublishedFiles requires every generated file and staged root before a
// pending replacement may resume as read-only verification.
func (p *Plan) CheckPublishedFiles(base string) error {
	defer perf.Track(nil, "terraform.Plan.CheckPublishedFiles")()
	return p.checkFiles(base, true)
}

// Move the actual occupant to a private recovery path before create-only
// publication. A concurrent save must never be overwritten, even on rollback.
func displaceGeneratedFile(base, path, backup string, prior, data []byte) error {
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	dir := filepath.Join(backup, "displaced-"+rand.Text())
	if err = root.Mkdir(dir, privateDirectory); err != nil {
		return err
	}
	displaced := filepath.Join(dir, filepath.Base(path))
	if err = root.Rename(path, displaced); err != nil {
		return fmt.Errorf("%w: move %q: %w", ErrCollision, path, err)
	}
	actual, err := readReplacementFile(base, displaced)
	if err != nil || !bytes.Equal(prior, actual) {
		if err == nil {
			_ = root.Link(displaced, path)
		}
		return fmt.Errorf("%w: %q changed during publication, recover from %q", ErrCollision, path, displaced)
	}
	if err = createFile(base, path, data); err != nil {
		return fmt.Errorf("%w: publish %q, recover from %q: %w", ErrCollision, path, displaced, err)
	}
	return nil
}
