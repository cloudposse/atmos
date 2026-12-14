package tests

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// The certification fixtures live in certifications/<slug>/fixtures/q<id>/. Each one is a small Atmos project
// with a verify.yaml that lists the commands to run and the values the question's correct answer depends on.
// See docs/prd/atmos-certifications.md, section 4.2.

// certFixture is the content of a verify.yaml file.
type certFixture struct {
	Question int         `yaml:"question"`
	Checks   []certCheck `yaml:"checks"`
}

// certCheck is one command and its expectations.
type certCheck struct {
	Args           []string  `yaml:"args"`
	Query          string    `yaml:"query"`
	Equals         yaml.Node `yaml:"equals"`
	OutputContains []string  `yaml:"output_contains"`
	ExitCode       *int      `yaml:"exit_code"`
}

// certAllowedCommands are the only commands a fixture may run: they read local files and never touch a cloud account.
var certAllowedCommands = map[string]bool{"describe": true, "list": true, "validate": true, "vendor": true}

// certAllowedSubcommands are the subcommands a fixture may run from command groups that also have commands touching
// credentials, the network or a cluster. They only read the project configuration (auth validate, profile list and
// show), render locally without a Kubernetes client (helm values never loads the chart; kubernetes render and
// validate build manifests from local files), or list configured MCP servers without starting them (mcp list).
var certAllowedSubcommands = map[string]map[string]bool{
	"auth":       {"validate": true},
	"profile":    {"list": true, "show": true},
	"helm":       {"values": true},
	"kubernetes": {"render": true, "validate": true},
	"mcp":        {"list": true},
}

// certAllowedNestedCommands are allowed three-word commands from groups whose other commands reach a network.
// ai skill list reads the catalog embedded in the binary and the local skill registry.
var certAllowedNestedCommands = map[string]bool{"ai skill list": true}

// certCloudFormationOperations are the `atmos aws cloudformation` operations a fixture may run, each with the flag
// that keeps it local (empty when none is needed). render and fmt skip authentication and never create a
// CloudFormation client (fmt writes only to the fixture's temporary copy). --dry-run validates the static
// configuration and returns before authentication, source provisioning, hooks and the client.
var certCloudFormationOperations = map[string]string{
	"render":   "",
	"fmt":      "",
	"validate": "--dry-run",
	"plan":     "--dry-run",
	"diff":     "--dry-run",
	"apply":    "--dry-run",
	"deploy":   "--dry-run",
	"delete":   "--dry-run",
}

// certGlobalForbiddenFlags are global flags that make any command call an AI provider.
var certGlobalForbiddenFlags = map[string]bool{"--ai": true, "--skill": true}

// certForbiddenFlags are flags that make an allowed subcommand reach a live system.
var certForbiddenFlags = map[string]map[string]bool{
	"kubernetes": {"--server": true}, // validate --server runs a server-side dry-run apply against the cluster.
}

var (
	errCertCommandNotAllowed = errors.New("command not allowed in a certification fixture")
	errCertQueryNotFound     = errors.New("query path not found")
	certFixtureDirPattern    = regexp.MustCompile(`^q(\d{4})$`)
	certQuerySegmentPattern  = regexp.MustCompile(`^([^\[\]]+)?((?:\[\d+\])*)$`)
	certQueryIndexPattern    = regexp.MustCompile(`\[(\d+)\]`)
)

// TestCertificationFixtures runs every verify.yaml under certifications/*/fixtures/ against the Atmos build.
func TestCertificationFixtures(t *testing.T) {
	root := filepath.Join(repoRoot, "certifications")
	files, err := filepath.Glob(filepath.Join(root, "*", "fixtures", "*", "verify.yaml"))
	require.NoError(t, err)
	// Fail loudly when nothing is found: a wrong path must not turn this test into a no-op.
	require.Positive(t, len(files), "no certification fixtures found under %s", root)

	ensureAtmosRunner(t)

	for _, file := range files {
		dir := filepath.Dir(file)
		rel, err := filepath.Rel(root, dir)
		require.NoError(t, err)
		t.Run(filepath.ToSlash(rel), func(t *testing.T) {
			runCertFixture(t, dir, file)
		})
	}
}

