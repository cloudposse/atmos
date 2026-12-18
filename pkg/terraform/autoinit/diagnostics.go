package autoinit

import (
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	atmosansi "github.com/cloudposse/atmos/pkg/ansi"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Diagnosis summarizes what terraform/tofu output told us about the init state after a
// subcommand failed.
type Diagnosis struct {
	// InitRequired reports whether the output indicates `init` must run again.
	InitRequired bool
	// ReconfigureRequired reports whether the backend configuration changed.
	ReconfigureRequired bool
	// UpgradeRequired reports whether provider/module constraints require `-upgrade`.
	UpgradeRequired bool
	// Matched is the signature substring that produced this Diagnosis, for debug logs.
	Matched string
}

// signature pairs a known terraform/OpenTofu diagnostic substring with the Diagnosis it implies.
type signature struct {
	text string
	diag Diagnosis
}

// signatures is scanned in full by Classify -- every matching entry contributes its flags, not
// just the first. Reconfigure/upgrade signatures also imply InitRequired, since resolving either
// requires running init again.
var signatures = []signature{
	{"must use terraform init -upgrade", Diagnosis{InitRequired: true, UpgradeRequired: true}},
	{"must use tofu init -upgrade", Diagnosis{InitRequired: true, UpgradeRequired: true}},
	{"Backend configuration changed", Diagnosis{InitRequired: true, ReconfigureRequired: true}},
	{`Backend initialization required, please run "terraform init"`, Diagnosis{InitRequired: true}},
	{`Backend initialization required, please run "tofu init"`, Diagnosis{InitRequired: true}},
	{"Required plugins are not installed", Diagnosis{InitRequired: true}},
	{"run tofu init to ensure all providers are correctly", Diagnosis{InitRequired: true}},
	{"run terraform init to ensure all providers are correctly", Diagnosis{InitRequired: true}},
	{"Inconsistent dependency lock file", Diagnosis{InitRequired: true}},
	{"Module not installed", Diagnosis{InitRequired: true}},
	{"Module source has changed", Diagnosis{InitRequired: true}},
	{"Module version requirements have changed", Diagnosis{InitRequired: true}},
}

// Classify inspects raw terraform/tofu output for known init-related diagnostics and returns the
// combined Diagnosis; output is normalized first (see normalize), since captured subprocess output
// may still carry color codes and terraform/tofu wrap diagnostic text across gutter-prefixed lines.
// Every matching signature is scanned (not just the first) and their flags are
// OR'd together, since a single failure can legitimately surface more than one diagnostic (e.g.
// both "Backend configuration changed" and a "-upgrade" notice) and recovery needs to know about
// all of them to run a single init with every required flag. Matched joins every matching
// signature's text (comma-separated) for debug logging. Returns a zero Diagnosis when nothing
// matches.
func Classify(output string) Diagnosis {
	defer perf.Track(nil, "autoinit.Classify")()

	plain := normalize(output)
	var d Diagnosis
	var matched []string
	for _, sig := range signatures {
		if !strings.Contains(plain, sig.text) {
			continue
		}
		d.InitRequired = d.InitRequired || sig.diag.InitRequired
		d.ReconfigureRequired = d.ReconfigureRequired || sig.diag.ReconfigureRequired
		d.UpgradeRequired = d.UpgradeRequired || sig.diag.UpgradeRequired
		matched = append(matched, sig.text)
	}
	if len(matched) > 0 {
		d.Matched = strings.Join(matched, ", ")
	}
	return d
}

// diagnosticGutter is the box-drawing character terraform/tofu prefix to each line of a diagnostic.
const diagnosticGutter = "│"

// normalize prepares raw terraform/tofu output for signature matching: it strips ANSI codes,
// drops the diagnostic gutter, and collapses every whitespace run (including newlines) to a single
// space. Terraform/tofu word-wrap diagnostic text, so a multi-word signature such as
// "must use terraform init -upgrade" is often split as "must use\n│ terraform init -upgrade" and
// would never match the raw output.
func normalize(output string) string {
	plain := atmosansi.Strip(output)
	plain = strings.ReplaceAll(plain, diagnosticGutter, " ")
	return strings.Join(strings.Fields(plain), " ")
}

// Recovery describes the init recovery Atmos should perform after Classify reports a Diagnosis.
type Recovery struct {
	// Run reports whether init should be re-run.
	Run bool
	// WithReconfigure reports whether the re-run should add `-reconfigure`.
	WithReconfigure bool
	// WithUpgrade reports whether the re-run should add `-upgrade`.
	WithUpgrade bool
}

// ShouldRecover applies Atmos's init recovery policy to d: no recovery when nothing was diagnosed,
// an error (never a silent init) when the caller explicitly opted out of implicit init, an error
// when a required upgrade or reconfigure is itself disabled by policy, and otherwise a concrete
// Recovery describing the re-run; optedOut reflects the caller's own opt-out signals (--skip-init,
// components.terraform.init.mode: never, deploy_run_init: false); mode is accepted for
// troubleshooting context in the debug log even though the opt-out itself is the caller's
// responsibility to compute.
func ShouldRecover(
	d Diagnosis,
	mode schema.TerraformInitMode,
	reconfigure schema.TerraformInitReconfigure,
	upgrade schema.TerraformInitUpgrade,
	optedOut bool,
) (Recovery, error) {
	defer perf.Track(nil, "autoinit.ShouldRecover")()

	log.Debug("autoinit: init recovery decision", "mode", string(mode), "opted_out", optedOut, "matched", d.Matched)

	if !d.InitRequired {
		return Recovery{}, nil
	}
	if optedOut {
		return Recovery{}, errUtils.Build(errUtils.ErrTerraformInitRequired).
			WithHint("Run `atmos terraform init <component> -s <stack>`, or remove `--skip-init` / set `components.terraform.init.mode: auto` so Atmos initializes automatically.").
			Err()
	}
	if d.UpgradeRequired && upgrade == schema.TerraformInitUpgradeNever {
		return Recovery{}, errUtils.Build(errUtils.ErrTerraformInitUpgradeRequired).
			WithHint("Run `atmos terraform init <component> -s <stack> -- -upgrade`, or set `components.terraform.init.upgrade: auto` (`--init-upgrade=auto`) so Atmos upgrades automatically.").
			Err()
	}
	if d.ReconfigureRequired && reconfigure == schema.TerraformInitReconfigureNever {
		return Recovery{}, errUtils.Build(errUtils.ErrTerraformInitReconfigureRequired).
			WithHint("Inspect the existing state and the new backend settings. If you intend to use the new backend without migrating state, run `atmos terraform init <component> -s <stack> -- -reconfigure`.").
			Err()
	}

	return Recovery{
		Run:             true,
		WithUpgrade:     d.UpgradeRequired || upgrade == schema.TerraformInitUpgradeAlways,
		WithReconfigure: d.ReconfigureRequired || reconfigure == schema.TerraformInitReconfigureAlways,
	}, nil
}
