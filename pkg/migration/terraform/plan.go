package terraform

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	core "github.com/cloudposse/atmos/pkg/migration"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
)

var (
	ErrTarget        = errors.New("unsupported or incomplete migration destination")
	ErrCollision     = errors.New("destination is occupied or different from the reviewed migration")
	ErrChanged       = errors.New("source, configuration or approval changed, review a fresh plan")
	ErrUnsupported   = errors.New("unsupported or ambiguous resource evidence")
	ErrInputs        = errors.New("provide exact component directories and reviewed address-to-import inputs for every selected Stack instance")
	ErrCompatibility = errors.New("engine cannot read the selected snapshot or original configuration")
)

const (
	nameLength   = 16
	localBackend = "local"
	s3Backend    = "s3"
	azureBackend = "azurerm"
)

type Destination struct {
	KeyTemplate     string `json:"key_template,omitempty"`
	Workspace       string `json:"terraform_workspace,omitempty"`
	WorkspacePrefix string `json:"workspace_key_prefix,omitempty"`
	History         bool   `json:"history,omitempty"`
	HistoryPrefix   string `json:"history_prefix,omitempty"`
	Final           bool   `json:"final_copy,omitempty"`
	Profile         string `json:"profile,omitempty"`
	ExpectedAccount string `json:"aws_account,omitempty"`
	KMS             string `json:"kms_key_id,omitempty"`
	Backend         string `json:"backend"`
	Engine          string `json:"engine"`
	Bucket          string `json:"bucket,omitempty"`
	Region          string `json:"region,omitempty"`
	Account         string `json:"storage_account,omitempty"`
	Container       string `json:"container,omitempty"`
	Subscription    string `json:"subscription,omitempty"`
	ResourceGroup   string `json:"resource_group,omitempty"`
}

type Fetch func(context.Context, *adoption.Request) (*adoption.Evidence, error)

const azureProtection = "If the container is missing, provisioning creates it and enables blob versioning and at least 30 days of soft delete across the entire storage account, including an existing account. Pre-create the container to avoid account-wide changes."