// runCertFixture loads one verify.yaml and runs its checks.
func runCertFixture(t *testing.T, dir, file string) {
	t.Helper()

	data, err := os.ReadFile(file)
	require.NoError(t, err)
	var fixture certFixture
	require.NoError(t, yaml.Unmarshal(data, &fixture), "parse %s", file)
	require.NotEmpty(t, fixture.Checks, "%s has no checks", file)

	match := certFixtureDirPattern.FindStringSubmatch(filepath.Base(dir))
	require.NotNil(t, match, "fixture folder %s must be named q<4-digit question id>", filepath.Base(dir))
	id, err := strconv.Atoi(match[1])
	require.NoError(t, err)
	require.Equal(t, id, fixture.Question, "%s: question must match the folder name", file)

	// Run the checks in a copy of the fixture: commands such as `vendor pull` write files, which must never land in
	// the repository, and a folder outside the repository keeps its atmos.yaml out of config discovery.
	work := filepath.Join(t.TempDir(), filepath.Base(dir))
	require.NoError(t, os.CopyFS(work, os.DirFS(dir)), "copy fixture %s", dir)

	env := certFixtureEnv(t)
	for i := range fixture.Checks {
		check := fixture.Checks[i]
		t.Run(fmt.Sprintf("check-%d", i+1), func(t *testing.T) {
			runCertCheck(t, work, env, &check)
		})
	}
}

// runCertCheck runs one command in the fixture folder and reports every failed expectation.
func runCertCheck(t *testing.T, dir string, env []string, check *certCheck) {
	t.Helper()

	for _, failure := range evalCertCheck(dir, env, check) {
		t.Error(failure)
	}
}

// evalCertCheck runs one command and returns the failed expectations (empty when the check passes).
func evalCertCheck(dir string, env []string, check *certCheck) []string {
	if err := validateCertArgs(check.Args); err != nil {
		return []string{err.Error()}
	}
	command := "atmos " + strings.Join(check.Args, " ")

	cmd := atmosRunner.Command(append([]string{"--chdir", dir}, check.Args...)...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	var failures []string
	wantExit := 0
	if check.ExitCode != nil {
		wantExit = *check.ExitCode
	}
	if got := certExitCode(runErr); got != wantExit {
		failures = append(failures, fmt.Sprintf("%s: exit code %d, want %d\nstderr:\n%s", command, got, wantExit, stderr.String()))
	}

	output := stdout.String() + stderr.String()
	for _, want := range check.OutputContains {
		if !strings.Contains(output, want) {
			failures = append(failures, fmt.Sprintf("%s: output does not contain %q", command, want))
		}
	}

	if check.Query != "" {
		failures = append(failures, evalCertQuery(command, stdout.Bytes(), check)...)
	}
	return failures
}

// evalCertQuery compares the value at check.Query in the JSON output with check.Equals.
func evalCertQuery(command string, stdout []byte, check *certCheck) []string {
	if check.Equals.Kind == 0 {
		return []string{fmt.Sprintf("%s: a check with query needs equals", command)}
	}
	var doc any
	if err := json.Unmarshal(stdout, &doc); err != nil {
		return []string{fmt.Sprintf("%s: output is not JSON: %v", command, err)}
	}
	got, err := certQuery(doc, check.Query)
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", command, err)}
	}
	var want any
	if err := check.Equals.Decode(&want); err != nil {
		return []string{fmt.Sprintf("%s: equals: %v", command, err)}
	}
	if want, err = certNormalize(want); err != nil {
		return []string{fmt.Sprintf("%s: equals: %v", command, err)}
	}
	if !reflect.DeepEqual(want, got) {
		return []string{fmt.Sprintf("%s: query %s: want %#v, got %#v", command, check.Query, want, got)}
	}
	return nil
}

// validateCertArgs rejects commands that could touch real infrastructure.
func validateCertArgs(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: empty args", errCertCommandNotAllowed)
	}
	// Help in any form (--help, -h, --help=all, --help=hidden) only prints text. Arguments after "--" belong
	// to the wrapped tool, so a help flag there does not make the Atmos command safe.
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--help" || arg == "-h" || strings.HasPrefix(arg, "--help=") {
			return nil
		}
	}
	if err := checkCertGlobalForbiddenFlags(args); err != nil {
		return err
	}
	if certAllowedCommands[args[0]] {
		return nil
	}
	if subcommands, ok := certAllowedSubcommands[args[0]]; ok && len(args) > 1 && subcommands[args[1]] {
		return checkCertForbiddenFlags(args)
	}
	if len(args) > 2 && certAllowedNestedCommands[strings.Join(args[:3], " ")] {
		return nil
	}
	if len(args) > 2 && args[0] == "aws" && args[1] == "cloudformation" {
		if required, ok := certCloudFormationOperations[args[2]]; ok {
			return checkCertCloudFormationFlags(args, required)
		}
	}
	return fmt.Errorf("%w: %q (allowed: describe, list, validate, vendor, auth validate, profile list, profile show, "+
		"helm values, kubernetes render, kubernetes validate, mcp list, ai skill list, aws cloudformation render, "+
		"aws cloudformation fmt, aws cloudformation validate|plan|diff|apply|deploy|delete --dry-run, or --help)",
		errCertCommandNotAllowed, strings.Join(args[:min(len(args), 2)], " "))
}

