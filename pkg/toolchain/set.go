package toolchain

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/github"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

const (
	// VersionListUIReservedHeight is the number of lines reserved for title, borders, and status bar.
	versionListUIReservedHeight = 6

	// FocusList indicates the list pane has focus in the version selector UI.
	focusList = "list"

	// FocusViewport indicates the viewport pane has focus in the version selector UI.
	focusViewport = "viewport"

	// DefaultHTTPTimeout is the timeout for HTTP requests to prevent hangs.
	defaultHTTPTimeout = 30 * time.Second
)

type versionItem struct {
	version      string
	title        string
	desc         string
	releaseNotes string
}

func (i versionItem) Title() string {
	defer perf.Track(nil, "toolchain.versionItem.Title")()

	return i.version
}

func (i versionItem) Description() string {
	defer perf.Track(nil, "toolchain.versionItem.Description")()

	return i.title
}

func (i versionItem) FilterValue() string {
	defer perf.Track(nil, "toolchain.versionItem.FilterValue")()

	return i.version
}

type versionListModel struct {
	list             list.Model
	viewport         viewport.Model
	selected         string
	err              error
	owner            string
	repo             string
	items            []versionItem
	title            string
	currentItemIndex int    // Track the currently displayed item to avoid unnecessary updates
	focused          string // Track which pane has focus: "list" or "viewport"
	scrollSpeed      int    // Scroll speed multiplier (1 = normal, 2 = fast, 3 = very fast, etc.)
}

func (m *versionListModel) Init() tea.Cmd {
	defer perf.Track(nil, "toolchain.versionListModel.Init")()

	return nil
}

func (m *versionListModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer perf.Track(nil, "toolchain.versionListModel.Update")()

	switch msg := msg.(type) {
	case tea.KeyMsg:
		if model, cmd, handled := m.handleKeyMsg(msg); handled {
			return model, cmd
		}
	case tea.WindowSizeMsg:
		m.handleWindowSizeMsg(msg)
	}

	cmd := m.updateListComponent(msg)
	m.updateViewportContent()
	vpCmd := m.updateViewportComponent(msg)

	return m, tea.Batch(cmd, vpCmd)
}

// handleKeyMsg handles keyboard input and returns (model, cmd, handled).
func (m *versionListModel) handleKeyMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch msg.String() {
	case "ctrl+c", "q":
		return m, tea.Quit, true
	case "tab":
		m.toggleFocus()
		return m, nil, true
	case "enter":
		if m.list.SelectedItem() != nil {
			selectedItem := m.list.SelectedItem().(versionItem)
			m.selected = selectedItem.version
			return m, tea.Quit, true
		}
	}
	return m, nil, false
}

// toggleFocus switches focus between list and viewport.
func (m *versionListModel) toggleFocus() {
	if m.focused == focusList {
		m.focused = focusViewport
	} else {
		m.focused = focusList
	}
}

// handleWindowSizeMsg handles window resize events.
func (m *versionListModel) handleWindowSizeMsg(msg tea.WindowSizeMsg) {
	leftWidth := msg.Width / 4
	rightWidth := msg.Width - leftWidth - 2
	contentHeight := msg.Height - versionListUIReservedHeight

	m.list.SetSize(leftWidth-2, contentHeight)
	m.viewport.Width = rightWidth - 2
	m.viewport.Height = contentHeight
	m.updateViewportContent()
}

// updateListComponent updates the list component based on focus.
func (m *versionListModel) updateListComponent(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	if m.focused == focusList {
		m.list, cmd = m.list.Update(msg)
	} else {
		m.list, cmd = m.list.Update(tea.WindowSizeMsg{})
	}
	return cmd
}

// updateViewportContent updates viewport content when selection changes.
func (m *versionListModel) updateViewportContent() {
	if m.list.SelectedItem() == nil {
		return
	}
	selectedItem := m.list.SelectedItem().(versionItem)
	currentIndex := m.list.Index()
	if currentIndex != m.currentItemIndex {
		renderedNotes := renderMarkdown(selectedItem.releaseNotes, m.viewport.Width)
		m.viewport.SetContent(renderedNotes)
		m.currentItemIndex = currentIndex
	}
}

