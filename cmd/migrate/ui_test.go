package migrate

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestGuidedFileAccessibleOutput(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().Bool("accessible", true, "")
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	GuidedNotice(cmd, GuidedWarning, "Review `%s`", "destination")
	GuidedFile(cmd, "stacks/deploy/dev.yaml", "name: dev\n")
	require.Empty(t, stdout.String())
	require.Contains(t, stderr.String(), "Review destination\n")
	require.Contains(t, stderr.String(), "stacks/deploy/dev.yaml\nname: dev\n")
	require.NotContains(t, stderr.String(), "```")
}

func TestFilePreviewKeepsMarkdownLiteral(t *testing.T) {
	content := "{\"example\":\"````json\"}\n"
	view := filePreviewMarkdown("backend.tf.json", content)
	require.Contains(t, view, "`````json\n"+content+"`````\n")
}

func TestMigrationConfirmationAlignsButtonsLeft(t *testing.T) {
	field := huh.NewConfirm().
		Title("Replace the generated stack and backend files after verifying the new state?").
		Affirmative("Continue").Negative("Stop")
	buttonColumn := func() int {
		for _, line := range strings.Split(ansi.Strip(field.View()), "\n") {
			if index := strings.Index(line, "Continue"); index >= 0 {
				return index
			}
		}
		t.Fatal("confirmation did not render buttons")
		return -1
	}
	centered := buttonColumn()
	alignMigrationConfirm(field)
	require.Less(t, buttonColumn(), centered)
}

func TestGuidedFileTreeGroupsDirectories(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().Bool("accessible", true, "")
	var out bytes.Buffer
	cmd.SetErr(&out)
	GuidedFileTree(cmd, []string{
		"modules/vpc/subnets/main.tf",
		"main.tf",
		"modules/vpc/main.tf",
		"cloud.tf",
	})
	require.Equal(t, "Files to copy\n├── cloud.tf\n├── main.tf\n└── modules\n    └── vpc\n        ├── main.tf\n        └── subnets\n            └── main.tf\n", out.String())
}

func TestFileTreeUsesSeparateHeadingBranchAndFileColors(t *testing.T) {
	renderer := lipgloss.NewRenderer(io.Discard)
	renderer.SetColorProfile(termenv.TrueColor)
	styles := fileTreeStyles{
		heading: renderer.NewStyle().Background(lipgloss.Color("#112233")),
		branch:  renderer.NewStyle().Foreground(lipgloss.Color("#334455")),
		dir:     renderer.NewStyle().Foreground(lipgloss.Color("#556677")),
		file:    renderer.NewStyle().Foreground(lipgloss.Color("#778899")),
	}
	rendered := renderFileTree([]string{"modules/main.tf"}, &styles)
	require.Equal(t, "Files to copy\n└── modules\n    └── main.tf", ansi.Strip(rendered))
	require.Contains(t, rendered, styles.heading.Render("Files to copy"))
	require.Contains(t, rendered, styles.dir.Render("modules"))
	require.Contains(t, rendered, styles.file.Render("main.tf"))
	require.Contains(t, rendered, "\x1b[38;2;51;68;85m")
}
