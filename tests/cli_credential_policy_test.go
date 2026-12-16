package tests

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCLICredentialPolicyHandoffs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the synthetic Terraform and Packer executable is a POSIX shell script")
	}
	ensureAtmosRunner(t)
	const (
		scriptGreetingEnv = "SCRIPT_GREETING"
		scriptSplitEnv    = "SCRIPT_SPLIT"
	)
	// Ensure the fixture's env step supplies the value even if the parent defines it.
	t.Setenv(scriptGreetingEnv, "parent-value")
	t.Setenv(scriptSplitEnv, "parent-value")

	root := t.TempDir()
	expiration := time.Now().Add(time.Hour)
	var roleCalls atomic.Int32
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/federation/credentials" {
			http.NotFound(w, r)
			return
		}
		assert.Equal(t, "111122223333", r.URL.Query().Get("account_id"))
		assert.Equal(t, "Operator", r.URL.Query().Get("role_name"))
		roleCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"roleCredentials":{"accessKeyId":"synthetic-key","secretAccessKey":"synthetic-secret","sessionToken":"synthetic-session","expiration":%d}}`, expiration.UnixMilli())
	}))
	t.Cleanup(portal.Close)

	write := func(name, body string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(body), mode))
	}
	const startURL = "https://example.awsapps.com/start"
	cacheKey := sha1.Sum([]byte(startURL + "|us-east-1"))
	write(fmt.Sprintf("cache/atmos/aws-sso/sessions/%x.json", cacheKey),
		fmt.Sprintf(`{"startUrl":%q,"region":"us-east-1","accessToken":"synthetic-token","expiresAt":%q}`, startURL, expiration.Format(time.RFC3339)), 0o600)

	tool := filepath.Join(root, "bin", "fake-tool")
	write("bin/fake-tool", `#!/bin/sh
case "$1" in
  version|-version) echo 'Terraform v1.12.0';;
  *) echo child-launched;;
esac
`, 0o700)
	write("components/terraform/demo/main.tf", "", 0o600)
	write("components/packer/demo/main.pkr.hcl", "", 0o600)
	write("stacks/dev.yaml", fmt.Sprintf(`vars: {stage: dev}
components:
  terraform:
    demo: {command: %q, vars: {}}
  packer:
    demo: {command: %q, vars: {}}
`, tool, tool), 0o600)
	write("workflows/demo.yaml", `workflows:
  demo:
    steps:
      - name: check-credentials
        type: shell
        identity: operator
        command: echo child-launched
  background-credentials:
    steps:
      - name: credential-child
        type: shell
        background: true
        identity: operator
        ready: '^credential-child-ready$'
        timeout: 10s
        command: 'test -z "$AWS_ACCESS_KEY_ID" && test -z "$AWS_SECRET_ACCESS_KEY" && test "$AWS_PROFILE" = operator && touch background-credential-child && echo credential-child-ready'
      - type: wait
        for: [credential-child]
  boxed:
    steps:
      - name: isolated-env
        type: shell
        identity: operator
        command: echo child-launched
        container:
          image: example.invalid/synthetic:local
  script-override:
    steps:
      - type: script
        interpreter: sh
        identity: operator
        script: echo child-launched
        env:
          AWS_ACCESS_KEY_ID: another-key
          AWS_SECRET_ACCESS_KEY: another-secret
  container-env:
    steps:
      - type: container
        identity: operator
        env:
          AWS_ACCESS_KEY_ID: container-key
          AWS_SECRET_ACCESS_KEY: container-secret
        with:
          image: example.invalid/synthetic:local
          command: echo child-launched
  terminal:
    steps:
      - type: shell
        tty: true
        identity: operator
        command: echo child-launched
  bookkeeping:
    steps:
      - type: env
        vars:
          EXAMPLE: value
  managed-script:
    steps:
      - type: script
        interpreter: sh
        identity: operator
        script: 'test -z "$AWS_ACCESS_KEY_ID" && echo child-launched'
  managed-cast:
    steps:
      - type: cast
        mode: session
        identity: operator
        output:
          cast: managed.cast
        steps:
          - type: write
            text: touch cast-with-identity-started
          - type: key
            key: enter
  cast-session:
    steps:
      - type: cast
        mode: session
        output:
          cast: ambient.cast
        steps:
          - type: write
            text: touch cast-shell-started
          - type: key
            key: enter
  cast-shell:
    steps:
      - type: cast
        mode: steps
        output:
          cast: shell.cast
        steps:
          - type: shell
            command: touch cast-shell-started
  nested-session:
    steps:
      - type: cast
        mode: steps
        output:
          cast: nested.cast
        steps:
          - type: session
            steps:
              - type: write
                text: touch cast-shell-started
              - type: key
                key: enter
