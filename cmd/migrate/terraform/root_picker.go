package terraform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/huh"

	"github.com/cloudposse/atmos/cmd/migrate"
	"github.com/cloudposse/atmos/pkg/filesystem"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
)

const (
	enterRootPath    = "enter-path"
	useCurrentRoot   = "current-root"
	rootPickerHeight = 12
)

func (w *wizard) originalDirectory() (string, error) {
	accessible, _ := w.cmd.Flags().GetBool("accessible")
	if accessible {
		return w.enterOriginalDirectory()
	}
	start, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if len(w.session.Originals) > 0 {
		start = filepath.Dir(w.session.Originals[len(w.session.Originals)-1].Path)
	}
	return w.browseOriginalDirectory(start)
}

func (w *wizard) browseOriginalDirectory(start string) (string, error) {
	for current := start; ; {
		options, err := terraformRootOptions(current)
		if err != nil {
			return "", errors.Join(migration.ErrInputs, err)
		}
		var chosen string
		field := huh.NewSelect[string]().
			Title("Original Terraform root directory").
			Description(filesystem.DisplayPath(current)).
			Options(options...).Value(&chosen).Height(rootPickerHeight)
		if err := migrate.Ask(w.cmd, field); err != nil {
			return "", err
		}
		switch chosen {
		case useCurrentRoot:
			return resolveOriginalDirectory(current, "")
		case enterRootPath:
			return w.enterOriginalDirectory()
		default:
			current = chosen
		}
	}
}

func terraformRootOptions(current string) ([]huh.Option[string], error) {
	entries, err := os.ReadDir(current)
	if err != nil {
		return nil, fmt.Errorf("%w: %q", errOriginalUnavailable, current)
	}
	var options []huh.Option[string]
	if hasTerraformRoot(current) {
		options = append(options, huh.NewOption("Use this directory", useCurrentRoot))
	}
	if parent := filepath.Dir(current); parent != current {
		options = append(options, huh.NewOption("../  Parent directory", parent))
	}
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			options = append(options, huh.NewOption(entry.Name()+"/", filepath.Join(current, entry.Name())))
		}
	}
	return append(options, huh.NewOption("Enter a path…", enterRootPath)), nil
}

func (w *wizard) enterOriginalDirectory() (string, error) {
	defaultPath, title := "", "Original Terraform root directory"
	if hasTerraformRoot(".") {
		defaultPath = "."
		title += " (Enter uses the current directory)"
	}
	var path string
	resolve := func(value string) (string, error) {
		return resolveOriginalDirectory(strings.TrimSpace(value), defaultPath)
	}
	field := huh.NewInput().Title(title).Value(&path).Validate(func(value string) error {
		_, err := resolve(value)
		return err
	})
	if err := migrate.Ask(w.cmd, field); err != nil {
		return "", err
	}
	resolved, err := resolve(path)
	if err != nil {
		return "", errors.Join(migration.ErrInputs, err)
	}
	return resolved, nil
}

var (
	errOriginalRequired      = errors.New("enter the original Terraform root directory")
	errOriginalUnavailable   = errors.New("directory is unavailable")
	errOriginalNotDirectory  = errors.New("path is not a directory")
	errOriginalMissingConfig = errors.New("directory has no .tf or .tf.json files")
)

func resolveOriginalDirectory(value, defaultPath string) (string, error) {
	const pathError = "%w: %q"
	if value == "" {
		value = defaultPath
	}
	if value == "" {
		return "", errOriginalRequired
	}
	resolved, err := filepath.EvalSymlinks(value)
	if err != nil {
		return "", fmt.Errorf(pathError, errOriginalUnavailable, value)
	}
	path, err := filepath.Abs(resolved)
	if err != nil {
		return "", fmt.Errorf(pathError, errOriginalUnavailable, value)
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf(pathError, errOriginalNotDirectory, value)
	}
	if !hasTerraformRoot(path) {
		return "", fmt.Errorf(pathError, errOriginalMissingConfig, value)
	}
	return path, nil
}

func hasTerraformRoot(path string) bool {
	entries, err := os.ReadDir(path)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && (strings.HasSuffix(entry.Name(), ".tf") || strings.HasSuffix(entry.Name(), ".tf.json")) {
			return true
		}
	}
	return false
}
