package step

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/signals"
	"github.com/cloudposse/atmos/pkg/terminal"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

const (
	viewportDefaultWidth  = 80
	viewportDefaultHeight = 24
	viewportTailBytes     = 64 * 1024
	viewportRefresh       = 100 * time.Millisecond
)

// viewportTail shares only the recent display text with the renderer. Full stdout
// and stderr are captured separately for step outputs and failure reporting.
type viewportTail struct {
	mu          sync.Mutex
	text        string
	installRows []string
}

// Write appends output under a lock and bounds the text retained for the live viewport.
func (b *viewportTail) Write(p []byte) (int, error) {
	defer perf.Track(nil, "step.viewportTail.Write")()

	b.mu.Lock()
	defer b.mu.Unlock()
	if len(p) >= viewportTailBytes {
		b.text = string(p[len(p)-viewportTailBytes:])
	} else {
		keep := min(len(b.text), viewportTailBytes-len(p))
		b.text = b.text[len(b.text)-keep:] + string(p)
	}
	return len(p), nil
}

// snapshot returns a consistent copy of the recent output for rendering.
func (b *viewportTail) snapshot() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text
}

// SetInstallRows updates the concurrent native workers shown above manager output.
func (b *viewportTail) SetInstallRows(rows []string) {
	defer perf.Track(nil, "step.viewportTail.SetInstallRows")()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.installRows = rows
}

func (b *viewportTail) activeRows() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.installRows
}

type (
	viewportRefreshMsg  struct{ at time.Time }
	viewportFinishedMsg struct{}
)

type outputViewportModel struct {
	tail                *viewportTail
	title               string
	width, height       int
	maxWidth, maxHeight int
	padding             int
	spinner             spinner.Model
	startedAt           time.Time
	elapsed             time.Duration
	color               bool
	statusFirst         bool
	done                bool
}

// Init starts spinner animation and periodic output refreshes.
func (m *outputViewportModel) Init() tea.Cmd {
	defer perf.Track(nil, "step.outputViewportModel.Init")()

	return tea.Batch(m.spinner.Tick, m.refresh())
}

// refresh schedules the next viewport redraw while the subprocess runs.
func (m *outputViewportModel) refresh() tea.Cmd {
	return tea.Tick(viewportRefresh, func(at time.Time) tea.Msg { return viewportRefreshMsg{at: at} })
}

// Update handles terminal resizing, animation, and clearing the completed viewport.
func (m *outputViewportModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer perf.Track(nil, "step.outputViewportModel.Update")()

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
	case viewportFinishedMsg:
		m.done = true
		return m, tea.Quit
	case viewportRefreshMsg:
		if !m.startedAt.IsZero() {
			m.elapsed = max(0, msg.at.Sub(m.startedAt))
		}
		return m, m.refresh()
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	}
	return m, nil
}

// View renders the newest output rows within the configured size and padding.
func (m *outputViewportModel) View() string {
	defer perf.Track(nil, "step.outputViewportModel.View")()

	if m.done {
		return ""
	}
	width, height := m.width, m.height
	if m.maxWidth > 0 {
		width = min(width, m.maxWidth)
	}
	if m.maxHeight > 0 {
		height = min(height, m.maxHeight)
	}
	// Leave the last column free to avoid automatic terminal wrapping.
	width = max(1, width-1)
	padding := min(max(0, m.padding), (width-1)/2)
	inset := strings.Repeat(" ", padding)
	contentWidth := width - 2*padding
	rows := max(0, height-1)
	lines := viewportLines(m.tail.snapshot(), m.color)
	if len(lines) > rows {
		lines = lines[len(lines)-rows:]
	}
	var view strings.Builder
	active := m.tail.activeRows()
	for _, row := range active[:min(len(active), max(0, m.height-height))] {
		view.WriteString(terminal.EscResetLine + inset + ansi.Truncate(ansi.Strip(row), contentWidth, "…") + inset + "\n")
	}
	status := terminal.EscResetLine + inset + m.statusLine(contentWidth) + inset
	if m.statusFirst {
		view.WriteString(status)
	}
	for _, line := range lines {
		if m.statusFirst {
			view.WriteByte('\n')
		}
		view.WriteString(terminal.EscResetLine + inset + ansi.Truncate(line, contentWidth, "…") + inset)
		if !m.statusFirst {
			view.WriteByte('\n')
		}
	}
	if !m.statusFirst {
		view.WriteString(status)
	}

	return view.String()
}

