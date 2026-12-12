// Copyright 2023 Terramate GmbH
// SPDX-License-Identifier: MPL-2.0

// Package tmloader discovers Terramate stacks using the upstream configuration parser.
package tmloader

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/cloudposse/atmos/plugins/terramate/internal/tmloader/upstream/fs"
	"github.com/cloudposse/atmos/plugins/terramate/internal/tmloader/upstream/hcl"
	"github.com/terramate-io/hcl/v2/hclparse"
)

// LoadStacks validates the entire project before the provider filters its inventory.
func LoadStacks(ctx context.Context, root string) ([]*Stack, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := hcl.ParseDir(root, root)
	if err != nil {
		return nil, err
	}
	inv := inventory{root: root, experiments: cfg.Experiments(), ids: map[string]string{}}
	if err := inv.visit(ctx, root, cfg); err != nil {
		return nil, err
	}
	sort.Slice(inv.stacks, func(i, j int) bool {
		return inv.stacks[i].Dir.String() < inv.stacks[j].Dir.String()
	})
	return inv.stacks, nil
}

type inventory struct {
	root        string
	experiments []string
	ids         map[string]string
	stacks      []*Stack
}

func (inv *inventory) visit(ctx context.Context, dir string, cfg *hcl.Config) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	files, err := fs.ListTerramateFiles(dir)
	if err != nil {
		return err
	}
	skip := slices.Contains(files.Skipped, ".tmskip")
	if skip && dir != inv.root {
		return nil
	}
	if cfg == nil {
		parser, err := hcl.NewTerramateParser(inv.root, dir, hcl.WithExperiments(inv.experiments...))
		if err != nil {
			return err
		}
		for _, name := range files.TmFiles {
			if err := parser.AddFile(filepath.Join(dir, name)); err != nil {
				return err
			}
		}
		cfg, err = parser.ParseConfig()
		if err != nil {
			return err
		}
	}
	if cfg.Stack != nil {
		stack, err := NewStackFromHCL(inv.root, *cfg)
		if err != nil {
			return err
		}
		if stack.ID != "" {
			key := strings.ToLower(stack.ID)
			if other, exists := inv.ids[key]; exists {
				return fmt.Errorf("%s: %q and %q have same ID %q", ErrStackDuplicatedID, stack.Dir, other, stack.ID)
			}
			inv.ids[key] = stack.Dir.String()
		}
		inv.stacks = append(inv.stacks, stack)
	}
	if skip {
		return nil
	}
	if slices.Contains(inv.experiments, "tmgen") {
		for _, name := range files.TmGenFiles {
			if _, diags := hclparse.NewParser().ParseHCLFile(filepath.Join(dir, name)); diags.HasErrors() {
				return fmt.Errorf("failed to parse .tmgen file: %s", diags)
			}
		}
	}
	for _, name := range files.Dirs {
		if err := inv.visit(ctx, filepath.Join(dir, name), nil); err != nil {
			return err
		}
	}
	return nil
}
