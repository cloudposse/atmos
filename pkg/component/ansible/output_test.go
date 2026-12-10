package ansible

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
	"github.com/cloudposse/atmos/pkg/component/output/sourceauth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
)

func ansibleRequest(section map[string]any) *output.Request {
	return &output.Request{
		Ref:         output.ComponentRef{Component: "site", Stack: "prod"},
		AtmosConfig: &schema.AtmosConfiguration{},
		Section:     section,
	}
}

func declaring(command string) map[string]any {
	return map[string]any{"output": map[string]any{"command": command}}
}

func fixedRunner(stdout string, err error) commandRunner {
	return func(context.Context, string, string, []string) (string, error) { return stdout, err }
}

func TestOutputReader_Read(t *testing.T) {
	set, err := NewOutputReader(fixedRunner(`{"hosts": ["a","b"], "version": 3}`, nil)).
		Read(context.Background(), ansibleRequest(declaring("print-facts")))
	require.NoError(t, err)

	assert.Equal(t, []string{"hosts", "version"}, set.Keys())
	hosts, err := set.Get("hosts")
	require.NoError(t, err)
	assert.Equal(t, []any{"a", "b"}, hosts)
	version, err := set.Get("version")
	require.NoError(t, err)
	assert.InDelta(t, 3, version, 0)

	// A key the command did not print fails and lists the keys that exist.
	_, err = set.Get("absent")
	require.ErrorIs(t, err, errUtils.ErrOutputKeyNotFound)
}

func TestOutputReader_PassesCommandDirectoryAndEnvironment(t *testing.T) {
	var gotCommand, gotDir string
	var gotEnv []string
	run := func(_ context.Context, command, dir string, env []string) (string, error) {
		gotCommand, gotDir, gotEnv = command, dir, env
		return `{}`, nil
	}
	section := declaring("print-facts")
	section["env"] = map[string]any{"B": "2", "A": "1"}

	_, err := NewOutputReader(run).Read(context.Background(), ansibleRequest(section))
	require.NoError(t, err)
	assert.Equal(t, "print-facts", gotCommand)
	assert.Contains(t, gotDir, "site")
	assert.Equal(t, []string{"A=1", "B=2"}, gotEnv)
}

func TestOutputReader_NoDeclaredCommand(t *testing.T) {
	for name, section := range map[string]map[string]any{
		"no output section": {},
		"empty command":     declaring(""),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewOutputReader(fixedRunner("{}", nil)).Read(context.Background(), ansibleRequest(section))
			require.ErrorIs(t, err, errUtils.ErrOutputNotFound)
			assert.Contains(t, err.Error(), "output.command", "the hint names the declaration")
		})
	}
}

func TestOutputReader_Failures(t *testing.T) {
	tests := []struct {
		name    string
		run     commandRunner
		wantErr error
		wantMsg string
	}{
		{name: "non-zero exit", run: fixedRunner("", errors.New("exit status 2")), wantMsg: "exit status 2"},
		{name: "not JSON", run: fixedRunner("hello", nil), wantErr: errUtils.ErrInvalidComponent, wantMsg: "JSON object"},
		{name: "a JSON list is not an object", run: fixedRunner(`["a"]`, nil), wantErr: errUtils.ErrInvalidComponent, wantMsg: "JSON object"},
		{name: "JSON null is not an object", run: fixedRunner(`null`, nil), wantErr: errUtils.ErrInvalidComponent, wantMsg: "JSON object"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewOutputReader(tt.run).Read(context.Background(), ansibleRequest(declaring("cmd")))
			require.Error(t, err)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			}
			assert.Contains(t, err.Error(), tt.wantMsg)
			assert.NotErrorIs(t, err, errUtils.ErrOutputNotFound, "a failure is never reported as no output")
		})
	}
}

