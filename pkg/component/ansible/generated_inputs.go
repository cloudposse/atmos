package ansible

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/provisioner/source"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terraform/generate"
)

const (
	generatedReceipt     = ".atmos/ansible-generated.json"
	generatedInputMode   = 0o600
	generatedReceiptMode = 0o600
)

type generatedInputs struct {
	Pending *inputChange      `json:"pending,omitempty"`
	Files   map[string]string `json:"files"`
}

// The checkout lock covers both validation and publication. Only unchanged
// outputs of a previous generation can be replaced. Never adopt a local file
// merely because it already contains the requested bytes.
func generateCheckoutInputs(root, dir string, info *schema.ConfigAndStacksInfo, plan map[string]any) error {
	if len(plan) == 0 {
		return nil
	}
	names := generate.GetGenerateFilenames(plan)
	if err := source.ValidateGeneratedPaths(root, dir, names); err != nil {
		return err
	}
	if err := source.ValidateGeneratedPaths(root, root, []string{generatedReceipt}); err != nil {
		return err
	}
	receipt := filepath.Join(root, generatedReceipt)
	previous, err := readGeneratedInputs(receipt)
	if err != nil {
		return err
	}
	if err := previous.recoverChange(root); err != nil {
		return err
	}
	pending, err := renderCheckoutInputs(root, dir, info, plan, names)
	if err != nil {
		return err
	}
	for key := range pending {
		if err := previous.checkDestination(filepath.Join(root, filepath.FromSlash(key)), key); err != nil {
			return err
		}
	}
	return previous.publish(root, pending)
}

func readGeneratedInputs(path string) (generatedInputs, error) {
	var result generatedInputs
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return generatedInputs{Files: map[string]string{}}, nil
	}
	if err != nil {
		return result, err
	}
	if err := json.Unmarshal(data, &result); err != nil || result.Files == nil {
		return result, fmt.Errorf("%w: invalid Ansible generation receipt %s", errUtils.ErrFileOperation, path)
	}
	return result, nil
}

func (g generatedInputs) checkDestination(path, key string) error {
	if strings.EqualFold(key, generatedReceipt) || strings.HasPrefix(strings.ToLower(key), generatedReceipt+"/") {
		return fmt.Errorf("%w: reserved generation path %s", errUtils.ErrFileOperation, key)
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !matchesInput(data, g.Files[key]) {
		return fmt.Errorf("%w: refusing to overwrite local file %s", errUtils.ErrFileOperation, key)
	}
	return nil
}

func (g generatedInputs) publish(root string, pending map[string][]byte) error {
	for key, data := range pending {
		path := filepath.Join(root, filepath.FromSlash(key))
		if err := g.checkDestination(path, key); err != nil {
			return err
		}
		current, err := os.ReadFile(path)
		if err == nil && bytes.Equal(current, data) && strings.HasPrefix(g.Files[key], inputPrefix) {
			if err := restrictInput(path); err != nil {
				return err
			}
			continue
		}
		if err := g.install(root, key, data); err != nil {
			return err
		}
	}
	return nil
}

func (g generatedInputs) save(root string) error {
	fs := &filesystem.OSFileSystem{}
	data, err := json.Marshal(g)
	if err != nil {
		return err
	}
	return fs.WriteFileAtomic(filepath.Join(root, generatedReceipt), data, generatedReceiptMode)
}

func renderCheckoutInputs(root, dir string, info *schema.ConfigAndStacksInfo, plan map[string]any, names []string) (map[string][]byte, error) {
	templates := generate.BuildTemplateContext(info)
	pending := map[string][]byte{}
	for _, name := range names {
		path := filepath.Join(dir, name)
		key, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		key = filepath.ToSlash(key)
		data, err := generate.RenderContent(name, plan[name], templates)
		if err != nil {
			return nil, err
		}
		if _, dup := pending[key]; dup {
			return nil, fmt.Errorf("%w: duplicate output %s", errUtils.ErrFileOperation, key)
		}
		pending[key] = data
	}
	return pending, nil
}