// statusLine reserves the right edge for elapsed time, truncating the command first.
func (m *outputViewportModel) statusLine(width int) string {
	elapsed := m.elapsed.Truncate(time.Second).String()
	elapsed = ansi.Truncate(elapsed, width, "")
	elapsedWidth := ansi.StringWidth(elapsed)
	if m.color {
		elapsed = theme.GetCurrentStyles().Muted.Render(elapsed)
	}
	if width <= elapsedWidth {
		return elapsed
	}
	label := ansi.Truncate(m.spinner.View()+" "+m.title, width-elapsedWidth-1, "…")
	gap := strings.Repeat(" ", width-ansi.StringWidth(label)-elapsedWidth)
	return label + gap + elapsed
}

// executeViewportWithIO captures masked streams, shows their live tail, and reveals full logs on failure.
func (w *OutputModeWriter) executeViewportWithIO(runner func(stdout, stderr io.Writer) error) (string, string, error) {
	term := terminal.New()
	if !term.IsTTY(terminal.Stderr) {
		// CI and redirected output remain readable and stream as work happens.
		return w.executeRawWithIO(runner)
	}
	var stdout, stderr bytes.Buffer
	tail, finish := w.startViewport(term, false)
	// Streaming maskers carry a possible secret prefix across reads, so a secret split between two
	// pipe reads never reaches the captured buffers or the live tail unmasked.
	opts := iolib.MaskOptionsForStdin(w.stdin)
	stdoutMask := iolib.NewStreamingMaskWriter(io.MultiWriter(&stdout, tail), opts...)
	stderrMask := iolib.NewStreamingMaskWriter(io.MultiWriter(&stderr, tail), opts...)
	runErr := runner(stdoutMask, stderrMask)
	flushDisplay(stdoutMask, stderrMask)
	renderErr := finish()
	if runErr != nil || renderErr != nil {
		// The live window is cleared first; publish each full stream once.
		return w.fallbackToLog(stdout.String(), stderr.String(), runErr)
	}
	_, _ = io.WriteString(iolib.GetContext().UI(), w.formatStepFooter(nil)+"\n")
	return stdout.String(), stderr.String(), nil
}

// RunInstallViewport streams already masked output in a bounded, temporary
// window. Off-terminal callers retain the normal quiet installer presentation.
func RunInstallViewport(title string, run func(io.Writer) error) error {
	defer perf.Track(nil, "step.RunInstallViewport")()
	term := terminal.New()
	if !term.IsTTY(terminal.Stderr) {
		return run(nil)
	}
	w := NewOutputModeWriter(OutputModeViewport, title, &schema.ViewportConfig{Height: 6})
	tail, finish := w.startViewport(term, true)
	err := run(tail)
	return errors.Join(err, finish())
}

func (w *OutputModeWriter) startViewport(term terminal.Terminal, statusFirst bool) (*viewportTail, func() error) {
	tail := &viewportTail{}
	width, height := term.Width(terminal.Stderr), term.Height(terminal.Stderr)
	if width <= 0 {
		width = viewportDefaultWidth
	}
	if height <= 0 {
		height = viewportDefaultHeight
	}
	title := w.stepName
	if title == "" {
		title = "Command"
	}
	model := &outputViewportModel{
		tail: tail, title: title, width: width, height: height, statusFirst: statusFirst,
		startedAt: time.Now(),
		spinner:   ui.NewSpinner(), color: term.ColorProfileFor(terminal.Stderr) != terminal.ColorNone,
	}
	if w.viewport != nil {
		model.maxWidth, model.maxHeight = w.viewport.Width, w.viewport.Height
		model.padding = w.viewport.Padding
	}
	program := tea.NewProgram(model, tea.WithOutput(iolib.GetContext().UI()), tea.WithInput(nil), tea.WithoutSignalHandler())
	done := make(chan struct{})
	var renderErr error
	go func() {
		_, renderErr = program.Run()
		close(done)
	}()
	unregister := signals.RegisterExitCleanup(func() {
		program.Kill()
		<-done
	})

	return tail, func() error {
		program.Send(viewportFinishedMsg{})
		<-done
		unregister()
		return renderErr
	}
}
