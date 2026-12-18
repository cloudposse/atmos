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
