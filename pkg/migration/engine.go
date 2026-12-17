package migration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type engine struct {
	binary, dir string
	env         []string
}

func (r *Run) isolated(ctx context.Context, p *Plan, t *Target, run func(*engine) error) error {
	binary, err := exec.LookPath(p.Destination.Engine)
	if err != nil || !filepath.IsAbs(binary) {
		return ErrTarget
	}
	dir, err := os.MkdirTemp("", "atmos-evaluation-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	home, err := os.MkdirTemp("", "atmos-engine-home-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(home) }()
	for path, b := range t.config {
		if err = createFile(dir, path, b); err != nil {
			return err
		}
	}
	e := engine{binary: binary, dir: dir, env: append([]string{"HOME=" + home, "USERPROFILE=" + home, "CHECKPOINT_DISABLE=1", "TF_IN_AUTOMATION=1"}, r.engineEnv...)}
	if t.Directory == "" {
		return run(&e)
	}
	if _, err = e.call(ctx, "init", "-backend=false", "-input=false", "-no-color"); err != nil {
		return err
	}
	return run(&e)
}

func (e *engine) call(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, e.binary, args...) // #nosec G204 -- absolute installed engine from the terraform/tofu allowlist, no shell.
	cmd.Dir = e.dir
	cmd.Env = e.env
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w during engine %s", ErrVerify, args[0])
	}
	return b, nil
}

func (r *Run) importObjects(ctx context.Context, p *Plan, t *Target) ([]byte, error) {
	var snapshot []byte
	err := r.isolated(ctx, p, t, func(e *engine) error {
		for _, o := range t.imports {
			if _, err := e.call(ctx, "import", "-input=false", "-lock=true", o.Address, o.ID); err != nil {
				return err
			}
		}
		var err error
		snapshot, err = e.call(ctx, "state", "pull")
		return err
	})
	return snapshot, err
}

func (r *Run) check(ctx context.Context, p *Plan, t *Target, b []byte) error {
	return r.isolated(ctx, p, t, func(e *engine) error {
		if err := os.WriteFile(filepath.Join(e.dir, "terraform.tfstate"), b, privateFile); err != nil {
			return err
		}
		raw, err := e.call(ctx, "state", "list", "-state=terraform.tfstate")
		if err != nil {
			return ErrCompatibility
		}
		if t.Method == importMethod {
			actual := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n")), "\n")
			slices.Sort(actual)
			if !slices.Equal(actual, t.Addresses) {
				return ErrVerify
			}
		}
		if t.Directory == "" {
			return nil
		}
		_, err = e.call(ctx, "plan", "-detailed-exitcode", "-input=false", "-lock=true", "-no-color")
		return err
	})
}
