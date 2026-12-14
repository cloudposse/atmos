package markdown

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/ansi"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terminal"
)

const defaultWidth = 80

// trimTrailingSpaces removes trailing spaces and tabs from each line while preserving blank lines.
// IMPORTANT: This function ONLY removes whitespace at the END of lines (before the \n).
// It NEVER removes newlines themselves. Newlines must always be preserved.
// Only trailing spaces and tabs (horizontal whitespace) are removed.
//
// Line breaks and spacing should be controlled by:
//   - Markdown content itself (blank lines between paragraphs, etc.)
//   - Markdown stylesheets (renderer configuration)
//   - NOT by post-processing that removes newlines
func trimTrailingSpaces(s string) string {
	lines := strings.Split(s, newline)
	for i, line := range lines {
		// Only trim trailing spaces and tabs, NOT newlines.
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.Join(lines, newline)
}

// Renderer is a markdown renderer using Glamour.
type Renderer struct {
	renderer     *glamour.TermRenderer
	width        uint
	profile      termenv.Profile
	atmosConfig  *schema.AtmosConfiguration
	terminal     terminal.Terminal
	shouldRender func(terminal.Stream) bool
}

// NewRenderer creates a new Markdown renderer with the given options.
func NewRenderer(atmosConfig schema.AtmosConfiguration, opts ...Option) (*Renderer, error) {
	// Use lipgloss.DefaultRenderer().ColorProfile() instead of termenv.ColorProfile()
	// to respect atmos's terminal detection (handles Terminal.app 256-color limitation).
	r := &Renderer{
		width:       defaultWidth,                              // default width
		profile:     lipgloss.DefaultRenderer().ColorProfile(), // use atmos-configured profile
		terminal:    terminal.New(),
		atmosConfig: &atmosConfig,
	}

	// Apply options
	for _, opt := range opts {
		opt(r)
	}

	if atmosConfig.Settings.Terminal.NoColor {
		renderer, err := newASCIIRenderer(r.width)
		if err != nil {
			return nil, err
		}

		r.renderer = renderer
		return r, nil
	}

	// Get default style
	style, err := GetDefaultStyle(atmosConfig)
	if err != nil {
		return nil, err
	}

	// Initialize glamour renderer
	renderer, err := glamour.NewTermRenderer(
		glamour.WithWordWrap(int(r.width)),
		glamour.WithStylesFromJSONBytes(style),
		glamour.WithColorProfile(r.profile),
		glamour.WithEmoji(),
	)
	if err != nil {
		return nil, err
	}

	r.renderer = renderer
	return r, nil
}

// NewHelpRenderer creates a new Markdown renderer specifically for command help text.
// This uses the Cloud Posse color scheme (grayscale + purple) with transparent backgrounds.
func NewHelpRenderer(atmosConfig *schema.AtmosConfiguration, opts ...Option) (*Renderer, error) {
	defer perf.Track(atmosConfig, "markdown.NewHelpRenderer")()

	// Use lipgloss.DefaultRenderer().ColorProfile() instead of termenv.ColorProfile()
	// to respect atmos's terminal detection (handles Terminal.app 256-color limitation).
	r := &Renderer{
		width:       defaultWidth,                              // default width
		profile:     lipgloss.DefaultRenderer().ColorProfile(), // use atmos-configured profile
		terminal:    terminal.New(),
		atmosConfig: atmosConfig,
	}

	// Apply options
	for _, opt := range opts {
		opt(r)
	}

	// Convert width safely from uint to int.
	width := r.width
	maxInt := ^uint(0) >> 1
	if width > maxInt {
		width = maxInt
	}
	wordWrap := int(width) // #nosec G115 -- width is validated above

	if atmosConfig.Settings.Terminal.NoColor {
		renderer, err := newASCIIRenderer(width)
		if err != nil {
			return nil, err
		}

		r.renderer = renderer
		return r, nil
	}

	// Get help-specific style.
	style, err := GetHelpStyle()
	if err != nil {
		return nil, err
	}

	// Initialize glamour renderer with help style.
	// Note: Do NOT use WithAutoStyle() as it overrides our custom styles.
	renderer, err := glamour.NewTermRenderer(
		glamour.WithWordWrap(wordWrap),
		glamour.WithStylesFromJSONBytes(style),
		glamour.WithColorProfile(r.profile),
		glamour.WithEmoji(),
	)
	if err != nil {
		return nil, err
	}

	r.renderer = renderer
	return r, nil
}

func (r *Renderer) RenderWithoutWordWrap(content string) (string, error) {
	// Render without line wrapping
	var out *glamour.TermRenderer
	var err error
	if r.atmosConfig.Settings.Terminal.NoColor {
		out, err = newASCIIRenderer(0)
		if err != nil {
			return "", err
		}
	} else {
		// Get default style
		style, err := GetDefaultStyle(*r.atmosConfig)
		if err != nil {
			return "", err
		}
		out, err = glamour.NewTermRenderer(
			glamour.WithWordWrap(0),
			glamour.WithStylesFromJSONBytes(style),
			glamour.WithColorProfile(r.profile),
			glamour.WithEmoji(),
		)
		if err != nil {
			return "", err
		}
	}
	result := ""
	if r.shouldRenderStyled(terminal.Stdout) {
		result, err = out.Render(StripFrontmatter(content))
	} else {
		// Fallback to ASCII rendering for non-TTY stdout
		result, err = r.RenderAsciiWithoutWordWrap(content)
	}
	if err == nil {
		// Glamour adds leading/trailing newlines; trim them to prevent flag descriptions
		// from appearing on a new line instead of inline or having trailing blank lines.
		result = strings.Trim(result, "\n")
		result = trimTrailingSpaces(result)
	}
	return result, err
}

// Render renders markdown content to ANSI styled text.
func (r *Renderer) Render(content string) (string, error) {
	var rendered string
	var err error
	if r.shouldRenderStyled(terminal.Stdout) {
		rendered, err = r.renderer.Render(StripFrontmatter(content))
	} else {
		// Fallback to ASCII rendering for non-TTY stdout.
		rendered, err = r.RenderAscii(content)
	}
	if err != nil {
		return "", err
	}
	// Post-process the rendered output to handle trailing newlines and command styling.
	lines := strings.Split(rendered, newline)
	var result []string

	// Create a purple style for command examples.
	purpleStyle := termenv.Style{}.Foreground(r.profile.Color(Purple)).Bold()

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "$") && r.shouldRenderStyled(terminal.Stdout) {
			// Add custom styling for command examples.
			styled := purpleStyle.Styled(line)
			result = append(result, " "+styled)
		} else {
			// Keep all lines including blank lines for proper markdown paragraph spacing.
			// But remove trailing whitespace that glamour adds for padding.
			result = append(result, strings.TrimRight(line, " \t"))
		}
	}

	// Remove only trailing blank lines.
	for len(result) > 0 && strings.TrimSpace(result[len(result)-1]) == "" {
		result = result[:len(result)-1]
	}

	// Join lines and trim trailing spaces from each line.
	output := strings.Join(result, newline)
	return trimTrailingSpaces(output), nil
}

