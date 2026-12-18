package commandtree

import (
	"context"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/cmd/internal"
	atmosTools "github.com/cloudposse/atmos/pkg/ai/tools/atmos"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/flags/compat"
	"github.com/cloudposse/atmos/pkg/schema"
)

// fakeProvider registers a small command tree for the test binary.
type fakeProvider struct{ cmd *cobra.Command }

func (p *fakeProvider) GetCommand() *cobra.Command                                 { return p.cmd }
func (p *fakeProvider) GetName() string                                            { return p.cmd.Name() }
func (p *fakeProvider) GetGroup() string                                           { return "Test Group" }
func (p *fakeProvider) GetFlagsBuilder() flags.Builder                             { return nil }
func (p *fakeProvider) GetPositionalArgsBuilder() *flags.PositionalArgsBuilder     { return nil }
func (p *fakeProvider) GetCompatibilityFlags() map[string]compat.CompatibilityFlag { return nil }
func (p *fakeProvider) GetAliases() []internal.CommandAlias                        { return nil }
func (p *fakeProvider) IsExperimental() bool                                       { return false }

func TestInstallProvidesRegisteredCommands(t *testing.T) {
	// Start from an empty registry and leave one behind, so repeated runs (-count=2) do not
	// fail with a duplicate registration of the fake provider.
	internal.Reset()
	t.Cleanup(internal.Reset)

	root := &cobra.Command{Use: "commandtree-fake", Short: "Fake root"}
	root.AddCommand(&cobra.Command{Use: "child", Short: "Fake child"})
	require.NoError(t, internal.TryRegister(&fakeProvider{cmd: root}))

	nodes := Nodes()
	var found *atmosTools.CommandNode
	for _, node := range nodes {
		if node.Name == "commandtree-fake" {
			found = node
		}
	}
	require.NotNil(t, found, "the registered command is in the tree")
	assert.Equal(t, "Test Group", found.Group)
	require.Len(t, found.Subcommands, 1)
	assert.Equal(t, "child", found.Subcommands[0].Name)

	atmosTools.SetCommandTreeProvider(nil)
	t.Cleanup(func() { atmosTools.SetCommandTreeProvider(nil) })
	Install()

	tool := atmosTools.NewListCommandsTool(&schema.AtmosConfiguration{})
	result, err := tool.Execute(context.Background(), map[string]interface{}{})
	require.NoError(t, err)
	assert.Contains(t, result.Output, "commandtree-fake")
}
