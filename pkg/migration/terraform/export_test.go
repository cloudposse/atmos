//go:build integration

package terraform

import (
	"context"

	"github.com/cloudposse/atmos/pkg/provisioner/backend/statestore"
	"github.com/cloudposse/atmos/pkg/schema"
)

func UseMirror(r *Run, path string) { r.engineEnv = []string{"TF_CLI_CONFIG_FILE=" + path} }
func EmulatorStore(ctx context.Context, d *Destination, ac *schema.AuthContext) Store {
	opts := d.s3Options(ac.AWS)
	opts.PathStyle = true
	s, err := statestore.S3(ctx, opts)
	if err != nil {
		panic(err)
	}
	settings := d.settings("")
	settings["use_path_style"] = true
	s.Provision = d.provision(&schema.AtmosConfiguration{}, settings, ac)
	return s
}

// CheckWorkspaceFixture runs the regular isolated plan against synthetic local state.
func CheckWorkspaceFixture(ctx context.Context, bin, workspace string, state []byte) error {
	p := Plan{Destination: Destination{Engine: bin, Backend: localBackend}}
	target := Target{Directory: "fixture", Workspace: workspace, config: map[string][]byte{"main.tf": []byte(`output "selected" { value = terraform.workspace }`)}}
	return (&Run{}).check(ctx, &p, &target, state)
}
