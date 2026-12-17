package cmd

import (
	"github.com/spf13/cobra"

	errUtils "github.com/cloudposse/atmos/errors"
)

const (
	experimentalModeSilence   = "silence"
	experimentalModeDisable   = "disable"
	experimentalModeWarn      = "warn"
	experimentalModeWarnDaily = "warn-daily"
	experimentalModeError     = "error"
	experimentalEnableHint    = "Enable with settings.experimental: warn"
)

// experimentalCommandError applies settings.experimental to one run of an experimental command.
// It shows the experimental notice when the mode calls for it and returns the error that stops a
// disabled command, or nil when the command may run. The feature argument names the experimental
// command, and warningKey identifies it for the once-a-day warning. An empty mode means warn-daily.
func experimentalCommandError(cmd *cobra.Command, feature, warningKey, mode string) error {
	if mode == "" {
		mode = experimentalModeWarnDaily
	}

	switch mode {
	case experimentalModeSilence:
		// Do nothing - completely silent.
	case experimentalModeDisable:
		// Command is registered but disabled at runtime.
		return errUtils.Build(errUtils.ErrExperimentalDisabled).
			WithContext("command", feature).
			WithHint(experimentalEnableHint).
			Err()
	case experimentalModeWarn, experimentalModeWarnDaily:
		if shouldShowExperimentalWarning(warningKey, mode) {
			showExperimentalCommandNotice(cmd, feature)
		}
	case experimentalModeError:
		showExperimentalCommandNotice(cmd, feature)
		return errUtils.Build(errUtils.ErrExperimentalRequiresIn).
			WithContext("command", feature).
			WithHint(experimentalEnableHint).
			Err()
	}
	return nil
}