// newASCIIRenderer uses an independent style so renderer creation order cannot affect output.
func newASCIIRenderer(width uint) (*glamour.TermRenderer, error) {
	style, err := GetASCIIStyle()
	if err != nil {
		return nil, err
	}
	return newUnstyledRenderer(width, style)
}

func newUnstyledRenderer(width uint, style []byte) (*glamour.TermRenderer, error) {
	maxInt := ^uint(0) >> 1
	if width > maxInt {
		width = maxInt
	}
	renderer, err := glamour.NewTermRenderer(
		glamour.WithStylesFromJSONBytes(style),
		glamour.WithWordWrap(int(width)), // #nosec G115 -- width is bounded above.
		glamour.WithColorProfile(termenv.Ascii),
		glamour.WithEmoji(),
	)
	if err == nil {
		ApplyStrictLinkify(renderer)
	}
	return renderer, err
}

func (r *Renderer) RenderAsciiWithoutWordWrap(content string) (string, error) {
	content = StripFrontmatter(content)
	renderer, err := newASCIIRenderer(0)
	if err != nil {
		return "", err
	}
	result, err := renderer.Render(content)
	if err == nil {
		// Glamour adds leading/trailing newlines; trim them to prevent flag descriptions
		// from appearing on a new line instead of inline or having trailing blank lines.
		result = strings.Trim(result, "\n")
		result = trimTrailingSpaces(result)
	}
	return result, err
}

func (r *Renderer) RenderAscii(content string) (string, error) {
	content = StripFrontmatter(content)
	renderer, err := newASCIIRenderer(r.width)
	if err != nil {
		return "", err
	}
	result, err := renderer.Render(content)
	if err == nil {
		// Glamour adds leading/trailing newlines; trim them to prevent flag descriptions
		// from appearing on a new line instead of inline or having trailing blank lines.
		result = strings.Trim(result, "\n")
		result = trimTrailingSpaces(result)
	}
	return result, err
}

// RenderReadable renders Markdown as plain text for non-styled output such as piped
// stderr and CI logs. Unlike RenderAscii it never leaves dangling emphasis markers,
// so author-supplied Markdown (for example policy denial reasons) stays readable
// when styling is unavailable. Inline code renders as its plain text.
func (r *Renderer) RenderReadable(content string) (string, error) {
	defer perf.Track(nil, "markdown.Renderer.RenderReadable")()

	style, err := GetASCIIReadableStyle()
	if err != nil {
		return "", err
	}
	renderer, err := newUnstyledRenderer(r.width, style)
	if err != nil {
		return "", err
	}
	result, err := renderer.Render(StripFrontmatter(content))
	if err != nil {
		return "", err
	}
	// Glamour adds leading/trailing newlines; trim them like RenderAscii does.
	return trimTrailingSpaces(strings.Trim(result, newline)), nil
}

