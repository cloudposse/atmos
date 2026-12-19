package migrate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/lipgloss/tree"
	"github.com/muesli/termenv"
	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/internal/tui/templates/term"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

const (
	GuidedInfo    = "info"
	GuidedWarning = "warning"
	GuidedSuccess = "success"
)

// GuidedNotice writes a status message to the command's UI stream.
func GuidedNotice(cmd *cobra.Command, level, format string, args ...any) {
	if !styledGuidedOutput(cmd) {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), fmt.Sprintf(strings.ReplaceAll(format, "`", ""), args...))
		return
	}
	message := fmt.Sprintf(format, args...)
	out := ui.New(cmd.ErrOrStderr())
	switch level {
	case GuidedWarning:
		out.Warning(message)
	case GuidedSuccess:
		out.Success(message)
	default:
		out.Info(message)
	}
}

// GuidedFile previews generated configuration on the UI stream.
func GuidedFile(cmd *cobra.Command, name, content string) {
	if !styledGuidedOutput(cmd) {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "\n%s\n%s\n", name, content)
		return
	}
	ui.New(cmd.ErrOrStderr()).Markdown(filePreviewMarkdown(name, content))
}

// GuidedFileTree previews planned copies using the shared CLI tree renderer.
func GuidedFileTree(cmd *cobra.Command, files []string) {
	if len(files) == 0 {
		return
	}
	var styles fileTreeStyles
	if styledGuidedOutput(cmd) && ui.GetColorProfile() != termenv.Ascii {
		active := theme.GetCurrentStyles()
		scheme := theme.GetCurrentColorScheme()
		styles = fileTreeStyles{
			heading: active.Title.Foreground(lipgloss.Color(scheme.TextPrimary)).
				Background(lipgloss.Color(scheme.Primary)).Padding(0, 1),
			branch: active.Muted,
			dir:    active.Body,
			file:   active.Info,
		}
	}
	_, _ = fmt.Fprintln(cmd.ErrOrStderr(), renderFileTree(files, &styles))
}

type fileTreeStyles struct {
	heading lipgloss.Style
	branch  lipgloss.Style
	dir     lipgloss.Style
	file    lipgloss.Style
}

func renderFileTree(files []string, styles *fileTreeStyles) string {
	branch := styles.branch.PaddingRight(1)
	root := tree.Root(styles.heading.Render("Files to copy")).EnumeratorStyle(branch)
	nodes := map[string]*tree.Tree{"": root}
	for _, path := range slices.Sorted(slices.Values(files)) {
		parentPath := ""
		parts := strings.Split(path, "/")
		for i, part := range parts {
			childPath := parentPath + "/" + part
			if _, exists := nodes[childPath]; !exists {
				style := styles.dir
				if i == len(parts)-1 {
					style = styles.file
				}
				child := tree.Root(style.Render(part)).EnumeratorStyle(branch)
				nodes[parentPath].Child(child)
				nodes[childPath] = child
			}
			parentPath = childPath
		}
	}
	return root.String()
}

func styledGuidedOutput(cmd *cobra.Command) bool {
	accessible, _ := cmd.Flags().GetBool("accessible")
	return !accessible && term.IsTTYSupportForStderr()
}

func filePreviewMarkdown(name, content string) string {
	fence := "```"
	for strings.Contains(content, fence) {
		fence += "`"
	}
	language := "yaml"
	if strings.HasSuffix(name, ".json") {
		language = "json"
	}
	return fmt.Sprintf("**%s**\n\n%s%s\n%s\n%s\n", name, fence, language, strings.TrimSuffix(content, "\n"), fence)
}