// A command that outlives the limit fails the read, and the reader returns at the limit (FR-007b).
func TestOutputReader_TimeLimit(t *testing.T) {
	run := func(ctx context.Context, _, _ string, _ []string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	_, err := NewOutputReader(run).Read(ctx, ansibleRequest(declaring("slow")))
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// The default runner uses the Atmos shell, whose `echo` works on every platform.
func TestRunInAtmosShell(t *testing.T) {
	stdout, err := runInAtmosShell(context.Background(), `echo '{"ok": true}'`, t.TempDir(), nil)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ok": true}`, stdout)

	// Negative path: a cancelled context returns at once.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = runInAtmosShell(ctx, `echo '{}'`, t.TempDir(), nil)
	if err != nil {
		require.ErrorIs(t, err, context.Canceled)
	}
}

func TestOutputReader_ContractAndRegistration(t *testing.T) {
	contract := NewOutputReader(nil).Contract()
	assert.Equal(t, "ansible", contract.Type)
	assert.Empty(t, contract.Identifying, "Atmos declares no keys for Ansible")
	assert.Empty(t, contract.Metadata)

	reader, err := output.Default().ReaderFor("ansible")
	require.NoError(t, err)
	assert.Equal(t, "ansible", reader.Contract().Type)
}

// The declared command runs with the environment of the source identity (FR-007d). A value that the
// component `env` section sets wins over the identity, and a source with no identity changes nothing.
func TestOutputReader_CommandRunsWithTheSourceIdentity(t *testing.T) {
	old := sourceauth.Prepare
	sourceauth.Prepare = func(context.Context, *schema.AtmosConfiguration, string) ([]string, error) {
		return append(os.Environ(), "ATMOS_TEST_ANSIBLE_TOKEN=from-identity", "ATMOS_TEST_ANSIBLE_REGION=eu-west-1"), nil
	}
	t.Cleanup(func() { sourceauth.Prepare = old })

	tests := []struct {
		name     string
		withAuth bool
		wantEnv  []string
		notWant  []string
	}{
		{name: "identity environment reaches the command", withAuth: true, wantEnv: []string{"ATMOS_TEST_ANSIBLE_TOKEN=from-identity", "ATMOS_TEST_ANSIBLE_REGION=eu-west-1"}},
		{name: "no auth section adds nothing", withAuth: false, notWant: []string{"ATMOS_TEST_ANSIBLE_TOKEN=from-identity"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			section := map[string]any{
				outputSectionName:        map[string]any{outputCommandKey: "emit"},
				cfg.EnvSectionName:       map[string]any{"OWN": "own"},
				cfg.ComponentSectionName: "site",
			}
			if tt.withAuth {
				section[cfg.AuthSectionName] = map[string]any{"identities": map[string]any{"deploy": map[string]any{"kind": "aws/permission-set", "default": true}}}
			}
			var got []string
			run := func(_ context.Context, _, _ string, env []string) (string, error) {
				got = env
				return `{"ok": true}`, nil
			}
			req := &output.Request{
				Ref:         output.ComponentRef{Component: "site", Stack: "prod"},
				Section:     section,
				AtmosConfig: &schema.AtmosConfiguration{},
			}

			_, err := NewOutputReader(run).Read(context.Background(), req)

			require.NoError(t, err)
			assert.Contains(t, got, "OWN=own")
			for _, want := range tt.wantEnv {
				assert.Contains(t, got, want)
			}
			for _, not := range tt.notWant {
				assert.NotContains(t, got, not)
			}
		})
	}
}

func TestMaskIdentitySecrets_MasksSecretsOnly(t *testing.T) {
	maskIdentitySecrets([]string{"MY_API_TOKEN=tok-9f3a1c7e-unique", "REGION=eu-west-1", "EMPTY_SECRET="})

	assert.NotContains(t, iolib.MaskString("value tok-9f3a1c7e-unique end"), "tok-9f3a1c7e-unique", "a token is masked")
	assert.Contains(t, iolib.MaskString("region eu-west-1"), "eu-west-1", "a region is not a secret")
}
