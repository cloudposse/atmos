package starlark

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/progress"
	"go.starlark.net/starlark"

	"github.com/cloudposse/atmos/pkg/ci"
	"github.com/cloudposse/atmos/pkg/git/sandbox"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/terminal"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/spinner"
)

// openSandbox finishes its preparation renderer before the callback starts a test UI.
// Copy progress stays scoped and static when invoked inside a capture or parallel task.
//
//nolint:gocritic // Copy options so the progress callback stays local to preparation.
func (s *session) openSandbox(ctx context.Context, t *starlark.Thread, opts sandbox.Options) (*sandbox.Sandbox, error) {
	term := terminal.New()
	live := s.ownsTerminal(t) && !ci.IsCI() && term.IsTTY(terminal.Stderr) && term.IsTTY(terminal.Stdout)
	activity := spinner.New("Preparing isolated checkout")
	output := ui.New(s.writer(t, stderrStream))
	writeLine := func(message string) {
		output.Writef("%s\n", message)
	}
	var updateLine func(string)
	if live {
		activity.SetInterruptHandler(s.interrupt.request)
		activity.Start()
		writeLine = activity.Println
		updateLine = activity.Update
		defer func() {
			activity.Stop()
			if s.interrupt.interrupted() {
				output.Writef("Checks canceled.\n")
			}
		}()
	}
	configureSandboxProgress(&opts, writeLine, updateLine)
	return sandbox.Open(ctx, opts)
}

// configureSandboxProgress connects the preparation events to either a live
// renderer or a static log. A nil updateLine selects the static log.
func configureSandboxProgress(opts *sandbox.Options, writeLine, updateLine func(string)) {
	live := updateLine != nil
	const progressWidth = 18
	bar := ui.NewProgress(progress.WithWidth(progressWidth), progress.WithoutPercentage())
	lastPhase := ""
	opts.MeasureStagedCheckout = live
	opts.OnStagedSelection = func(paths []string) {
		writeLine(stagedSelectionMessage(paths))
	}
	opts.OnProgress = func(update sandbox.Progress) {
		message := update.Phase
		stagedCheckout := update.Phase == sandbox.StagedCheckoutPhase
		if update.Total > 0 {
			unit := "files"
			if stagedCheckout {
				unit = "tracked paths"
			}
			count := fmt.Sprintf("%d/%d %s", update.Completed, update.Total, unit)
			message = fmt.Sprintf("%s · %s", update.Phase, count)
			if live {
				message = fmt.Sprintf("%s %s · %s", update.Phase, bar.ViewAs(float64(update.Completed)/float64(update.Total)), count)
			}
		}
		if live {
			if stagedCheckout && update.Completed == update.Total {
				writeLine(message)
			}
			updateLine(message)
		} else if update.Phase != lastPhase {
			writeLine(message)
		}
		lastPhase = update.Phase
	}
}

// stagedSelectionMessage bounds the persistent output and escapes characters
// that could otherwise change how the terminal displays a Git path.
func stagedSelectionMessage(paths []string) string {
	const maxShown = 10
	var message strings.Builder
	fmt.Fprintf(&message, "Staged paths selected for checks: %d", len(paths))
	for _, path := range paths[:min(len(paths), maxShown)] {
		fmt.Fprintf(&message, "\n  %s", strconv.QuoteToASCII(iolib.MaskString(path)))
	}
	if remaining := len(paths) - maxShown; remaining > 0 {
		fmt.Fprintf(&message, "\n  … and %d more", remaining)
	}
	return message.String()
}