`, 0o600)
	config := fmt.Sprintf(`base_path: "."
components:
  terraform:
    base_path: components/terraform
    init: {run: false}
    workspaces_enabled: false
  packer:
    base_path: components/packer
stacks:
  base_path: stacks
  included_paths: ["*.yaml"]
  name_template: "{{ .vars.stage }}"
workflows:
  base_path: workflows
commands:
  - name: display
    steps:
      - type: log
        content: Nothing to authenticate
  - name: managed-script
    identity: operator
    env:
      - key: SCRIPT_OVERRIDE
        value: command
    steps:
      - type: env
        vars:
          SCRIPT_GREETING: hello
          SCRIPT_OVERRIDE: exported
          SCRIPT_SPLIT: exported
      - type: env
        export: false
        vars:
          SCRIPT_SPLIT: template
      - type: script
        interpreter: sh
        script: 'test "$SCRIPT_GREETING" = hello && test "$SCRIPT_OVERRIDE" = command && test "$SCRIPT_SPLIT" = exported && test "{{ .Env.SCRIPT_SPLIT }}" = template && test -z "$AWS_ACCESS_KEY_ID" && echo child-launched'
  - name: group
    default: nested
    commands:
      - name: nested
        identity: operator
        steps:
          - command: echo child-launched
      - name: overridden
        identity: operator
        steps:
          - command: echo child-launched
            env:
              AWS_PROFILE: different-session
      - name: relaunch
        identity: operator
        steps:
          - type: atmos
            command: version
auth:
  providers:
    sso:
      kind: aws/iam-identity-center
      start_url: %s
      region: us-east-1
  identities:
    operator:
      kind: aws/permission-set
      default: true
      via: {provider: sso}
      principal:
        name: Operator
        account: {id: '111122223333'}
      spec: {endpoint_url: %s}
`, startURL, portal.URL)
	write("atmos.yaml", config, 0o600)

	policy := func(rule string) {
		t.Helper()
		write("policy.d/session.yaml", fmt.Sprintf(`apiVersion: atmos/v1
kind: Policy
metadata: {name: synthetic-session}
spec:
  policies:
    require-target:
      on: credentials
      action: deny
      rule: >-
        %s