// updateViewportComponent handles viewport scrolling and updates.
func (m *versionListModel) updateViewportComponent(msg tea.Msg) tea.Cmd {
	if m.focused != "viewport" {
		var vpCmd tea.Cmd
		m.viewport, vpCmd = m.viewport.Update(tea.WindowSizeMsg{})
		return vpCmd
	}

	if keyMsg, ok := msg.(tea.KeyMsg); ok {
		if m.handleViewportKeyMsg(keyMsg) {
			return nil
		}
	}

	var vpCmd tea.Cmd
	m.viewport, vpCmd = m.viewport.Update(msg)
	return vpCmd
}

// handleViewportKeyMsg handles keyboard input for viewport scrolling.
// Returns true if the key was handled.
func (m *versionListModel) handleViewportKeyMsg(msg tea.KeyMsg) bool {
	key := msg.String()

	if m.handleScrollKey(key) {
		return true
	}

	return m.handleJumpKey(key)
}

// handleScrollKey handles scroll-based navigation keys.
func (m *versionListModel) handleScrollKey(key string) bool {
	switch key {
	case "up", "k":
		m.scrollUp()
		return true
	case "down", "j":
		m.scrollDown()
		return true
	case "pgup":
		m.pageUp()
		return true
	case "pgdown":
		m.pageDown()
		return true
	default:
		return false
	}
}

// handleJumpKey handles jump-to-position navigation keys.
func (m *versionListModel) handleJumpKey(key string) bool {
	switch key {
	case "home", "g":
		m.viewport.GotoTop()
		return true
	case "end", "G":
		m.viewport.GotoBottom()
		return true
	default:
		return false
	}
}

// scrollUp scrolls up by the configured scroll speed.
func (m *versionListModel) scrollUp() {
	for i := 0; i < m.scrollSpeed; i++ {
		m.viewport.ScrollUp(1)
	}
}

// scrollDown scrolls down by the configured scroll speed.
func (m *versionListModel) scrollDown() {
	for i := 0; i < m.scrollSpeed; i++ {
		m.viewport.ScrollDown(1)
	}
}

// pageUp scrolls up by page, repeated by scroll speed.
func (m *versionListModel) pageUp() {
	for i := 0; i < m.scrollSpeed; i++ {
		m.viewport.PageUp()
	}
}

// pageDown scrolls down by page, repeated by scroll speed.
func (m *versionListModel) pageDown() {
	for i := 0; i < m.scrollSpeed; i++ {
		m.viewport.PageDown()
	}
}

// View renders the version selector and details pane with a border indicating keyboard focus.
func (m *versionListModel) View() string {
	defer perf.Track(nil, "toolchain.versionListModel.View")()

	if m.err != nil {
		return fmt.Sprintf("Error: %v\n", m.err)
	}

	// Create title
	titleStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Primary)).
		Bold(true).
		MarginBottom(1)
	title := titleStyle.Render(m.title)

	// Create split layout
	leftPane := m.list.View()
	rightPane := m.viewport.View()

	// Add border styling with focus indication - just change color, no thick borders
	var leftStyle, rightStyle lipgloss.Style
	if m.focused == focusList {
		leftStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(theme.GetCurrentColorScheme().Primary))
		rightStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted))
	} else {
		leftStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted))
		rightStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(theme.GetCurrentColorScheme().Primary))
	}

	leftPane = leftStyle.Render(leftPane)
	rightPane = rightStyle.Render(rightPane)

	// Combine panes with a separator
	content := lipgloss.JoinHorizontal(lipgloss.Left, leftPane, "  ", rightPane)

	// Add hint about tab navigation and scroll speed
	hintStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)).
		Italic(true).
		MarginTop(1)

	scrollSpeedHint := ""
	if m.scrollSpeed > 1 {
		scrollSpeedHint = fmt.Sprintf(" • Scroll speed: %dx", m.scrollSpeed)
	}

	hint := hintStyle.Render(fmt.Sprintf("Press Tab to switch between panes • Press Enter to select • Press q to quit%s", scrollSpeedHint))

	// Combine title, content, and hint
	return lipgloss.JoinVertical(lipgloss.Left, title, content, hint)
}

