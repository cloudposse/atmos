package terraform

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestReviewedImportRehearsal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX shell")
	}
	dir := t.TempDir()
	// The fixture rejects ambient credentials and incorrect argument order.
	const script = `#!/bin/sh
[ -z "$TF_TOKEN_app_terraform_io" ] && [ "$TF_WORKSPACE" = "dev" ] && [ -f main.tf ] || exit 1
case "$*" in
 "init -backend=false -input=false -no-color") exit 0 ;;
 "import -input=false -lock=true fixture.one reviewed") printf 'imported' > marker ;;
 "state pull") [ -f marker ] && printf 'snapshot' ;;
 "state list -state=terraform.tfstate.d/dev/terraform.tfstate") [ -s terraform.tfstate.d/dev/terraform.tfstate ] && printf 'fixture.one\n' ;;
 "plan -detailed-exitcode -input=false -lock=true -no-color") exit 0 ;;
 *) exit 1 ;;
esac
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tofu"), []byte(script), 0o700))
	t.Setenv("PATH", dir)
	t.Setenv("TF_TOKEN_app_terraform_io", "fixture-must-not-leak")
	target := Target{Directory: "app", Workspace: "dev", Method: importMethod, Addresses: []string{"fixture.one"}, imports: []Import{{Address: "fixture.one", ID: "reviewed"}}, config: map[string][]byte{"main.tf": []byte("terraform {}")}, Selection: adoption.Selection{Kind: "stack-deployments", ID: "std-app", Revision: "revision"}, Fingerprint: "digest"}
	p := Plan{Destination: Destination{Backend: localBackend, Engine: "tofu"}}
	run := Run{Fetch: func(context.Context, *adoption.Request) (*adoption.Evidence, error) {
		return &adoption.Evidence{Digest: "digest", Revision: "revision"}, nil
	}}
	ctx := t.Context()
	snapshot, err := p.candidate(ctx, &run, &target)
	require.NoError(t, err)
	require.Equal(t, "snapshot", string(snapshot))
	target.Addresses = []string{"fixture.other"}
	require.ErrorIs(t, run.check(ctx, &p, &target, snapshot), ErrVerify)
	target.imports[0].ID = "unreviewed"
	_, err = p.candidate(ctx, &run, &target)
	require.ErrorIs(t, err, ErrVerify)
	target.Workspace = "../outside"
	require.ErrorIs(t, run.check(ctx, &p, &target, snapshot), ErrTarget)
	target.Workspace = "unexpected"
	require.ErrorIs(t, run.check(ctx, &p, &target, snapshot), ErrVerify)
	target.config = map[string][]byte{"../outside": nil}
	require.ErrorIs(t, run.check(ctx, &p, &target, snapshot), ErrCollision)
}

func TestDestinationConstruction(t *testing.T) {
	ctx := t.Context()
	base := t.TempDir()
	cfg := &schema.AtmosConfiguration{BasePath: base}
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(base, "none"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(base, "none"))
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_DEFAULT_PROFILE", "")
	t.Setenv("AWS_ACCESS_KEY_ID", "fixture")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "fixture")
	d := Destination{Engine: "terraform", Backend: s3Backend, Bucket: "fixture", Region: "us-east-1"}
	store, err := d.OpenStore(ctx, base, cfg)
	require.NoError(t, err)
	require.NotNil(t, store.Check)
	require.NotNil(t, store.Identify)
	require.NotNil(t, store.Provision)
	d.Profile = "missing-profile"
	_, err = d.OpenStore(ctx, base, cfg)
	require.ErrorIs(t, err, ErrStorage)
	d = Destination{Engine: "tofu", Backend: azureBackend, Subscription: "subscription", ResourceGroup: "group", Account: "account", Container: "container"}
	store, err = d.OpenStore(ctx, base, cfg)
	require.NoError(t, err)
	require.NotNil(t, store.Create)
	require.NotNil(t, store.Provision)
	require.Nil(t, store.Identify)
	d.Engine = "unsupported"
	_, err = d.OpenStore(ctx, base, cfg)
	require.ErrorIs(t, err, ErrTarget)
	store = localStore(base)
	_, err = store.Read(ctx, "../outside")
	require.ErrorIs(t, err, ErrCollision)
	require.NoError(t, os.Mkdir(filepath.Join(base, "empty"), 0o700))
	_, err = store.Read(ctx, "empty")
	require.ErrorIs(t, err, ErrStorage)
}
