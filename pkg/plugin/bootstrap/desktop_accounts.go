package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/huh"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/interactive"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/xdg"
)

const accountLockTimeout = 10 * time.Second

const selectionFileMode = 0o600

type desktopAccount struct {
	ID  string `json:"account_uuid"`
	URL string `json:"url"`
}
type accountPicker func(context.Context, string, []desktopAccount) (string, error)

func pickDesktopAccount(ctx context.Context, scope string, accounts []desktopAccount) (string, error) {
	var choices []string
	var options []huh.Option[string]
	for _, account := range accounts {
		label := fmt.Sprintf("%s (%s)", account.URL, account.ID)
		choices = append(choices, label)
		options = append(options, huh.NewOption(label, account.ID))
	}
	if !interactive.Available() {
		if len(accounts) == 1 {
			return "", fmt.Errorf("%w: remembered 1Password account unavailable. Select a replacement in a terminal or set OP_ACCOUNT", errUtils.ErrAuthenticationUnavailable)
		}
		return "", fmt.Errorf("%w: multiple 1Password accounts: %s. Set spec.account on the identity, options.account on a bare store or OP_ACCOUNT", errUtils.ErrAuthenticationUnavailable, strings.Join(choices, ", "))
	}
	var selected string
	kind, name, _ := strings.Cut(scope, "/")
	if kind == "onepassword" {
		kind, name, _ = strings.Cut(name, "/")
	}
	title := fmt.Sprintf("Select a 1Password account for %s %q", kind, name)
	field := huh.NewSelect[string]().Title(title).Options(options...).Value(&selected)
	err := huh.NewForm(huh.NewGroup(field)).WithOutput(os.Stderr).RunWithContext(ctx)
	return selected, err
}

func accountPath(project, scope string) (string, error) {
	root, err := filepath.Abs(project)
	if err != nil {
		return "", err
	}
	key := sha256.Sum256([]byte(root + "\x00" + scope))
	return filepath.Join(xdg.LookupXDGCacheDir("onepassword"), fmt.Sprintf("%x", key)), nil
}

// Serialize the entire selection and approval with logout, even when there
// is no prior selection file. The UUID file is atomically replaced.
func lockDesktopAccount(ctx context.Context, path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), sessionDirectoryMode); err != nil {
		return nil, err
	}
	wait, cancel := context.WithTimeout(ctx, accountLockTimeout)
	defer cancel()
	release, err := filelock.New(path + ".lock").Exclusive(wait)
	if errors.Is(wait.Err(), context.DeadlineExceeded) && err != nil {
		return nil, fmt.Errorf("waiting for 1Password account selection: finish the account prompt in the other Atmos command and retry: %w", err)
	}
	return release, err
}

func forgetDesktopAccount(ctx context.Context, project, scope string) error {
	path, err := accountPath(project, scope)
	if err != nil {
		return err
	}
	release, err := lockDesktopAccount(ctx, path)
	if err != nil {
		return err
	}
	defer release()
	err = os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func selectDesktopAccount(ctx context.Context, scope, raw, path string, pick accountPicker) (string, error) {
	entries, err := parseDesktopAccounts(raw)
	if err != nil {
		return "", err
	}
	saved, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	for _, entry := range entries {
		if entry.ID == string(saved) {
			return entry.ID, nil
		}
	}
	// Never silently switch accounts after the selected account disappears.
	if len(entries) == 1 && len(saved) == 0 {
		return entries[0].ID, nil
	}
	return pick(ctx, scope, entries)
}

func rememberDesktopAccount(path, account string) error {
	if err := os.MkdirAll(filepath.Dir(path), sessionDirectoryMode); err != nil {
		return err
	}
	return filesystem.NewOSFileSystem().WriteFileAtomic(path, []byte(account), selectionFileMode)
}

func parseDesktopAccounts(raw string) ([]desktopAccount, error) {
	var entries []desktopAccount
	if json.Unmarshal([]byte(raw), &entries) != nil || len(entries) == 0 {
		return nil, errUtils.ErrPluginProtocol
	}
	for _, entry := range entries {
		if entry.ID == "" || strings.ContainsAny(entry.URL+entry.ID, "\x1b\r\n") {
			return nil, errUtils.ErrPluginProtocol
		}
	}
	return entries, nil
}