type Plan struct {
	AccountChanges string `json:"account_changes,omitempty"`
	baseline       string
	staged         map[string]*stagedRoot
	siblings       []Target
	replacement    *localReplacement
	Replaces       map[string]string `json:"replaces,omitempty"`
	Failed         []string          `json:"failed,omitempty"`
	NoState        []string          `json:"no_state,omitempty"`
	MetadataOnly   bool              `json:"metadata_only,omitempty"`
	Schema         int               `json:"schema"`
	Project        string            `json:"project"`
	Source         core.Source       `json:"source"`
	Organization   string            `json:"organization"`
	Endpoint       string            `json:"endpoint"`
	Destination    Destination       `json:"destination"`
	Targets        []Target          `json:"targets"`
	Files          map[string]string `json:"files"`
	Digest         string            `json:"digest"`
}
type Target struct {
	OriginalDigest      string                 `json:"original_digest,omitempty"`
	CopyFiles           []string               `json:"copy_files,omitempty"`
	Adjustments         []string               `json:"adjustments,omitempty"`
	Identity            string                 `json:"identity,omitempty"`
	Workspace           string                 `json:"terraform_workspace"`
	BackendKey          string                 `json:"backend_key"`
	State               *adoption.StateVersion `json:"state,omitempty"`
	Selection           adoption.Selection     `json:"selection"`
	Component           string                 `json:"component,omitempty"`
	Name                string                 `json:"name"`
	Key                 string                 `json:"key"`
	Fingerprint         string                 `json:"source_digest"`
	Addresses           []string               `json:"addresses"`
	Directory           string                 `json:"directory,omitempty"`
	Stack               string                 `json:"stack,omitempty"`
	ConfigurationDigest string                 `json:"configuration_digest,omitempty"`
	ImportDigest        string                 `json:"import_digest,omitempty"`
	Method              string                 `json:"method"`
	imports             []Import
	config              map[string][]byte
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func (d *Destination) valid() bool {
	if d.Engine != "terraform" && d.Engine != "tofu" {
		return false
	}
	switch d.Backend {
	case localBackend:
		return true
	case s3Backend:
		return core.ValidID(d.Bucket) && core.ValidID(d.Region)
	case azureBackend:
		return validAzure(d)
	default:
		return false
	}
}

// Preview binds the precise write set and immutable evidence to a digest. No
// plugin output is interpreted as an executable, path or configuration fragment.
func (i *Inventory) Preview(ctx context.Context, project string, filter *Selection, d *Destination, fetch Fetch) (*Plan, error) {
	defer perf.Track(nil, "migration.Inventory.Preview")()
	if !core.ValidProject(project) || !d.valid() {
		return nil, ErrTarget
	}
	selected, err := i.Select(filter)
	if err != nil {
		return nil, err
	}
	p := &Plan{Schema: 1, Project: project, Source: i.Source, Organization: i.Organization, Endpoint: i.Endpoint, Destination: *d, Files: map[string]string{}}
	scope := selected
	selected, inputs, err := filter.narrow(selected)
	if err != nil {
		return nil, err
	}
	if err = p.batch(ctx, selected, filter.Parallel, fetch); err != nil {
		return p, err
	}
	if err = p.bindInputs(inputs); err != nil {
		return nil, err
	}
	if err = p.reviewSiblings(scope, filter); err != nil {
		return nil, err
	}
	if err = p.render(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	p.Digest = digest(b)
	return p, nil
}

func (p *Plan) expand(s *adoption.Selection, ev *adoption.Evidence) error {
	if !validEvidence(s, ev) {
		return ErrChanged
	}
	groups := map[string][]adoption.Object{}
	if s.Kind == "workspaces" && len(ev.Objects) == 0 {
		groups[""] = nil
	} else if s.Kind != "stack-deployments" || len(ev.Objects) == 0 {
		return ErrUnsupported
	}
	for _, o := range ev.Objects {
		if o.Component == "" || o.Address == "" {
			return ErrUnsupported
		}
		groups[o.Component] = append(groups[o.Component], o)
	}
	return p.addGroups(groups, s, ev.Digest)
}

func (p *Plan) addGroups(groups map[string][]adoption.Object, s *adoption.Selection, fingerprint string) error {
	for _, component := range slices.Sorted(maps.Keys(groups)) {
		objects := groups[component]
		slices.SortFunc(objects, func(a, b adoption.Object) int { return cmp.Compare(a.Address, b.Address) })
		identity := strings.Join([]string{p.Source.Package, p.Endpoint, p.Organization, s.Kind, s.ID, component}, "/")
		name := "adopt-" + digest([]byte(identity))[:nameLength]
		key := "atmos/" + name + "/terraform.tfstate"
		if p.Destination.Backend == localBackend {
			key = ".atmos/states/" + name + "/terraform.tfstate"
		}
		t := Target{Selection: *s, Name: name, Key: key, Component: component, Fingerprint: fingerprint}
		for j := range objects {
			if j > 0 && objects[j-1].Address == objects[j].Address {
				return ErrCollision
			}
			t.Addresses = append(t.Addresses, objects[j].Address)
		}
		p.Targets = append(p.Targets, t)
	}
	return nil
}

func (d *Destination) settings(key string) map[string]any {
	switch d.Backend {
	case s3Backend:
		settings := map[string]any{"bucket": d.Bucket, "key": key, "region": d.Region, "use_lockfile": true, "encrypt": true}
		for k, v := range map[string]string{"workspace_key_prefix": d.WorkspacePrefix, "profile": d.Profile, "kms_key_id": d.KMS} {
			if v != "" {
				settings[k] = v
			}
		}
		return settings
	case azureBackend:
		return map[string]any{"storage_account_name": d.Account, "container_name": d.Container, "resource_group_name": d.ResourceGroup, "subscription_id": d.Subscription, "key": key, "use_azuread_auth": true}
	default:
		return map[string]any{"path": "../../../" + key}
	}
}

func (p *Plan) render() error {
	if p.Destination.Backend == azureBackend {
		p.AccountChanges = azureProtection
	}
	owners := map[string]bool{}
	stacks := map[string]map[string]any{}
	names := map[string]string{}
	for j := range p.Targets {
		t := &p.Targets[j]
		if err := p.reserve(t, owners); err != nil {
			return err
		}
		if t.Directory == "" {
			continue
		}
		if err := p.addRenderedComponent(t, stacks, names); err != nil {
			return err
		}
	}
	if err := p.renderSiblings(owners, stacks, names); err != nil {
		return err
	}
	for name, components := range stacks {
		if err := p.renderStack(name, components); err != nil {
			return err
		}
	}
	return nil
}

func (p *Plan) addRenderedComponent(t *Target, stacks map[string]map[string]any, names map[string]string) error {
	name := cmp.Or(t.Stack, t.Directory)
	folded := strings.ToLower(name)
	if prior := names[folded]; prior != "" && prior != name {
		return ErrCollision
	}
	names[folded] = name
	if stacks[name] == nil {
		stacks[name] = map[string]any{}
	}
	component, err := p.renderComponent(t)
	if err != nil {
		return err
	}
	stacks[name][t.Directory] = component
	return nil
}

func (p *Plan) renderComponent(t *Target) (map[string]any, error) {
	config := p.Destination.settings(t.BackendKey)
	prefix := "components/terraform/" + t.Directory + "/"
	b, err := json.MarshalIndent(map[string]any{"terraform": map[string]any{"backend": map[string]any{p.Destination.Backend: config}}}, "", "  ")
	if err != nil {
		return nil, err
	}
	p.Files[prefix+"backend.tf.json"] = string(b) + "\n"
	return map[string]any{"command": p.Destination.Engine, "metadata": map[string]any{"terraform_workspace": t.Workspace}, "backend_type": p.Destination.Backend, "backend": map[string]any{p.Destination.Backend: config}, "provision": map[string]any{"backend": map[string]bool{"enabled": p.Destination.Backend != localBackend}}}, nil
}

func (p *Plan) renderStack(name string, components map[string]any) error {
	stack := map[string]any{"name": name, "components": map[string]any{"terraform": components}}
	var raw bytes.Buffer
	encoder := yaml.NewEncoder(&raw)
	encoder.SetIndent(2)
	if err := encoder.Encode(stack); err != nil {
		return err
	}
	p.Files["stacks/deploy/"+name+".yaml"] = raw.String()
	return nil
}

const scaffold = `base_path: .
components:
  terraform:
    base_path: components/terraform
    auto_generate_backend_file: false
stacks:
  base_path: stacks
  included_paths: ["deploy/**/*"]
`

// BindProject includes the baseline in approval and rejects unmanaged collisions.
func (p *Plan) BindProject(base string) error {
	defer perf.Track(nil, "migration.Plan.BindProject")()
	if err := p.loadConfigurations(base); err != nil {
		return err
	}
	cfg, err := os.ReadFile(filepath.Join(base, "atmos.yaml"))
	if errors.Is(err, os.ErrNotExist) || string(cfg) == scaffold {
		if len(p.Files) > 0 {
			p.Files["atmos.yaml"] = scaffold
		}
		cfg = []byte(scaffold)
	} else if err != nil {
		return err
	}
	p.baseline = digest(cfg)
	p.Digest = ""
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	p.Digest = digest(append(data, cfg...))
	return p.checkFiles(base, false)
}

func validAzure(d *Destination) bool {
	return core.ValidID(d.Account) && core.ValidID(d.Container) && core.ValidID(d.Subscription) && core.ValidID(d.ResourceGroup)
}

func validEvidence(s *adoption.Selection, ev *adoption.Evidence) bool {
	if ev == nil || ev.Revision != s.Revision || len(ev.Digest) != sha256.Size*2 || len(ev.Snapshot) != 0 {
		return false
	}
	_, err := hex.DecodeString(ev.Digest)
	return err == nil
}

// Reconstruct only the shared manifest from the original reviewed mappings.
// Siblings never enter the retry's fetch, state, backend or execution sets.
func (p *Plan) reviewSiblings(scope []adoption.Selection, filter *Selection) error {
	if len(filter.Retry) == 0 {
		return nil
	}
	stacks, dirs := map[string]bool{}, map[string]bool{}
	for j := range p.Targets {
		t := &p.Targets[j]
		if t.Directory != "" {
			stacks[stackName(t.Stack, t.Directory)] = true
			dirs[strings.ToLower(t.Directory)] = true
		}
	}
	for j := range filter.Inputs {
		m := &filter.Inputs[j]
		if slices.Contains(filter.Retry, m.Unit) || !stacks[stackName(m.Stack, m.Directory)] {
			continue
		}
		dir := strings.ToLower(m.Directory)
		if !core.ValidProject(m.Directory) || dirs[dir] {
			return ErrInputs
		}
		dirs[dir] = true
		if err := p.reviewSibling(scope, m); err != nil {
			return err
		}
	}
	return nil
}

func (p *Plan) reviewSibling(scope []adoption.Selection, m *Mapping) error {
	var unit *adoption.Selection
	for j := range scope {
		if scope[j].ID == m.Unit {
			if unit != nil {
				return ErrInputs
			}
			unit = &scope[j]
		}
	}
	if unit == nil || (unit.Kind == workspaceUnit) != (m.Component == "") || unit.Revision == "" {
		return ErrInputs
	}
	sibling := Plan{Source: p.Source, Endpoint: p.Endpoint, Organization: p.Organization, Destination: p.Destination}
	if err := sibling.addGroups(map[string][]adoption.Object{m.Component: nil}, unit, ""); err != nil {
		return err
	}
	target := sibling.Targets[0]
	target.Directory, target.Stack = m.Directory, m.Stack
	p.siblings = append(p.siblings, target)
	return nil
}

func (p *Plan) renderSiblings(owners map[string]bool, stacks map[string]map[string]any, names map[string]string) error {
	for j := range p.siblings {
		sibling := &p.siblings[j]
		if err := p.reserve(sibling, owners); err != nil {
			return err
		}
		if err := p.addRenderedComponent(sibling, stacks, names); err != nil {
			return err
		}
		delete(p.Files, "components/terraform/"+sibling.Directory+"/backend.tf.json")
	}
	return nil
}
