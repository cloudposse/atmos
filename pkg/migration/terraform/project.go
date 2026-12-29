package terraform

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	core "github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/perf"
)

const stackDirectory = "stacks"

// ExistingDestination recognizes the standard layout and literal component
// backends. Templates, credentials, custom endpoints and mixed backends are
// deliberately excluded from inference.
func ExistingDestination(base string) (Destination, error) {
	defer perf.Track(nil, "migration.ExistingDestination")()
	var found Destination
	if safePath(base, "atmos.yaml") != nil || safePath(base, stackDirectory) != nil {
		return found, ErrCollision
	}
	b, err := os.ReadFile(filepath.Join(base, "atmos.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return found, checkEmpty(base)
	}
	if err != nil || !standardLayout(b) {
		return found, ErrTarget
	}
	return scanExisting(base)
}

func checkEmpty(base string) error {
	for _, other := range []string{"atmos.yml", "atmos.json", "atmos.hcl", stackDirectory} {
		if _, err := os.Lstat(filepath.Join(base, other)); !errors.Is(err, os.ErrNotExist) {
			return ErrCollision
		}
	}
	return nil
}

func scanExisting(base string) (Destination, error) {
	var found Destination
	var err error
	root := filepath.Join(base, stackDirectory)
	if _, err = os.Stat(root); errors.Is(err, os.ErrNotExist) {
		return found, nil
	}
	err = scanStacks(root, &found)
	return found, err
}

func scanStacks(root string, found *Destination) error {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	return fs.WalkDir(dir.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&os.ModeSymlink != 0 {
			return ErrCollision
		}
		if d.IsDir() || !strings.HasSuffix(path, ".yaml") && !strings.HasSuffix(path, ".yml") {
			return nil
		}
		raw, err := dir.ReadFile(path)
		if err != nil {
			return err
		}
		return inferBackend(raw, found)
	})
}

func standardLayout(b []byte) bool {
	var cfg struct {
		Base       string `yaml:"base_path"`
		Components struct {
			Terraform struct {
				Path string `yaml:"base_path"`
				Auto bool   `yaml:"auto_generate_backend_file"`
			} `yaml:"terraform"`
		} `yaml:"components"`
		Stacks struct {
			Path     string   `yaml:"base_path"`
			Template string   `yaml:"name_template"`
			Included []string `yaml:"included_paths"`
		} `yaml:"stacks"`
	}
	if yaml.Unmarshal(b, &cfg) != nil {
		return false
	}
	return filepath.Clean(cfg.Base) == "." && filepath.ToSlash(filepath.Clean(cfg.Components.Terraform.Path)) == "components/terraform" && !cfg.Components.Terraform.Auto && filepath.Clean(cfg.Stacks.Path) == stackDirectory && supportedStackNaming(cfg.Stacks.Template) && len(cfg.Stacks.Included) == 1 && cfg.Stacks.Included[0] == "deploy/**/*"
}

func supportedStackNaming(template string) bool {
	return template == "" || template == "{{ .vars.stage }}"
}

func inferBackend(raw []byte, d *Destination) error {
	var doc struct {
		Components struct {
			Terraform map[string]struct {
				Kind   string                    `yaml:"backend_type"`
				Config map[string]map[string]any `yaml:"backend"`
			} `yaml:"terraform"`
		} `yaml:"components"`
	}
	if yaml.Unmarshal(raw, &doc) != nil {
		return ErrTarget
	}
	for _, unit := range doc.Components.Terraform {
		if unit.Kind == "" {
			continue
		}
		settings := unit.Config[unit.Kind]
		next := Destination{Backend: unit.Kind}
		for k, p := range map[string]*string{"bucket": &next.Bucket, "region": &next.Region, "container_name": &next.Container, "storage_account_name": &next.Account, "resource_group_name": &next.ResourceGroup, "subscription_id": &next.Subscription} {
			if v, ok := settings[k].(string); ok && core.ValidID(v) {
				*p = v
			}
		}
		if d.Backend != "" && *d != next {
			return ErrTarget
		}
		*d = next
	}
	return nil
}

// CheckExisting rejects changes to inferred backend settings on resume.
func (d *Destination) CheckExisting(base string) error {
	defer perf.Track(nil, "migration.Destination.CheckExisting")()
	found, err := ExistingDestination(base)
	if err != nil {
		return err
	}
	for _, pair := range [][2]string{{found.Backend, d.Backend}, {found.Bucket, d.Bucket}, {found.Region, d.Region}, {found.Account, d.Account}, {found.Container, d.Container}, {found.ResourceGroup, d.ResourceGroup}, {found.Subscription, d.Subscription}} {
		if pair[0] != "" && pair[0] != pair[1] {
			return ErrChanged
		}
	}
	return nil
}