`, rule), 0o600)
	}
	var extraEnv []string
	run := func(t *testing.T, args ...string) (string, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		cmd := atmosRunner.CommandContext(ctx, args...)
		cmd.Dir = root
		cmd.Env = slices.DeleteFunc(cmd.Env, func(entry string) bool {
			return strings.HasPrefix(entry, "ATMOS_") || strings.HasPrefix(entry, "AWS_") ||
				strings.HasPrefix(entry, scriptGreetingEnv+"=") || strings.HasPrefix(entry, scriptSplitEnv+"=")
		})
		cmd.Env = append(
			cmd.Env,
			"AWS_EC2_METADATA_DISABLED=true", "ATMOS_KEYRING_TYPE=memory", "ATMOS_NO_COLOR=true",
			"ATMOS_POLICY_DIR="+filepath.Join(root, "policy.d"),
			"ATMOS_XDG_CACHE_HOME="+filepath.Join(root, "cache"),
			"ATMOS_XDG_CONFIG_HOME="+filepath.Join(root, "config"),
		)
		cmd.Env = append(cmd.Env, extraEnv...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	const target = "has(input.aws) && input.aws.account_id == '111122223333' && input.aws.permission_set == 'Operator'"
	policy("input.delivery == 'environment' && !(input.command_path in [['auth', 'exec'], ['terraform', 'plan'], ['packer', 'build'], ['group', 'nested'], ['group', 'overridden'], ['group', 'relaunch'], ['managed-script'], ['workflow']] && " + target + ")")
	output, err := run(t, "version")
	require.NoError(t, err, "%s", output)
	require.Zero(t, roleCalls.Load(), "an unmanaged command must not authenticate")
	output, err = run(t, "display")
	require.NoError(t, err, "%s", output)
	output, err = run(t, "workflow", "bookkeeping", "-f", "demo")
	require.NoError(t, err, "%s", output)
	require.Zero(t, roleCalls.Load(), "steps that do not deliver credentials must not authenticate")

	for _, args := range [][]string{
		{"auth", "exec", "--", "/bin/echo", "child-launched"},
		{"terraform", "plan", "demo", "-s", "dev"},
		{"packer", "build", "demo", "-s", "dev"},
		{"group"},
		{"workflow", "demo", "-f", "demo"},
	} {
		t.Run(strings.Join(args[:min(len(args), 2)], "_"), func(t *testing.T) {
			output, err := run(t, args...)
			require.NoError(t, err, "%s", output)
			assert.Contains(t, output, "child-launched")
			assert.NotContains(t, output, "synthetic-secret")
		})
	}

	t.Run("background shell uses prepared credentials without restoring ambient keys", func(t *testing.T) {
		extraEnv = []string{"AWS_ACCESS_KEY_ID=ambient-key", "AWS_SECRET_ACCESS_KEY=ambient-secret"}
		t.Cleanup(func() { extraEnv = nil })

		output, err := run(t, "workflow", "background-credentials", "-f", "demo")
		require.NoError(t, err, "%s", output)
		require.FileExists(t, filepath.Join(root, "background-credential-child"))

		output, err = run(t, "workflow", "demo", "-f", "demo")
		require.Error(t, err, "%s", output)
		assert.Contains(t, output, "Denied by synthetic-session/require-target")
		assert.NotContains(t, output, "child-launched")
	})

	t.Run("terraform launch profile hides unverified target", func(t *testing.T) {
		write("atmos.yaml", config+"\nenv: {AWS_DEFAULT_PROFILE: other}\n", 0o600)
		extraEnv = []string{"AWS_DEFAULT_PROFILE=operator"}
		t.Cleanup(func() {
			extraEnv = nil
			write("atmos.yaml", config, 0o600)
		})
		output, err := run(t, "terraform", "plan", "demo", "-s", "dev")
		require.Error(t, err, "%s", output)
		assert.Contains(t, output, "Denied by synthetic-session/require-target")
		assert.NotContains(t, output, "child-launched")
	})

	output, err = run(t, "workflow", "managed-cast", "-f", "demo")
	require.NoError(t, err, "%s", output)
	require.FileExists(t, filepath.Join(root, "cast-with-identity-started"))

	output, err = run(t, "group", "overridden")
	require.Error(t, err)
	assert.Contains(t, output, "Denied by synthetic-session/require-target")
	assert.NotContains(t, output, "child-launched")

	output, err = run(t, "workflow", "boxed", "-f", "demo", "--dry-run")
	require.Error(t, err)
	assert.Contains(t, output, "Denied by synthetic-session/require-target", "host profile cannot prove a container target")
	assert.NotContains(t, output, "child-launched")

	output, err = run(t, "workflow", "container-env", "-f", "demo", "--dry-run")
	require.Error(t, err)
	assert.Contains(t, output, "Denied by synthetic-session/require-target")
	assert.NotContains(t, output, "child-launched")

	output, err = run(t, "workflow", "script-override", "-f", "demo")
	require.Error(t, err)
	assert.Contains(t, output, "Denied by synthetic-session/require-target")
	assert.NotContains(t, output, "child-launched")

	t.Run("credential variables restored by the launch environment deny the handoff", func(t *testing.T) {
		extraEnv = []string{"AWS_ACCESS_KEY_ID=other-key", "AWS_SECRET_ACCESS_KEY=other-secret", "SCRIPT_OVERRIDE=host"}
		t.Cleanup(func() { extraEnv = nil })
		for _, args := range [][]string{{"group"}, {"group", "relaunch"}, {"workflow", "demo", "-f", "demo"}} {
			output, err := run(t, args...)
			require.Error(t, err, "%v: %s", args, output)
			assert.Contains(t, output, "Denied by synthetic-session/require-target")
			assert.NotContains(t, output, "child-launched")
		}
		output, err := run(t, "workflow", "terminal", "-f", "demo", "--dry-run")
		require.NoError(t, err, "the terminal launcher uses the complete prepared environment: %s", output)

		for _, args := range [][]string{{"managed-script"}, {"workflow", "managed-script", "-f", "demo"}} {
			output, err := run(t, args...)
			require.NoError(t, err, "the interpreter must receive the sanitized environment: %s", output)
			assert.Contains(t, output, "child-launched")
		}
		for _, workflow := range []string{"cast-session", "nested-session", "cast-shell"} {
			output, err := run(t, "workflow", workflow, "-f", "demo")
			require.Error(t, err, "%s: %s", workflow, output)
			assert.Contains(t, output, "Denied by synthetic-session/require-target")
			assert.NoFileExists(t, filepath.Join(root, "cast-shell-started"))
		}
	})

	policy("input.delivery == 'environment' && " +
		"((input.command_path == ['terraform', 'plan'] && !has(input.identity) && !has(input.aws)) || " +
		"input.command_path in [['packer', 'build'], ['group', 'nested']])")
	for _, args := range [][]string{
		{"terraform", "plan", "demo", "-s", "dev", "--identity=false"},
		{"packer", "build", "demo", "-s", "dev"},
		{"group"},
	} {
		output, err := run(t, args...)
		require.Error(t, err, "%v: %s", args, output)
		assert.Contains(t, output, "Denied by synthetic-session/require-target")
		assert.NotContains(t, output, "child-launched")
	}

	policy("input.delivery == 'environment' && !(has(input.identity) && input.identity == 'operator' && !has(input.aws))")
	output, err = run(t, "workflow", "container-env", "-f", "demo", "--dry-run")
	require.NoError(t, err, "container handoff must retain identity without asserting a host AWS target: %s", output)

	policy("input.delivery == 'identity' && !(input.command_path == ['aws', 'credential-process'] && " + target + ")")
	output, err = run(t, "aws", "credential-process", "--identity=operator")
	require.NoError(t, err, "%s", output)
	assert.True(t, json.Valid([]byte(output)), "credential-process must return JSON")
	requests := roleCalls.Load()
	policy("input.delivery == 'identity' && input.command_path == ['aws', 'credential-process']")
	output, err = run(t, "aws", "credential-process", "--identity=operator")
	require.Error(t, err)
	assert.Contains(t, output, "Denied by synthetic-session/require-target")
	assert.NotContains(t, output, "synthetic-secret")
	assert.Equal(t, requests, roleCalls.Load(), "a cached denial must not retry authentication")

	policy("input.delivery == 'identity' && input.command_path == ['auth', 'whoami']")
	output, err = run(t, "auth", "whoami", "--identity=operator")
	require.Error(t, err)
	assert.Contains(t, output, "Denied by synthetic-session/require-target")
	assert.Equal(t, requests, roleCalls.Load(), "whoami must return the cached policy denial")
}
