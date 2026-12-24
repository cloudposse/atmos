package cache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/ui"
)

// certCommonName is the subject CN used to locate the certificate for removal.
const certCommonName = "Atmos Terraform Registry Cache"

const (
	macosSecurityCommand    = "security"
	macosSystemKeychainPath = "/Library/Keychains/System.keychain"
)

type windowsTrustStoreScope string

// GOOS values that have an OS trust store Atmos manages.
const (
	goosDarwin  = "darwin"
	goosWindows = "windows"
)

const (
	windowsTrustStoreCurrentUser  windowsTrustStoreScope = "CurrentUser"
	windowsTrustStoreLocalMachine windowsTrustStoreScope = "LocalMachine"
)

var (
	trustRuntimeGOOS        = runtime.GOOS
	runTrustCommandFunc     = runTrustCommand
	installWindowsTrustFunc = installWindowsTrust
	removeWindowsTrustFunc  = removeWindowsTrust
	trustCommandTimeout     = 30 * time.Second
	isGitHubActionsFunc     = isGitHubActions
)

// TrustInstructions returns whether OS trust-store installation is required on this
// platform, plus a human note. On Linux/BSD Atmos trusts the cert via SSL_CERT_FILE
// automatically, so no trust-store change is needed.
func TrustInstructions() (required bool, note string) {
	defer perf.Track(nil, "cache.TrustInstructions")()

	switch trustRuntimeGOOS {
	case goosDarwin:
		if macOSUsesSystemTrustStore() {
			return true, "Installs the certificate into the macOS System keychain."
		}
		return true, "Installs the certificate into your login keychain (you may be prompted for your password)."
	case goosWindows:
		return true, fmt.Sprintf("Installs the certificate into the Windows %s Root certificate store.", windowsTrustStoreScopeForInstall())
	default:
		return false, "Not required on this platform: Atmos trusts the cache certificate via SSL_CERT_FILE automatically."
	}
}

// InstallTrust adds the proxy certificate to the OS trust store so terraform/tofu
// trust the cache proxy. Used by `atmos terraform cache trust`. It is a no-op (nil)
// on platforms where Atmos handles trust via SSL_CERT_FILE.
//
// After the new certificate is trusted, the entry of the certificate it replaced
// (kept as proxy-previous.pem) is removed. Failing to remove it only warns: the new
// certificate is already trusted, and the next trust run retries.
func InstallTrust(certPath string) error {
	defer perf.Track(nil, "tfcache.InstallTrust")()

	if _, err := os.Stat(certPath); err != nil {
		return fmt.Errorf("%w: cache certificate not found at %q (run a terraform command with the cache enabled first): %w", errUtils.ErrInvalidConfig, certPath, err)
	}

	var err error
	switch trustRuntimeGOOS {
	case goosDarwin:
		err = installMacOSTrust(certPath)
	case goosWindows:
		err = installWindowsTrustStore(certPath)
	default:
		return nil
	}
	if err != nil {
		return err
	}

	removed, prevErr := removePreviousTrust(certPath)
	switch {
	case prevErr != nil:
		ui.Warning(fmt.Sprintf("Could not remove the previous Terraform registry cache certificate from the trust store "+
			"(run `atmos terraform cache trust` again to retry): %v", prevErr))
	case removed:
		ui.Info("Removed the previous Terraform registry cache certificate from the trust store")
	}
	return nil
}

// RemoveTrust removes the proxy certificate from the OS trust store, along with the
// certificate it replaced (proxy-previous.pem) when that one is still trusted. Used by
// `atmos terraform cache untrust`.
func RemoveTrust(certPath string) error {
	defer perf.Track(nil, "tfcache.RemoveTrust")()

	switch trustRuntimeGOOS {
	case goosDarwin, goosWindows:
	default:
		return nil
	}

	// Remove the previous entry first (matched by thumbprint), so removing the current
	// one by subject name below matches a single certificate.
	_, prevErr := removePreviousTrust(certPath)

	var err error
	if trustRuntimeGOOS == goosDarwin {
		err = removeMacOSTrust(certPath)
	} else {
		err = removeWindowsTrustStore(certPath)
	}
	return errors.Join(prevErr, err)
}

// installWindowsTrustStore installs the certificate on Windows. CI runners prefer
// certutil's enterprise Root store (avoids the CurrentUser Root confirmation prompt),
// but certutil occasionally hangs on hosted runners and gets killed at the command
// timeout with no output — so any certutil failure falls back to the native crypt32
// installer, which writes the LocalMachine Root store directly with no subprocess.
// Mirrors installMacOSTrust's system-keychain → login-keychain fallback.
func installWindowsTrustStore(certPath string) error {
	if windowsUsesCertutilTrustCommand() {
		err := runTrustCommandFunc("certutil", "-addstore", "-enterprise", "-f", "Root", certPath)
		if err == nil {
			return nil
		}
		if fallbackErr := nativeWindowsTrustInstall(certPath); fallbackErr != nil {
			return fmt.Errorf("%w; native trust store fallback failed: %w", err, fallbackErr)
		}
		return nil
	}
	return nativeWindowsTrustInstall(certPath)
}

// removeWindowsTrustStore removes the certificate on Windows, trying certutil's
// enterprise store first on CI and falling back to the native remover — which also
// covers a certificate that a fallback install placed in the LocalMachine Root store
// rather than the enterprise store.
func removeWindowsTrustStore(certPath string) error {
	return removeWindowsTrustStoreMatching(certPath, certCommonName)
}

