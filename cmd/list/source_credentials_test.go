package list

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/list/column"
	"github.com/cloudposse/atmos/pkg/list/format"
	"github.com/cloudposse/atmos/pkg/list/renderer"
)

func TestInventoryHidesCredentials(t *testing.T) {
	uri := "git::https://synthetic:fake-password@example.org/repo?token=fake-query#fake-fragment"
	row := extractSourceEntry("dev", "ansible", "demo", map[string]any{"source": map[string]any{"uri": uri, "version": "v1"}})
	require.NotNil(t, row)
	selector, err := column.NewSelector(getSourcesListColumnsForContext(false, false), column.BuildColumnFuncMap())
	require.NoError(t, err)
	for _, f := range []format.Format{format.FormatJSON, format.FormatYAML, format.FormatTable, format.FormatCSV} {
		output, err := renderer.New(nil, selector, buildSourcesSorters(true), f, "").RenderToString([]map[string]any{row})
		require.NoError(t, err)
		require.NotContains(t, output, "fake-password", "inventory exposed synthetic credentials")
		require.NotContains(t, output, "fake-query")
		require.NotContains(t, output, "fake-fragment")
		require.Contains(t, output, "example.org")
	}
	require.Equal(t, "git::https://example.org/repo", row[keyURI])
	require.Equal(t, "v1", row[keyVersion])
	require.Equal(t, "./library", inventoryURI("./library"))
	require.NotContains(t, inventoryURI("https://example.org/path?sig=fake-query"), "fake-query")
	require.NotContains(t, inventoryURI("https://user:fake-password/extra@example.org/repo"), "fake-password")
}

func TestInventorySCPAddress(t *testing.T) {
	require.Equal(t, "example.org:org/repo.git", inventoryURI("git@example.org:org/repo.git"), "lost SCP identity")
	require.Equal(t, "example.org:org/repo.git?ref=v1", inventoryURI("user@example.org:org/repo.git?token=fake&ref=v1"))
	require.NotContains(t, inventoryURI("user:fake@example.org:repo"), "fake")
}

func TestInventorySafeRevision(t *testing.T) {
	require.Equal(t, "git::https://example.org/repo?ref=feature%2Fone", inventoryURI("git::https://user:fake@example.org/repo?ref=feature%2Fone&token=synthetic&other=hidden#fragment"), "lost source revision")
	for _, query := range []string{"ref=v1&ref=hidden", "ref=bad%26token%3Dhidden", "ref=%0Ahidden", "token=hidden", "ref=bad%zz"} {
		require.Equal(t, "https://example.org/repo", inventoryURI("https://example.org/repo?"+query))
	}
}

func TestInventoryGetterSCP(t *testing.T) {
	require.Equal(t, "git::github.com:org/repo.git?ref=v1", inventoryURI("git::git@github.com:org/repo.git?ref=v1&token=hidden"), "getter lost SCP address")
	require.NotContains(t, inventoryURI("git::user:secret@github.com:org/repo.git?ref=v1"), "secret")
}