// checkCertGlobalForbiddenFlags rejects a global flag that would send the command's output to an AI provider.
func checkCertGlobalForbiddenFlags(args []string) error {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		name, _, _ := strings.Cut(arg, "=")
		if certGlobalForbiddenFlags[name] {
			return fmt.Errorf("%w: %q with %s", errCertCommandNotAllowed, args[0], name)
		}
	}
	return nil
}

// checkCertCloudFormationFlags requires the flag that keeps a CloudFormation operation local and rejects
// --affected, which compares against a Git reference. The last occurrence of the required flag decides, as in
// flag parsing, so `--dry-run --dry-run=false` is rejected.
func checkCertCloudFormationFlags(args []string, required string) error {
	enabled := required == ""
	for _, arg := range args[3:] {
		if arg == "--" {
			break
		}
		name, value, hasValue := strings.Cut(arg, "=")
		if name == "--affected" {
			return fmt.Errorf("%w: %q with --affected", errCertCommandNotAllowed, strings.Join(args[:3], " "))
		}
		if required != "" && name == required {
			enabled = !hasValue || value == "true"
		}
	}
	if !enabled {
		return fmt.Errorf("%w: %q requires %s", errCertCommandNotAllowed, strings.Join(args[:3], " "), required)
	}
	return nil
}

// checkCertForbiddenFlags rejects a flag that would make an allowed subcommand reach a live system.
func checkCertForbiddenFlags(args []string) error {
	forbidden := certForbiddenFlags[args[0]]
	for _, arg := range args[2:] {
		name, _, _ := strings.Cut(arg, "=")
		if forbidden[name] {
			return fmt.Errorf("%w: %q with %s", errCertCommandNotAllowed, strings.Join(args[:2], " "), name)
		}
	}
	return nil
}

// certFixtureEnv returns an environment isolated from the developer's Atmos settings and home folder.
func certFixtureEnv(t *testing.T) []string {
	t.Helper()

	return certIsolatedEnv(atmosRunner.Command().Env, t.TempDir())
}

// certCloudEnvPrefixes are environment variable prefixes that carry cloud credentials or select a cloud profile.
// A fixture that evaluates a cloud YAML function (for example !aws.cloudformation.output) must never find them.
var certCloudEnvPrefixes = []string{"ATMOS_", "AWS_", "AZURE_", "ARM_", "GOOGLE_", "CLOUDSDK_", "GCLOUD_"}

// certIsolatedEnv drops Atmos settings and cloud credentials from env, points the home and XDG folders at home, and
// turns off the AWS instance metadata lookup, so no fixture command can authenticate to a cloud or reach IMDS.
func certIsolatedEnv(env []string, home string) []string {
	var out []string
	for _, kv := range env {
		if slices.ContainsFunc(certCloudEnvPrefixes, func(prefix string) bool { return strings.HasPrefix(kv, prefix) }) {
			continue
		}
		out = append(out, kv)
	}
	return append(out,
		"ATMOS_TELEMETRY_ENABLED=false",
		"AWS_EC2_METADATA_DISABLED=true",
		"HOME="+home,
		"USERPROFILE="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
		"XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
	)
}