// SetToolVersion handles the core logic of setting a tool version.
// If version is empty, it will prompt the user interactively (for GitHub release type tools).
func SetToolVersion(toolName, version string, scrollSpeed int) error {
	defer perf.Track(nil, "toolchain.SetToolVersion")()

	if version == VersionSystem {
		return setDefaultToolVersion(toolName, version)
	}
	// Resolve the tool name to handle aliases.
	installer := NewInstaller()
	spec, err := resolveToolName(toolName, installer)
	if err != nil {
		return err
	}

	// If no version provided, fetch available versions and show interactive selection.
	if version == "" {
		// Validate tool supports interactive selection.
		if err := validateToolForInteractiveSelection(installer, spec.owner, spec.repo); err != nil {
			return err
		}

		// Fetch and validate available versions.
		items, err := fetchAndValidateVersions(spec.owner, spec.repo)
		if err != nil {
			return err
		}

		// Create and configure the interactive UI model.
		m := createVersionListModel(spec.owner, spec.repo, items, scrollSpeed)

		// Run the interactive selection and get the chosen version.
		version, err = runInteractiveSelection(m)
		if err != nil {
			return err
		}
	}

	// Reject SemVer range/constraint syntax (e.g. "^1.7.0") before it's ever written to
	// .tool-versions -- matches the validation already applied on the add/install paths.
	if err := ValidateVersionSpec(version); err != nil {
		return err
	}

	// Set the tool's default version. Always replace (not append) so `set`
	// matches its documented purpose and never produces a multi-version
	// .tool-versions line that leaves a stale version as the default.
	//
	// Write under toolName (the string the user passed), not spec.key (the
	// resolved owner/repo form) -- matching AddToolVersion's (add.go) pattern.
	// .tool-versions is keyed by whatever string is already on disk (often a
	// short alias like "jq"); writing the canonical form here would create a
	// second, disconnected entry instead of updating the existing one.
	return setDefaultToolVersion(toolName, version)
}

func setDefaultToolVersion(toolName, version string) error {
	filePath := GetToolVersionsFilePath()
	if err := AddToolToVersionsAsDefault(filePath, toolName, version); err != nil {
		return fmt.Errorf("failed to set version: %w", err)
	}

	ui.Successf("Set %s@%s in %s", toolName, version, filePath)
	return nil
}

// fetchGitHubVersions fetches available versions and titles from GitHub releases.
// Uses the toolchain endpoints (ATMOS_TOOLCHAIN_GITHUB_API_URL), not the repo endpoints:
// aqua-registry tool releases live on public github.com even for GHES users, by default.
func fetchGitHubVersions(owner, repo string) ([]versionItem, error) {
	apiURL := fmt.Sprintf("%s/repos/%s/%s/releases?per_page=100", github.ToolchainEndpoints().APIURL, owner, repo)

	resp, err := makeGitHubRequest(apiURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: GitHub API returned status %d", ErrHTTPRequest, resp.StatusCode)
	}

	releases, err := parseReleases(resp.Body)
	if err != nil {
		return nil, err
	}

	items := transformReleases(releases)
	if len(items) == 0 {
		return nil, fmt.Errorf("%w: no non-prerelease versions found for %s/%s", ErrNoVersionsFound, owner, repo)
	}

	return items, nil
}

// GitHub API request retry tuning: bounded, short backoff so a transient
// network/TLS hiccup (the kind CI runners occasionally hit) doesn't silently
// degrade `atmos toolchain info/list/set` to "no available versions" when a
// second attempt would have succeeded.
const (
	githubRequestRetryMaxAttempts  = 3
	githubRequestRetryInitialDelay = 300 * time.Millisecond
	githubRequestRetryMaxDelay     = 2 * time.Second
	// Exponential-backoff growth factor applied between attempts when no
	// rate-limit header supplies a precise wait.
	githubBackoffMultiplier = 2
)

// githubBackoffDelay computes the fixed exponential-backoff delay for the
// given 1-indexed attempt, used when a retryable response carries no
// rate-limit wait header.
func githubBackoffDelay(attempt int) time.Duration {
	multiplier := 1
	for i := 1; i < attempt; i++ {
		multiplier *= githubBackoffMultiplier
	}
	delay := githubRequestRetryInitialDelay * time.Duration(multiplier)
	if delay > githubRequestRetryMaxDelay {
		delay = githubRequestRetryMaxDelay
	}
	return delay
}

