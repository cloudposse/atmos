package config

import (
	"errors"
	"os"

	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/edition"
	log "github.com/cloudposse/atmos/pkg/logger"
)

// standaloneFragmentsBehavior is the edition transition that loads the working directory's
// atmos.d/.atmos.d fragments when no base Atmos config file exists. Earlier pins load only the
// Git root's fragments in that case, so a non-Git directory's fragments stay ignored.
const standaloneFragmentsBehavior = "config.standalone_fragments"

// standaloneFragmentsEnabled reports whether the working directory's fragments load without a base
// config file at the given edition pin. Unpinned projects and pins on or after the transition
// date use the new behavior.
func standaloneFragmentsEnabled(pin string) (bool, error) {
	return edition.BehaviorChanged(pin, standaloneFragmentsBehavior)
}

// standaloneFragmentsReported is standaloneFragmentsEnabled for read-only reporting, which has no
// error path. An invalid pin already fails LoadConfig, so reporting selects the current behavior.
func standaloneFragmentsReported(pin string) bool {
	enabled, err := standaloneFragmentsEnabled(pin)
	return err != nil || enabled
}

// preConfigEditionPin returns the edition pin known before any configuration file is parsed:
// the --edition flag or ATMOS_EDITION.
func preConfigEditionPin() string {
	return resolveEditionPin(viper.New())
}

// mergeStandaloneImports loads atmos.d/.atmos.d fragments over the built-in defaults when no base
// config file exists. The Git root's fragments load in every edition. The working directory's
// fragments load afterwards, at higher precedence, from the config.standalone_fragments transition
// onward. The pin is read after the Git root's fragments merge, so a pin declared there applies;
// a pin declared in a working-directory fragment cannot select whether that fragment loads.
// It reports whether the working directory's fragments took part in loading.
func mergeStandaloneImports(cwd string, v *viper.Viper) (bool, error) {
	gitRoot := defaultConfigGitRootDir("")
	if gitRoot != "" {
		log.Debug("Loading .atmos.d from git root", "path", gitRoot)
		if err := mergeDefaultImports(gitRoot, v); err != nil {
			if !errors.Is(err, errUtils.ErrAtmosDirConfigNotFound) {
				return false, err
			}
			// Non-fatal: directory doesn't exist, continue with default config.
			log.Trace("Failed to load .atmos.d from git root", "path", gitRoot, "error", err)
		}
	}

	enabled, err := standaloneFragmentsEnabled(resolveEditionPin(v))
	if err != nil || !enabled || shouldExcludePathForTesting(cwd) {
		return false, err
	}
	if sameDirectory(gitRoot, cwd) {
		// The Git root's fragments, already merged above, are the working directory's.
		return true, nil
	}
	log.Trace("Checking for .atmos.d in working directory", "path", cwd)
	return true, loadAtmosDFromDirectory(cwd, v)
}

// sameDirectory reports whether a and b name the same existing directory, following symlinks.
func sameDirectory(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}
