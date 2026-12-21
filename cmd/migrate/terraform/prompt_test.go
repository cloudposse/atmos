package terraform

import (
	"bytes"
	"strings"
	"testing"

	"github.com/cloudposse/atmos/cmd/migrate"
	core "github.com/cloudposse/atmos/pkg/migration"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
)

func TestMigrationAccessibleMissingSettings(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.Flags().Bool("accessible", true, "")
	var out bytes.Buffer
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader("us-east-1\n"))
	o := migrationFlags{interactive: true, dest: migration.Destination{Backend: "s3", Bucket: "explicit"}}
	require.NoError(t, o.fill(cmd, &migration.Destination{ExpectedAccount: "000000000000"}))
	require.Equal(t, "us-east-1", o.dest.Region)
	require.Contains(t, out.String(), "AWS region")
	require.NotContains(t, out.String(), "S3 bucket")
	require.NotContains(t, out.String(), "AWS account")
}

func TestMigrationReviewEscaping(t *testing.T) {
	o := migrationFlags{inputs: "a'b $(false)"}
	o.filter.Parallel = 1
	command := o.reviewCommand([]string{"ws-a"})
	require.Contains(t, command, "--inputs='a'\\''b $(false)'")
	require.Contains(t, command, "--retry-unit='ws-a'")
	require.NotContains(t, command, "--approve")
	require.NotContains(t, command, "--lock-source")
}

func TestMigrationNativeSelectAllWithinParent(t *testing.T) {
	inv := &migration.Inventory{Report: protocol.Report{Units: []protocol.Unit{
		{Kind: "stack-deployments", ID: "a", Parent: "selected"},
		{Kind: "stack-deployments", ID: "b", Parent: "other"},
		{Kind: "stack-deployments", ID: "c", Parent: "selected"},
		{Kind: "workspaces", ID: "d", Parent: "selected"},
	}}}
	options := migrate.Options((*core.Inventory)(inv), "stack-deployments", []string{"selected"})
	var ids []string
	field := huh.NewMultiSelect[string]().Filterable(true).Options(options...).Value(&ids)
	huh.NewForm(huh.NewGroup(field))
	field.Focus()
	field.Update(tea.KeyMsg{Type: tea.KeyCtrlA})
	field.Update(tea.KeyMsg{Type: tea.KeyEnter})
	require.Equal(t, []string{"a", "c"}, ids)
}

func TestReviewSliceRoundTrip(t *testing.T) {
	values := []string{"[a,b]*", `tag"quoted`, "a'b", " leading", "", "line\nbreak"}
	o := migrationFlags{}
	o.filter.Include = values
	command := o.reviewCommand(nil)
	require.Contains(t, command, `--include='"[a,b]*"'`)
	require.Contains(t, command, `--include='a'\''b'`)
	var parsed []string
	flags := pflag.NewFlagSet("review", pflag.ContinueOnError)
	flags.StringSliceVar(&parsed, "include", nil, "")
	for _, value := range values {
		require.NoError(t, flags.Set("include", reviewSliceValue(value)))
	}
	require.Equal(t, values, parsed)
}
