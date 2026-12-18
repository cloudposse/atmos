package terraform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/viper"
)

type engine struct {
	binary, dir, state string
	env                []string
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
	if err = writeEngineConfig(dir, t.config); err != nil {
		return err
	}
	e := engine{binary: binary, dir: dir, env: append([]string{"HOME=" + home, "USERPROFILE=" + home, "CHECKPOINT_DISABLE=1", "TF_IN_AUTOMATION=1"}, r.engineEnv...)}
	if err = e.selectWorkspace(t.Workspace); err != nil {
		return err
	}
	if t.Directory == "" {
		return run(&e)
	}
	e.env = append(e.env, p.Destination.providerEnv()...)
	if _, err = e.call(ctx, "init", "-backend=false", "-input=false", "-no-color"); err != nil {
		return err
	}
	return run(&e)
}

func writeEngineConfig(dir string, config map[string][]byte) error {
	for path, b := range config {
		if err := createFile(dir, path, b); err != nil {
			return err
		}
	}
	return nil
}

// Use an isolated binding so project settings cannot supply process credentials.
func environmentValue(name string) string {
	env := viper.New()
	if err := env.BindEnv(name, name); err != nil {
		return ""
	}
	return env.GetString(name)
}

// Only forward a complete destination credential set to a reviewed root.
// Never inherit CLI arguments, plugin settings, source grants or the user home.
func (d *Destination) providerEnv() []string {
	switch d.Backend {
	case s3Backend:
		if d.Profile != "" {
			return nil
		}
		id, secret := environmentValue("AWS_ACCESS_KEY_ID"), environmentValue("AWS_SECRET_ACCESS_KEY")
		if id == "" || secret == "" {
			return nil
		}
		env := []string{"AWS_ACCESS_KEY_ID=" + id, "AWS_SECRET_ACCESS_KEY=" + secret, "AWS_REGION=" + d.Region}
		if token := environmentValue("AWS_SESSION_TOKEN"); token != "" {
			env = append(env, "AWS_SESSION_TOKEN="+token)
		}
		return env
	case azureBackend:
		tenant, client, secret := environmentValue("AZURE_TENANT_ID"), environmentValue("AZURE_CLIENT_ID"), environmentValue("AZURE_CLIENT_SECRET")
		if tenant != "" && client != "" && secret != "" {
			return []string{"ARM_TENANT_ID=" + tenant, "ARM_CLIENT_ID=" + client, "ARM_CLIENT_SECRET=" + secret, "ARM_SUBSCRIPTION_ID=" + d.Subscription}
		}
	}
	return nil
}

func (e *engine) selectWorkspace(name string) error {
	e.state = "terraform.tfstate"
	if name == "" || name == "default" {
		return nil
	}
	if !safeSegment.MatchString(name) || !filepath.IsLocal(name) {
		return ErrTarget
	}
	e.env = append(e.env, "TF_WORKSPACE="+name)
	dir := filepath.Join("terraform.tfstate.d", name)
	e.state = filepath.Join(dir, e.state)
	return os.MkdirAll(filepath.Join(e.dir, dir), privateDirectory)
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
		if err := os.WriteFile(filepath.Join(e.dir, e.state), b, privateFile); err != nil {
			return err
		}
		raw, err := e.call(ctx, "state", "list", "-state="+e.state)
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