// certExitCode returns the exit code of a finished command.
func certExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// certQuery walks a dotted path such as vars.allowed_cidrs[0] through decoded JSON.
func certQuery(doc any, query string) (any, error) {
	current := doc
	for _, segment := range strings.Split(query, ".") {
		parts := certQuerySegmentPattern.FindStringSubmatch(segment)
		if parts == nil {
			return nil, fmt.Errorf("%w: bad segment %q in %q", errCertQueryNotFound, segment, query)
		}
		if parts[1] != "" {
			object, ok := current.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%w: %q is not an object in %q", errCertQueryNotFound, parts[1], query)
			}
			if current, ok = object[parts[1]]; !ok {
				return nil, fmt.Errorf("%w: key %q in %q", errCertQueryNotFound, parts[1], query)
			}
		}
		for _, index := range certQueryIndexPattern.FindAllStringSubmatch(parts[2], -1) {
			list, ok := current.([]any)
			n, _ := strconv.Atoi(index[1])
			if !ok || n >= len(list) {
				return nil, fmt.Errorf("%w: index %d in %q", errCertQueryNotFound, n, query)
			}
			current = list[n]
		}
	}
	return current, nil
}

// certNormalize converts a YAML-decoded value to the shapes encoding/json produces, so values compare equal.
func certNormalize(value any) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(data, &out)
	return out, err
}

// TestCertQuery covers the query walker used by the fixture checks.
func TestCertQuery(t *testing.T) {
	var doc any
	require.NoError(t, json.Unmarshal([]byte(`{"vars":{"list":["a","b"],"flag":false,"nested":{"n":2}}}`), &doc))

	got, err := certQuery(doc, "vars.list[1]")
	require.NoError(t, err)
	assert.Equal(t, "b", got)

	got, err = certQuery(doc, "vars.flag")
	require.NoError(t, err)
	assert.Equal(t, false, got)

	got, err = certQuery(doc, "vars.nested.n")
	require.NoError(t, err)
	assert.InDelta(t, 2.0, got, 0)

	_, err = certQuery(doc, "vars.missing")
	require.ErrorIs(t, err, errCertQueryNotFound)

	_, err = certQuery(doc, "vars.list[5]")
	require.ErrorIs(t, err, errCertQueryNotFound)

	_, err = certQuery(doc, "vars.flag.deeper")
	require.ErrorIs(t, err, errCertQueryNotFound)
}

// TestValidateCertArgs makes sure fixtures cannot run commands that touch cloud accounts.
func TestValidateCertArgs(t *testing.T) {
	require.NoError(t, validateCertArgs([]string{"describe", "component", "vpc", "-s", "dev"}))
	require.NoError(t, validateCertArgs([]string{"hello", "--help"}))
	require.NoError(t, validateCertArgs([]string{"release", "images", "--help=hidden"}))
	require.ErrorIs(t, validateCertArgs([]string{"terraform", "apply", "vpc", "-s", "dev", "--", "--help"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"terraform", "apply", "vpc", "-s", "dev"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"auth", "login"}), errCertCommandNotAllowed)
	require.NoError(t, validateCertArgs([]string{"auth", "validate"}))
	require.NoError(t, validateCertArgs([]string{"profile", "show", "ci"}))
	require.ErrorIs(t, validateCertArgs([]string{"auth"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"auth", "exec", "--", "aws", "s3", "ls"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"profile", "use", "ci"}), errCertCommandNotAllowed)
	require.NoError(t, validateCertArgs([]string{"helm", "values", "web", "-s", "dev"}))
	require.NoError(t, validateCertArgs([]string{"kubernetes", "render", "app", "-s", "dev"}))
	require.NoError(t, validateCertArgs([]string{"kubernetes", "validate", "app", "-s", "dev"}))
	require.ErrorIs(t, validateCertArgs([]string{"kubernetes", "validate", "app", "-s", "dev", "--server"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"kubernetes", "validate", "app", "--server=true"}), errCertCommandNotAllowed)
	require.NoError(t, validateCertArgs([]string{"mcp", "list", "--format", "json"}))
	require.NoError(t, validateCertArgs([]string{"ai", "skill", "list", "--installed"}))
	require.NoError(t, validateCertArgs([]string{"describe", "config", "--ai", "--help"}))
	require.ErrorIs(t, validateCertArgs([]string{"mcp", "start"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"mcp", "install", "--dry-run"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"ai", "skill", "install", "atmos-terraform"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"ai", "ask", "hello"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"describe", "config", "--ai"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"describe", "config", "--ai=false", "--skill=atmos-terraform"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"list", "stacks", "--skill", "atmos-stacks"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"helm", "apply", "web", "-s", "dev"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"helm", "template", "web", "-s", "dev"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"kubernetes", "apply", "app", "-s", "dev"}), errCertCommandNotAllowed)
	require.NoError(t, validateCertArgs([]string{"aws", "cloudformation", "render", "vpc", "-s", "dev"}))
	require.NoError(t, validateCertArgs([]string{"aws", "cloudformation", "fmt", "--all", "-s", "dev", "--check"}))
	require.NoError(t, validateCertArgs([]string{"aws", "cloudformation", "apply", "vpc", "-s", "dev", "--dry-run"}))
	require.NoError(t, validateCertArgs([]string{"aws", "cloudformation", "delete", "--all", "-s", "dev", "--dry-run=true"}))
	require.ErrorIs(t, validateCertArgs([]string{"aws", "cloudformation", "apply", "vpc", "-s", "dev"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"aws", "cloudformation", "validate", "vpc", "--dry-run=false"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"aws", "cloudformation", "diff", "vpc", "--dry-run", "--dry-run=false"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"aws", "cloudformation", "plan", "--affected", "--dry-run"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"aws", "cloudformation", "render", "--affected"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"aws", "cloudformation", "output", "vpc", "--dry-run"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"aws", "cloudformation", "backend", "describe", "--dry-run"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"aws", "cloudformation", "changeset", "create", "--dry-run"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"aws", "cfn", "render", "vpc"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs([]string{"aws", "eks", "token"}), errCertCommandNotAllowed)
	require.ErrorIs(t, validateCertArgs(nil), errCertCommandNotAllowed)
}

// TestCertNormalize makes YAML and JSON values comparable.
func TestCertNormalize(t *testing.T) {
	got, err := certNormalize(map[string]any{"n": 1, "list": []any{"x"}})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"n": 1.0, "list": []any{"x"}}, got)
}

