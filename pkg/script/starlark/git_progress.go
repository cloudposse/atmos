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
	const progressWidth = 18
	bar := ui.NewProgress(progress.WithWidth(progressWidth), progress.WithoutPercentage())
	if live {
		activity.SetInterruptHandler(s.interrupt.request)
		activity.Start()
		defer func() {
			activity.Stop()
			if s.interrupt.interrupted() {
				fmt.Fprintln(s.writer(t, stderrStream), "Checks canceled.")
			}
		}()
	}
	lastPhase := ""
	opts.MeasureStagedCheckout = live
	opts.OnStagedSelection = func(paths []string) {
		message := stagedSelectionMessage(paths)
		if live {
			activity.Println(message)
		} else {
			fmt.Fprintln(s.writer(t, stderrStream), message)
		}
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
				activity.Println(message)
			}
			activity.Update(message)
		} else if update.Phase != lastPhase {
			fmt.Fprintln(s.writer(t, stderrStream), message)
		}
		lastPhase = update.Phase
	}
	return sandbox.Open(ctx, opts)
}

// stagedSelectionMessage bounds the persistent output and escapes characters
// that could otherwise change how the terminal displays a Git path.
func stagedSelectionMessage(paths []string) string {
	const maxShown = 10
	var message strings.Builder
	fmt.Fprintf(&message, "Staged paths selected for checks: %d", len(paths))
	for _, path := range paths[:min(len(paths), maxShown)] {
		fmt.Fprintf(&message, "\n  %s", strconv.QuoteToASCII(path))
	}
	if remaining := len(paths) - maxShown; remaining > 0 {
		fmt.Fprintf(&message, "\n  … and %d more", remaining)
	}
	return message.String()
}