// makeGitHubRequest fetches apiURL, retrying transient failures up to
// githubRequestRetryMaxAttempts times. When a retryable response carries a
// Retry-After or X-RateLimit-Reset header, the next attempt waits exactly
// that long (not a generic fixed backoff) — sending a request before GitHub's
// own indicated wait would just exhaust the retry budget against the same
// rate limit. When that wait exceeds githubRequestRetryMaxDelay, this gives
// up immediately rather than blocking the caller's command for a cooldown
// that can run to tens of minutes; this fetch already degrades gracefully to
// "no available versions" on failure.
func makeGitHubRequest(apiURL string) (*http.Response, error) {
	// "github-token" is resolved without regard to host, so it is treated as scoped to
	// RepoEndpoints() (the user's own repository host). requestAllowsToken -- applied to the
	// initial request below and to every redirect hop via stripAuthOnUnapprovedRedirect -- is
	// the single gate deciding whether it is safe to attach: it checks the request's actual
	// destination against both RepoEndpoints' server host and its API host, so a token is still
	// sent when ATMOS_TOOLCHAIN_GITHUB_API_URL matches the approved repo API host even though
	// ATMOS_TOOLCHAIN_GITHUB_URL (the server URL) differs from it. A server-host-only prefilter
	// here would incorrectly withhold the token in that case; it is not the check that would
	// have caught a token being sent to the wrong host to begin with -- requestAllowsToken
	// already does that per-request.
	token := viper.GetString("github-token")
	client := &http.Client{
		Timeout:       defaultHTTPTimeout,
		CheckRedirect: stripAuthOnUnapprovedRedirect,
	}

	var lastErr error
	for attempt := 1; attempt <= githubRequestRetryMaxAttempts; attempt++ {
		req, err := http.NewRequest("GET", apiURL, nil)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errUtils.ErrFailedToCreateRequest, err)
		}
		// Only send the token when the request's actual destination (not just the
		// ToolchainEndpoints URL it was built from) is https and belongs to the host the
		// token is scoped to (RepoEndpoints -- see the comment above). ATMOS_TOOLCHAIN_GITHUB_API_URL
		// can resolve to a non-https scheme (resolveEndpointURL accepts it as a
		// fallback-safe default) or, independently, to a host that only coincidentally
		// matched RepoEndpoints at the check above; re-validating req.URL here (rather than
		// trusting apiURL) is what stripAuthOnUnapprovedRedirect also relies on for every
		// redirect hop.
		if token != "" && requestAllowsToken(req) {
			req.Header.Set("Authorization", "Bearer "+token)
		}

		r, err := client.Do(req) //nolint:gosec // Scheme+host come from the trusted ToolchainEndpoints resolver (env-configured, not request data); owner/repo only ever substitute into the path, so they cannot redirect the request to a different host.
		if err != nil {
			lastErr = fmt.Errorf("%w: failed to fetch releases from GitHub: %w", errUtils.ErrHTTPRequestFailed, err)
			if attempt == githubRequestRetryMaxAttempts {
				break
			}
			time.Sleep(githubBackoffDelay(attempt))
			continue
		}

		if !registry.IsRetryableGitHubStatus(r.StatusCode, r.Header) {
			return r, nil
		}

		wait, hasWait := registry.GitHubRetryAfter(r.Header)
		if hasWait && wait > githubRequestRetryMaxDelay {
			return r, nil
		}

		r.Body.Close()
		lastErr = fmt.Errorf("%w: GitHub API returned status %d", ErrHTTPRequest, r.StatusCode)
		if attempt == githubRequestRetryMaxAttempts {
			break
		}
		if !hasWait {
			wait = githubBackoffDelay(attempt)
		}
		time.Sleep(wait)
	}
	return nil, lastErr
}

// requestAllowsToken reports whether it is safe to attach the repo-scoped GitHub token
// (viper's "github-token", resolved without regard to host) to a request whose actual
// destination is req.URL: only when its scheme is https and its host matches RepoEndpoints'
// own server or API host -- the host the token is scoped to. Re-evaluated against req.URL
// (not the ToolchainEndpoints URL the request was originally built from) both for the initial
// request and, via stripAuthOnUnapprovedRedirect, every hop of an automatic redirect, since
// ATMOS_TOOLCHAIN_GITHUB_API_URL can point at a different host than ATMOS_TOOLCHAIN_GITHUB_URL,
// and net/http's default redirect policy otherwise keeps forwarding Authorization across a
// same-host scheme downgrade and does not consider host at all for the initial request.
func requestAllowsToken(req *http.Request) bool {
	if !strings.EqualFold(req.URL.Scheme, "https") {
		return false
	}
	repo := github.RepoEndpoints()
	return repo.IsHostForScheme(req.URL.Host, req.URL.Scheme) || repo.IsAPIHostForScheme(req.URL.Host, req.URL.Scheme)
}