// TestCertCheckReportsWrongAnswers proves that a check fails, with a clear message, when the expected value is wrong.
func TestCertCheckReportsWrongAnswers(t *testing.T) {
	dir := filepath.Join(repoRoot, "certifications", "atmos-certified-associate", "fixtures", "q0001")
	require.DirExists(t, dir)
	ensureAtmosRunner(t)
	env := certFixtureEnv(t)

	var wrong certCheck
	require.NoError(t, yaml.Unmarshal([]byte(`
args: [describe, component, vpc, -s, dev, --format, json]
query: vars.nat_gateway_enabled
equals: true
output_contains: [this text is not in the output]
`), &wrong))
	failures := evalCertCheck(dir, env, &wrong)
	require.Len(t, failures, 2)
	assert.Contains(t, failures[0], `output does not contain "this text is not in the output"`)
	assert.Contains(t, failures[1], "query vars.nat_gateway_enabled: want true, got false")

	var right certCheck
	require.NoError(t, yaml.Unmarshal([]byte(`
args: [describe, component, vpc, -s, dev, --format, json]
query: vars.nat_gateway_enabled
equals: false
`), &right))
	assert.Empty(t, evalCertCheck(dir, env, &right))

	disallowed := certCheck{Args: []string{"terraform", "apply", "vpc", "-s", "dev"}}
	failures = evalCertCheck(dir, env, &disallowed)
	require.Len(t, failures, 1)
	assert.Contains(t, failures[0], "command not allowed")
}

func TestCertIsolatedEnv(t *testing.T) {
	home := filepath.Join("tmp", "home")
	env := certIsolatedEnv([]string{
		"PATH=/usr/bin", "AWS_PROFILE=prod", "AWS_ACCESS_KEY_ID=key", "ATMOS_PROFILE=ci",
		"AZURE_CLIENT_SECRET=s", "ARM_CLIENT_ID=c", "GOOGLE_APPLICATION_CREDENTIALS=f", "CLOUDSDK_CONFIG=d", "LANG=C",
	}, home)

	assert.Contains(t, env, "PATH=/usr/bin")
	assert.Contains(t, env, "LANG=C")
	assert.Contains(t, env, "AWS_EC2_METADATA_DISABLED=true")
	assert.Contains(t, env, "ATMOS_TELEMETRY_ENABLED=false")
	assert.Contains(t, env, "HOME="+home)
	for _, kv := range env {
		for _, dropped := range []string{"AWS_PROFILE=", "AWS_ACCESS_KEY_ID=", "ATMOS_PROFILE=", "AZURE_", "ARM_", "GOOGLE_", "CLOUDSDK_"} {
			assert.False(t, strings.HasPrefix(kv, dropped), "%s must be removed from the fixture environment", kv)
		}
	}
}