// removeWindowsTrustStoreMatching is removeWindowsTrustStore with the certutil
// certificate ID (subject name or SHA-1 thumbprint) to delete. The native remover
// always matches the exact certificate in certPath.
func removeWindowsTrustStoreMatching(certPath, certID string) error {
	if windowsUsesCertutilTrustCommand() {
		err := runTrustCommandFunc("certutil", "-delstore", "-enterprise", "Root", certID)
		if err == nil {
			return nil
		}
		if fallbackErr := nativeWindowsTrustRemove(certPath); fallbackErr != nil {
			return fmt.Errorf("%w; native trust store fallback failed: %w", err, fallbackErr)
		}
		return nil
	}
	return nativeWindowsTrustRemove(certPath)
}

func nativeWindowsTrustInstall(certPath string) error {
	// Snapshot the package-level function var before runTrustOperation spawns
	// its background goroutine, rather than letting the closure read it live:
	// on a timeout, runTrustOperation returns to the caller while that
	// goroutine keeps running (there's no context to cancel a plain Go func
	// with), and a caller (in practice, a test's t.Cleanup) that reassigns
	// installWindowsTrustFunc afterward would race with this goroutine's read
	// of it. The goroutine now only ever touches its own private copy.
	install := installWindowsTrustFunc
	return runTrustOperation("Windows trust store install", func() error {
		return install(certPath)
	})
}

func nativeWindowsTrustRemove(certPath string) error {
	// See nativeWindowsTrustInstall: same snapshot-before-async-use reasoning.
	remove := removeWindowsTrustFunc
	return runTrustOperation("Windows trust store removal", func() error {
		return remove(certPath)
	})
}

func installMacOSTrust(certPath string) error {
	if macOSUsesSystemTrustStore() {
		err := runTrustCommandFunc("sudo", macosSecurityCommand, "add-trusted-cert", "-d", "-r", "trustRoot", "-p", "ssl", "-k", macosSystemKeychainPath, certPath)
		if err == nil {
			return nil
		}
		if fallbackErr := installMacOSLoginKeychainTrust(certPath); fallbackErr != nil {
			return fmt.Errorf("%w; fallback to login keychain failed: %w", err, fallbackErr)
		}
		return nil
	}
	return installMacOSLoginKeychainTrust(certPath)
}

func installMacOSLoginKeychainTrust(certPath string) error {
	keychain, err := loginKeychainPath()
	if err != nil {
		return err
	}
	return runTrustCommandFunc(macosSecurityCommand, "add-trusted-cert", "-r", "trustRoot", "-k", keychain, certPath)
}

func removeMacOSTrust(certPath string) error {
	return removeMacOSTrustMatching(certPath, "-c", certCommonName)
}

// removeMacOSTrustMatching is removeMacOSTrust with the keychain `delete-certificate`
// selector for the System keychain: "-c" with the subject name, or "-Z" with the SHA-1
// thumbprint. The login keychain removal always matches the exact certificate in
// certPath.
func removeMacOSTrustMatching(certPath, selectorFlag, selector string) error {
	if macOSUsesSystemTrustStore() {
		err := runTrustCommandFunc("sudo", macosSecurityCommand, "delete-certificate", selectorFlag, selector, macosSystemKeychainPath)
		if err == nil {
			return nil
		}
		if fallbackErr := runTrustCommandFunc(macosSecurityCommand, "remove-trusted-cert", certPath); fallbackErr != nil {
			return fmt.Errorf("%w; fallback to login keychain failed: %w", err, fallbackErr)
		}
		return nil
	}
	return runTrustCommandFunc(macosSecurityCommand, "remove-trusted-cert", certPath)
}

// loginKeychainPath resolves the user's login keychain.
func loginKeychainPath() (string, error) {
	home, err := homedir.Dir()
	if err != nil {
		return "", fmt.Errorf("%w: resolving home directory: %w", errUtils.ErrInvalidConfig, err)
	}
	return filepath.Join(home, "Library", "Keychains", "login.keychain-db"), nil
}

// runTrustCommand runs an OS trust-store command, surfacing its output on failure.
func runTrustCommand(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), trustCommandTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = os.Stdin
	out, err := cmd.CombinedOutput()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%w: %s timed out after %s: %w: %s", errUtils.ErrInvalidConfig, name, trustCommandTimeout, err, string(out))
		}
		return fmt.Errorf("%w: %s failed: %w: %s", errUtils.ErrInvalidConfig, name, err, string(out))
	}
	return nil
}

func runTrustOperation(name string, fn func() error) error {
	done := make(chan error, 1)
	go func() {
		done <- fn()
	}()

	timer := time.NewTimer(trustCommandTimeout)
	defer timer.Stop()

	select {
	case err := <-done:
		return err
	case <-timer.C:
		return fmt.Errorf("%w: %s timed out after %s", errUtils.ErrInvalidConfig, name, trustCommandTimeout)
	}
}

func windowsTrustStoreScopeForInstall() windowsTrustStoreScope {
	if isGitHubActionsFunc() {
		return windowsTrustStoreLocalMachine
	}
	return windowsTrustStoreCurrentUser
}

func windowsUsesCertutilTrustCommand() bool {
	return isGitHubActionsFunc()
}

func macOSUsesSystemTrustStore() bool {
	return isGitHubActionsFunc()
}

func isGitHubActions() bool {
	return os.Getenv("GITHUB_ACTIONS") == "true" ||
		os.Getenv("ACTIONS_ORCHESTRATION_ID") != "" ||
		os.Getenv("ACTIONS_RUNNER_RETURN_JOB_RESULT_FOR_HOSTED") != ""
}