// stripAuthOnUnapprovedRedirect removes the Authorization header from req (the request that
// will be sent for a redirect hop) unless requestAllowsToken(req) still holds for its new,
// possibly cross-host or scheme-downgraded, URL. Installed as makeGitHubRequest's
// http.Client.CheckRedirect: net/http's default redirect policy preserves Authorization across
// a same-host scheme downgrade (https to http) and never considers host at all for a same- or
// cross-scheme redirect to a different host, either of which would otherwise leak the token to
// an endpoint it was never scoped to.
func stripAuthOnUnapprovedRedirect(req *http.Request, _ []*http.Request) error {
	if !requestAllowsToken(req) {
		req.Header.Del("Authorization")
	}
	return nil
}

type release struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	Prerelease  bool   `json:"prerelease"`
	PublishedAt string `json:"published_at"`
}

func parseReleases(r io.Reader) ([]release, error) {
	var releases []release
	if err := json.NewDecoder(r).Decode(&releases); err != nil {
		return nil, fmt.Errorf("failed to parse releases JSON: %w", err)
	}
	return releases, nil
}

func transformReleases(releases []release) []versionItem {
	var items []versionItem
	for _, r := range releases {
		if r.Prerelease {
			continue
		}
		version := strings.TrimPrefix(r.TagName, versionPrefix)
		title := r.Name
		if title == "" {
			title = r.TagName
		}
		notes := formatReleaseNotes(r.Name, r.TagName, r.Body, r.PublishedAt)
		items = append(items, versionItem{
			version:      version,
			title:        title,
			desc:         fmt.Sprintf("Version %s", version),
			releaseNotes: notes,
		})
	}
	return items
}

// formatReleaseNotes formats the release notes for display.
func formatReleaseNotes(name, tagName, body, publishedAt string) string {
	var result strings.Builder

	// Title
	if name != "" && name != tagName {
		result.WriteString(fmt.Sprintf("# %s\n\n", name))
	} else {
		result.WriteString(fmt.Sprintf("# %s\n\n", tagName))
	}

	// Published date
	if publishedAt != "" {
		result.WriteString(fmt.Sprintf("**Published:** %s\n\n", publishedAt))
	}

	// Release notes body
	if body != "" {
		result.WriteString(body)
	} else {
		result.WriteString("No release notes available.")
	}

	return result.String()
}

// renderMarkdown renders markdown content using glamour.
func renderMarkdown(content string, width int) string {
	// Create a glamour renderer with dracula theme but override borders.
	// Use ui.GetColorProfile() instead of termenv.ColorProfile() to respect
	// atmos's terminal detection (handles Terminal.app 256-color limitation).
	r, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle("dracula"), // Use dracula theme for better contrast
		glamour.WithWordWrap(width),          // Use the actual column width for word wrap
		glamour.WithColorProfile(ui.GetColorProfile()),
		glamour.WithEmoji(),
	)
	if err != nil {
		// If glamour fails, return the raw content
		return content
	}
	defer r.Close()

	output, err := r.Render(content)
	if err != nil {
		// If rendering fails, return the raw content
		return content
	}

	// Remove any border characters from the rendered output
	// This removes box-drawing characters that might create borders
	output = strings.ReplaceAll(output, "┌", "")
	output = strings.ReplaceAll(output, "┐", "")
	output = strings.ReplaceAll(output, "└", "")
	output = strings.ReplaceAll(output, "┘", "")
	output = strings.ReplaceAll(output, "─", "")
	output = strings.ReplaceAll(output, "│", "")
	output = strings.ReplaceAll(output, "├", "")
	output = strings.ReplaceAll(output, "┤", "")
	output = strings.ReplaceAll(output, "┬", "")
	output = strings.ReplaceAll(output, "┴", "")

	return output
}

// Custom list delegate to show "releases" instead of "items".
type customDelegate struct {
	list.DefaultDelegate
}

// ModelI is the minimal list model interface used by customDelegate.
type ModelI interface {
	Items() []list.Item
}

func (d *customDelegate) RenderFooter(w int, m ModelI) string {
	defer perf.Track(nil, "toolchain.customDelegate.RenderFooter")()

	return fmt.Sprintf(" %d releases", len(m.Items()))
}

func newCustomDelegate() *customDelegate {
	d := list.NewDefaultDelegate()
	return &customDelegate{d}
}
