// Package systempackages prepares package-manager transactions for the toolchain installer.
package systempackages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/viper"
	"golang.org/x/term"

	atmosio "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/process"
)

const diagnosticLimit = 64 * 1024

var (
	packageName           = regexp.MustCompile(`^[a-z0-9][a-z0-9.+_-]*$`)
	packageVersion        = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+:~_-]*$`)
	ErrDatabaseLocked     = errors.New("package database is locked")
	errInvalidTransaction = errors.New("invalid system package transaction")
)

// Selection describes a package after the resolver has checked installed state
// and chosen a manager-native candidate. A presence requirement has no pin.
type Selection struct {
	Name      string
	Requested string
	Pin       string
	Satisfied bool
}

// Transaction is a single invocation of apt-get or apk against the default root.
// An empty plan means all requirements are already satisfied.
type Transaction struct {
	manager string
	command string
	args    []string
	labels  []string
}

// Plan validates the complete batch before returning a runnable command. Keep
// the caller's ordering so the command and progress row describe the same work.
func Plan(manager string, selections []Selection) (*Transaction, error) {
	defer perf.Track(nil, "systempackages.Plan")()
	return PlanFor(manager, "", selections)
}

func PlanFor(manager, profile string, selections []Selection) (*Transaction, error) {
	defer perf.Track(nil, "systempackages.PlanFor")()
	t, err := newTransaction(manager, profile)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]Selection)
	for _, s := range selections {
		if err := s.validate(manager); err != nil {
			return nil, err
		}
		if previous, ok := seen[s.Name]; ok {
			if previous != s {
				return nil, fmt.Errorf("%w: conflicting selections for %s", errInvalidTransaction, s.Name)
			}
			continue
		}
		seen[s.Name] = s
		if s.Satisfied {
			continue
		}
		t.addPackage(s)
	}
	return t, nil
}

func newTransaction(manager, profile string) (*Transaction, error) {
	t := &Transaction{manager: manager}
	switch manager {
	case managerApt:
		t.command, t.args = "apt-get", []string{"install", "-y", endOptions}
	case managerBrew:
		t.command, t.args = managerBrew, []string{"install", "--formula", endOptions}
	case managerNix:
		if profile == "" {
			return nil, fmt.Errorf("%w: missing Nix profile", errInvalidTransaction)
		}
		t.command, t.args = managerNix, []string{"profile", "install", "--profile", profile, endOptions}
	case managerApk:
		t.command, t.args = managerApk, []string{"add", endOptions}
	default:
		return nil, fmt.Errorf("%w: unsupported manager %q", errInvalidTransaction, manager)
	}

	return t, nil
}

func validOperand(manager, name string) bool {
	switch manager {
	case managerApt:
		return packageName.MatchString(name) && !strings.HasSuffix(name, "-")
	case managerBrew:
		return validFormula(name)
	case managerNix:
		return validNix(name)
	default:
		return packageName.MatchString(name)
	}
}

func (s Selection) validate(manager string) error {
	if !validOperand(manager, s.Name) {
		return fmt.Errorf("%w: invalid %s package name %q", errInvalidTransaction, manager, s.Name)
	}
	if s.Requested != "present" && (!packageVersion.MatchString(s.Requested) || s.Pin == "") {
		return fmt.Errorf("%w: %s requires a resolved version", errInvalidTransaction, s.Name)
	}
	if s.Pin != "" && !packageVersion.MatchString(s.Pin) {
		return fmt.Errorf("%w: invalid %s version %q", errInvalidTransaction, s.Name, s.Pin)
	}
	return nil
}

func (t *Transaction) addPackage(s Selection) {
	operand, label := s.Name, s.Name
	if s.Pin != "" && (t.manager == managerApt || t.manager == managerApk) {
		operand += "=" + s.Pin
	}
	if s.Requested != "present" {
		label += "@" + s.Requested
	}
	t.args = append(t.args, operand)
	t.labels = append(t.labels, label)
}

func validNix(name string) bool {
	source, attr, ok := strings.Cut(name, "#")
	return ok && source != "" && attr != "" && !strings.Contains(attr, "#") && !strings.HasPrefix(source, "-") &&
		strings.IndexFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

// Command returns the executable and separate operands for dry-run presentation.
func (t *Transaction) Command() (string, []string) {
	defer perf.Track(nil, "systempackages.Transaction.Command")()
	if len(t.labels) == 0 {
		return "", nil
	}
	return t.command, slices.Clone(t.args)
}

func (t *Transaction) ProgressLine() string {
	defer perf.Track(nil, "systempackages.Transaction.ProgressLine")()
	if len(t.labels) == 0 {
		return ""
	}
	return fmt.Sprintf("Installing %s (%s)", strings.Join(t.labels, ", "), t.manager)
}

// Run executes a pre-resolved batch with the caller's privileges. The caller
// owns scheduling, terminal rendering, and verification of per-package results.
func (t *Transaction) Run(ctx context.Context) error {
	defer perf.Track(nil, "systempackages.Transaction.Run")()
	return t.RunWithOutput(ctx, nil, false)
}

// Authorize performs any interactive sudo authentication while the terminal
// belongs to the caller. The transaction itself always runs noninteractively.
func Authorize(ctx context.Context) error {
	defer perf.Track(nil, "systempackages.Authorize")()
	settings := viper.New()
	settings.MustBindEnv("ci", "CI")
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stderr.Fd())) || settings.GetString("ci") != "" {
		return nil
	}
	result := process.NewDefaultRunner().Run(ctx, process.TaskSpec{Command: "sudo", Args: []string{"-v"}, Streams: process.Streams{Stdin: os.Stdin, Stdout: os.Stderr, Stderr: os.Stderr}, SkipMetrics: true})
	if err := result.Err; err != nil {
		return fmt.Errorf("package installation requires root or authorized sudo: %w", errors.Join(ctx.Err(), err))
	}
	return nil
}

func (t *Transaction) RunWithOutput(ctx context.Context, live io.Writer, elevate bool) error {
	defer perf.Track(nil, "systempackages.Transaction.RunWithOutput")()
	if len(t.labels) == 0 {
		return nil
	}
	name, args := t.Command()
	if elevate {
		if _, err := exec.LookPath("sudo"); err != nil {
			return fmt.Errorf("installing with %s requires root or sudo: %w", name, err)
		}
		args = append([]string{"-n", endOptions, name}, args...)
		name = "sudo"
	}
	env := os.Environ()
	if t.manager == managerBrew {
		env = append(env, "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_INSTALL_UPGRADE=1")
	}
	if t.manager == managerApt {
		env = append(env, "DEBIAN_FRONTEND=noninteractive")
	}
	var tail diagnosticTail
	// Use a single pipe and masking writer so stdout/stderr stay ordered
	// and a split write cannot bypass secret masking.
	var sink io.Writer = &tail
	if live != nil {
		sink = io.MultiWriter(&tail, live)
	}
	output := atmosio.NewStreamingMaskWriter(sink)
	result := process.NewDefaultRunner().Run(ctx, process.TaskSpec{Command: name, Args: args, Env: env, Streams: process.Streams{Stdout: output, Stderr: output}, SkipMetrics: true})
	err := errors.Join(result.Err, output.Flush())
	if err == nil {
		return nil
	}
	if databaseLocked(t.manager, tail) {
		err = errors.Join(ErrDatabaseLocked, err)
	}
	label := t.ProgressLine()
	if elevate {
		label += " (requires root or authorized noninteractive sudo)"
	}
	return fmt.Errorf("%s: %w%s", label, errors.Join(ctx.Err(), err), tail.message())
}

// Only retry a failure to acquire the manager's initial database lock.
// Additional transaction output could indicate a partially executed install.
func databaseLocked(manager string, tail diagnosticTail) bool {
	if tail.truncated {
		return false
	}
	lines := strings.Split(strings.TrimSpace(string(tail.data)), newline)
	if len(lines) > 2 {
		return false
	}
	var detailPrefix string
	switch manager {
	case managerApk:
		if lines[0] != "ERROR: Unable to lock database: Resource temporarily unavailable" {
			return false
		}
		detailPrefix = "ERROR: Failed to open apk database:"
	case managerApt:
		if !strings.HasPrefix(lines[0], "E: Could not get lock /var/lib/dpkg/lock") || !strings.Contains(lines[0], "held by process") {
			return false
		}
		detailPrefix = "E: Unable to acquire the dpkg frontend lock"
	default:
		return false
	}
	return len(lines) == 1 || strings.HasPrefix(lines[1], detailPrefix)
}

type diagnosticTail struct {
	data      []byte
	truncated bool
}

func (t *diagnosticTail) Write(p []byte) (int, error) {
	defer perf.Track(nil, "systempackages.diagnosticTail.Write")()
	n := len(p)
	if n >= diagnosticLimit {
		t.truncated = t.truncated || len(t.data) > 0 || n > diagnosticLimit
		t.data = append(t.data[:0], p[n-diagnosticLimit:]...)
		return n, nil
	}
	if overflow := len(t.data) + n - diagnosticLimit; overflow > 0 {
		t.truncated = true
		t.data = t.data[:copy(t.data, t.data[overflow:])]
	}
	t.data = append(t.data, p...)
	return n, nil
}

func (t *diagnosticTail) message() string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, ansi.Strip(string(t.data)))
	lines := strings.TrimSpace(clean)
	if t.truncated {
		lines = "[earlier output truncated]\n" + lines
	}
	if lines == "" {
		return ""
	}
	return newline + lines
}
