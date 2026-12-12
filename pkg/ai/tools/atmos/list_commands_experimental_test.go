package atmos

import (
	"context"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestListCommandsMarksExperimentalCommands(t *testing.T) {
	sub := &cobra.Command{Use: "list", Short: "List things"}
	family := &cobra.Command{Use: "preview", Short: "Preview feature", Annotations: map[string]string{"experimental": "true"}}
	family.AddCommand(sub)
	stable := &cobra.Command{Use: "stable", Short: "Stable command"}

	familyNode := NewCommandNodeFromCobra(family, "")
	require.Len(t, familyNode.Subcommands, 1)
	assert.True(t, familyNode.Experimental)
	assert.True(t, familyNode.Subcommands[0].Experimental, "subcommands inherit experimental status")
	assert.False(t, NewCommandNodeFromCobra(stable, "").Experimental)

	setTestCommandTree(t, []*CommandNode{familyNode, NewCommandNodeFromCobra(stable, "")})
	result, err := NewListCommandsTool(&schema.AtmosConfiguration{}).Execute(context.Background(), map[string]interface{}{})
	require.NoError(t, err)

	commands, ok := result.Data["commands"].([]map[string]interface{})
	require.True(t, ok)
	byPath := map[string]map[string]interface{}{}
	for _, c := range commands {
		byPath[c["path"].(string)] = c
	}
	assert.Equal(t, true, byPath["preview"]["experimental"])
	assert.Equal(t, true, byPath["preview list"]["experimental"])
	assert.Equal(t, false, byPath["stable"]["experimental"])
	assert.Contains(t, result.Output, "[EXPERIMENTAL] Preview feature")
	assert.NotContains(t, result.Output, "[EXPERIMENTAL] Stable command")
}