// RenderWorkflow renders workflow documentation with specific styling.
func (r *Renderer) RenderWorkflow(content string) (string, error) {
	// Add workflow header
	content = "# Workflow\n\n" + content
	return r.Render(content)
}

// RenderError renders an error message with specific styling.
func (r *Renderer) RenderError(title, details, suggestion string) (string, error) {
	var content string

	if title != "" {
		content += fmt.Sprintf("\n# %s\n", title)
	}

	if details != "" {
		content += fmt.Sprintf("%s", details)
	}

	if suggestion != "" {
		if strings.HasPrefix(suggestion, "https://") || strings.HasPrefix(suggestion, "http://") {
			content += fmt.Sprintf("\n\nFor more information, refer to the [docs](%s)", suggestion)
		} else {
			content += suggestion
		}
	}
	return r.RenderErrorf(content)
}

// RenderErrorf renders an error message with specific styling.
func (r *Renderer) RenderErrorf(content string, args ...interface{}) (string, error) {
	var result string
	var err error
	if r.shouldRenderStyled(terminal.Stderr) {
		result, err = r.renderStyledError(content)
	} else {
		// Fallback to ASCII rendering for non-TTY stderr
		result, err = r.RenderAscii(content)
	}
	// Note: trimTrailingSpaces already applied in Render() and RenderAscii()
	return result, err
}

// renderStyledError aligns error paragraphs with the title's left border while
// preserving the normal Markdown stylesheet and each section's inner padding.
func (r *Renderer) renderStyledError(content string) (string, error) {
	styleBytes, err := GetDefaultStyle(*r.atmosConfig)
	if err != nil {
		return "", err
	}
	var style ansi.StyleConfig
	if err := json.Unmarshal(styleBytes, &style); err != nil {
		return "", err
	}
	style.Paragraph.Margin = uintPtr(0)
	renderer, err := glamour.NewTermRenderer(
		glamour.WithWordWrap(int(r.width)),
		glamour.WithStyles(style),
		glamour.WithColorProfile(r.profile),
		glamour.WithEmoji(),
	)
	if err != nil {
		return "", err
	}
	// Keep Render's terminal detection and post-processing without changing
	// the renderer subsequently used for help, documentation, or other output.
	ApplyStrictLinkify(renderer)
	errorRenderer := *r
	errorRenderer.renderer = renderer
	return errorRenderer.Render(content)
}

// RenderSuccess renders a success message with specific styling.
func (r *Renderer) RenderSuccess(title, details string) (string, error) {
	content := fmt.Sprintf("# %s\n\n", title)

	if details != "" {
		content += fmt.Sprintf("## Details\n%s\n\n", details)
	}

	return r.Render(content)
}

// shouldRenderStyled returns true when the shared Atmos terminal layer enables
// styled output. This keeps markdown rendering aligned
// with --force-tty, ATMOS_FORCE_TTY, --force-color, ATMOS_FORCE_COLOR,
// CLICOLOR_FORCE, NO_COLOR, CI, and terminal settings.
func (r *Renderer) shouldRenderStyled(stream terminal.Stream) bool {
	if r.shouldRender != nil {
		return r.shouldRender(stream)
	}
	if r.terminal == nil {
		r.terminal = terminal.New()
	}
	return r.terminal.ColorProfile() != terminal.ColorNone
}

// Option is a function that configures the renderer.
type Option func(*Renderer)

// WithWidth sets the word wrap width for the renderer.
func WithWidth(width uint) Option {
	return func(r *Renderer) {
		r.width = width
	}
}

// WithTerminal sets the terminal capability provider used for stream detection.
func WithTerminal(term terminal.Terminal) Option {
	return func(r *Renderer) {
		r.terminal = term
	}
}

func NewTerminalMarkdownRenderer(atmosConfig schema.AtmosConfiguration) (*Renderer, error) {
	// Prefer the modern settings.terminal.max_width; settings.docs.max_width is
	// deprecated but still honored as a fallback. Zero means unlimited (the
	// detected terminal width is used as-is).
	maxWidth := atmosConfig.Settings.Terminal.MaxWidth
	if maxWidth == 0 {
		maxWidth = atmosConfig.Settings.Docs.MaxWidth //nolint:staticcheck // Deliberate fallback for the deprecated field so old configs keep working.
	}
	term := terminal.New()
	screenWidth := uint(defaultWidth)
	if width := term.Width(terminal.Stdout); width > 0 {
		screenWidth = uint(width)
	}
	if maxWidth > 0 {
		screenWidth = uint(maxWidth)
		if width := term.Width(terminal.Stdout); width > 0 {
			screenWidth = uint(min(maxWidth, width))
		}
	}
	return NewRenderer(
		atmosConfig,
		WithTerminal(term),
		WithWidth(screenWidth),
	)
}
