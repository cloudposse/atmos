package bootstrap

import (
	"context"
	"os"
	"testing"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/stretchr/testify/require"
)

func TestDesktopAccountSelection(t *testing.T) {
	t.Setenv("ATMOS_XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	const scope = "onepassword/account/work"
	path, err := accountPath(root, scope)
	require.NoError(t, err)
	const raw = `[{"url":"work.test","account_uuid":"aaa"},{"url":"personal.test","account_uuid":"bbb"}]`
	const single = `[{"url":"work.test","account_uuid":"aaa"}]`
	calls := 0
	pick := func(ctx context.Context, label string, entries []desktopAccount) (string, error) {
		calls++
		require.Equal(t, scope, label)
		return entries[len(entries)-1].ID, ctx.Err()
	}
	selectID := func(data string) string {
		id, err := selectDesktopAccount(t.Context(), scope, data, path, pick)
		require.NoError(t, err)
		return id
	}
	require.Equal(t, "aaa", selectID(single))
	require.Zero(t, calls)
	require.Equal(t, "bbb", selectID(raw))
	require.NoFileExists(t, path)
	require.NoError(t, rememberDesktopAccount(path, "bbb"))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "bbb", string(data))
	require.Equal(t, "bbb", selectID(raw))
	require.Equal(t, 1, calls)
	require.Equal(t, "aaa", selectID(single))
	require.Equal(t, 2, calls)
	other, err := accountPath(root, "store/work")
	require.NoError(t, err)
	require.NotEqual(t, path, other)
	other, err = accountPath(t.TempDir(), scope)
	require.NoError(t, err)
	require.NotEqual(t, path, other)
	require.NoError(t, forgetDesktopAccount(root, scope))
	require.NoFileExists(t, path)
	require.NoError(t, forgetDesktopAccount(root, scope))
	for _, bad := range []string{"[]", "invalid", "[{}]", `[{"account_uuid":"x","url":"bad\nurl"}]`} {
		_, err := selectDesktopAccount(t.Context(), scope, bad, path, pick)
		require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
	}
}
