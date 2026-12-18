package asciicast

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	errUtils "github.com/cloudposse/atmos/errors"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/terminal/query"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

const (
	defaultWaitTimeout         = 30 * time.Second
	defaultTeardownQuietPeriod = 500 * time.Millisecond
	defaultTeardownMaxWait     = 2 * time.Second
	defaultProcessExitMaxWait  = 2 * time.Second
	// Fallback for callers without a deadline. A caller-supplied deadline governs
	// the whole session, including a shell still starting when actions finish;
	// a separate teardown deadline must not cut that budget short.
	defaultSessionExitMaxWait = 5 * time.Second
	// The shell is ready for input once its startup output (banner, prompt) goes
	// quiet. Typing before then would echo the first characters ahead of the
	// prompt in the recording. The bound keeps a shell that never settles from
	// stalling the session.
	sessionReadyQuietPeriod = 150 * time.Millisecond
	sessionReadyMaxWait     = 3 * time.Second
	sessionReadBufferSize   = 4096
	// The capacity of the channel feeding terminal-query scanning (queryChunkBuffer)
	// is sized so output recording does not block while a paced action briefly
	// holds the PTY input lock.
	queryChunkBuffer = 1024
)

var (
	// ErrUnknownSessionAction indicates an unsupported scripted session action type.
	ErrUnknownSessionAction = errUtils.ErrUnknownSessionAction
	// ErrWaitTimeout indicates that a wait action did not observe the expected output before its deadline.
	ErrWaitTimeout = errUtils.ErrWaitTimeout
	// ErrUnsupportedCastKey indicates that a key action requested an unknown key sequence.
	ErrUnsupportedCastKey = errUtils.ErrUnsupportedCastKey
	// ErrScreenshotActionRequiresPath indicates a "screenshot" session action had no output path.
	ErrScreenshotActionRequiresPath = errUtils.ErrScreenshotActionRequiresPath
	// ErrSimulateActionMissingCallback indicates a "simulate" action was built without its Fn callback set.
	ErrSimulateActionMissingCallback = errUtils.ErrSimulateActionMissingCallback

	errSessionProcessWaitTimeout = errors.New("timed out waiting for cast session process to exit")
	errSessionInputWrite         = fmt.Errorf("%w: cast session shell", errUtils.ErrWriteToStream)
)

// SessionAction describes one scripted action to perform in an interactive cast session.
type SessionAction struct {
	Type     string
	Text     string
	Regex    string
	Key      string
	Duration string
	Timeout  string
	Rate     string
	Interval string
	Repeat   int
	Path     string // Output path for a "screenshot" action.
	Actions  []SessionAction
	// Fn runs a caller-supplied action (Type == "simulate") in place, letting
	// a session mix in the same styled, non-interactive narration steps
	// mode: steps uses (see pkg/runner/step's simulate rendering) instead of
	// typing raw, unstyled keystrokes for comment/narration lines. asciicast
	// deliberately has no styling logic of its own; the caller renders and
	// writes the styled bytes itself, and this callback is how a session
	// action list carries that back out to it in order.
	Fn func() error
}

// SessionOptions configures a scripted shell session used to generate cast output.
type SessionOptions struct {
	Shell string
	// ShellInit selects how the session shell initializes: "clean" (default; skip the
	// user's rc/profile files), "user" (the shell's normal interactive startup files), or a
	// path to an rc file the shell sources instead of the user's files.
	ShellInit   string
	Dir         string
	Env         map[string]string
	Width       int
	Height      int
	WriteRate   time.Duration
	KeyInterval time.Duration
	Actions     []SessionAction
	Recorder    *Recorder
	// BeforeActions can wait for externally observed shell readiness before action deadlines start.
	// Its predicate reports whether captured output contains text without consuming it.
	// It must return on context cancellation; a failure stops and reaps the shell.
	BeforeActions func(context.Context, func(string) bool) error
	// ScopedWaits consumes matched output between waits for declarative recordings.
	ScopedWaits bool
	// Observe runs after an action and its output have reached the recorder. It runs
	// with the session output lock held, so PTY output that arrives meanwhile is
	// recorded after anything Observe records (such as a checkpoint marker) rather
	// than inside the span a scoped wait just consumed. Observe must therefore be
	// quick and must not wait for session output or call back into the session.
	Observe func(int, *SessionAction) error
}

// RunSession executes scripted session actions against an interactive shell.
// A context deadline bounds the entire session, including shell completion. Without
// one, teardown uses a bounded fallback after submitting EOF. Startup quiet is a
// recording heuristic, not proof that the shell has finished initializing.
func RunSession(ctx context.Context, opts *SessionOptions) error {
	defer perf.Track(nil, "asciicast.RunSession")()

	if opts == nil {
		opts = &SessionOptions{}
	}
	normalizeSessionOptions(opts)
	proc, err := startSessionShell(ctx, opts)
	if err != nil {
		return fmt.Errorf("start cast session shell: %w", err)
	}
	defer func() { _ = proc.close() }()
	// The PTY input is written from two independent goroutines: the
	// background output-reader (the query.Responder, whenever the shell
	// emits a terminal capability query) and this function's own action
	// loop/teardown EOT write below. Neither pty writes nor Go's io.Writer
	// contract guarantee atomicity across concurrent, unsynchronized
	// callers, so without serializing them a query response can interleave
	// mid-write with a scripted "write"/"key" action and corrupt the
	// command the shell receives. syncedInput protects every subsequent use
	// of the pty input (newSessionState, runAction, finishSession via
	// proc.input), and its Locked method lets a whole multi-write action
	// (every character of a "write", every response byte of a query answer)
	// stay atomic as a unit rather than just each individual Write call.
	syncedInput := &syncWriter{w: proc.input}
	proc.input = syncedInput

	state := newSessionState(ctx, proc.output, syncedInput, proc.close)
	defer state.stop()
	state.mu.Lock()
	state.scopedWaits = opts.ScopedWaits
	state.echo.disabled = !echoTrackingSupported()
	state.mu.Unlock()

	if opts.BeforeActions != nil {
		containsOutput := func(text string) bool {
			state.mu.Lock()
			defer state.mu.Unlock()
			return strings.Contains(state.output.String(), text)
		}
		if err := opts.BeforeActions(ctx, containsOutput); err != nil {
			proc.kill()
			return errors.Join(err, reapKilledSessionProcess(proc))
		}
	}
	waitForSessionQuiet(ctx, state, sessionReadyQuietPeriod, sessionReadyMaxWait)
	if err := sessionShellExitedError(state, proc, opts.Shell); err != nil {
		return err
	}

	for i := range opts.Actions {
		if err := runAction(ctx, syncedInput, state, &opts.Actions[i], opts); err != nil {
			return finishFailedSessionAction(ctx, state, proc, opts.Shell, err)
		}
		if opts.Observe != nil {
			if err := observeSessionAction(state, opts, i); err != nil {
				proc.kill()
				return errors.Join(err, waitForSessionProcess(proc, defaultProcessExitMaxWait))
			}
		}
	}
	waitForSessionQuiet(ctx, state, defaultTeardownQuietPeriod, defaultTeardownMaxWait)
	return finishSessionWithDiagnostics(ctx, proc, state, opts.Shell)
}

// observeSessionAction keeps checkpoints aligned with the output consumed by scoped waits.
func observeSessionAction(state *sessionState, opts *SessionOptions, index int) error {
	state.mu.Lock()
	defer state.mu.Unlock()
	if opts.ScopedWaits && opts.Actions[index].Type == "show" {
		state.waitOffset = state.output.Len()
	}
	return opts.Observe(index, &opts.Actions[index])
}

type sessionProcess struct {
	input              io.WriteCloser
	output             io.Reader
	closeInputOnFinish bool
	close              func() error
	kill               func()
	wait               func() error
}

// syncWriter serializes concurrent Write calls to a shared io.WriteCloser.
// See its construction site in RunSession for why this is required: the PTY
// input is written from more than one goroutine, and neither pty writes nor
// io.Writer implementations are guaranteed atomic across concurrent,
// unsynchronized callers.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	defer perf.Track(nil, "asciicast.syncWriter.Write")()

	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// Close closes the wrapped writer if it supports it; a no-op otherwise, so
// syncWriter can wrap any io.Writer (e.g. io.Discard in tests) while still
// satisfying io.WriteCloser for the real session's PTY input.
func (s *syncWriter) Close() error {
	defer perf.Track(nil, "asciicast.syncWriter.Close")()

	if c, ok := s.w.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

// Locked runs fn while holding the writer's lock, so every Write fn issues
// is atomic as a whole relative to any other writer sharing this
// syncWriter -- e.g. every character of one scripted "write" action, or
// every response byte of one terminal-query answer, stays together as an
// indivisible unit instead of being split apart by a concurrent writer
// landing between two of its individual Write calls.
func (s *syncWriter) Locked(fn func(io.Writer)) {
	defer perf.Track(nil, "asciicast.syncWriter.Locked")()

	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s.w)
}

func newSessionProcessWait(wait func() error) func() error {
	done := make(chan struct{})
	var once sync.Once
	var err error
	return func() error {
		once.Do(func() {
			go func() {
				err = wait()
				close(done)
			}()
		})
		<-done
		return err
	}
}

type sessionState struct {
	mu          sync.Mutex
	output      bytes.Buffer
	input       *syncWriter
	scopedWaits bool
	waitOffset  int
	// echo tracks the terminal echo of lines the script typed and submitted, which waits never match (see session_echo.go).
	echo echoTracker
	// inputOffset excludes output from earlier input actions without consuming buffered matches.
	inputOffset int
	// responder answers terminal capability queries (OSC 10/11, CSI 6n) emitted by the recorded shell.
	responder *query.Responder
	// queryChunks feeds output chunks to the single goroutine that runs
	// responder.Scan (see answerQueries). Nil when there is no input to answer on.
	queryChunks chan []byte
	// discardRecording suppresses the live recording stream only (toggled
	// mid-session by scripted "hide"/"show" actions); the wait-matching
	// buffer keeps updating regardless, mirroring VHS's own Hide, which only
	// suppresses recorded frames, not its internal terminal-state tracking.
	// Waits observe that buffer but skip the terminal's echo of lines the
	// script typed and submitted (see session_echo.go), so a hidden command's
	// echo cannot end a Hide ... Wait ... Show sequence before the command ran.
	discardRecording bool
	// discardWaitBuffer additionally suppresses the wait-matching buffer; set
	// only at teardown (see discardOutput) to keep post-session exit noise
	// out of both streams.
	discardWaitBuffer bool
	changed           chan struct{}
	done              chan error
	cancel            context.CancelFunc
}

func normalizeSessionOptions(opts *SessionOptions) {
	if opts.Width <= 0 {
		opts.Width = DefaultWidth
	}
	if opts.Height <= 0 {
		opts.Height = DefaultHeight
	}
	if opts.WriteRate < 0 {
		opts.WriteRate = 0
	}
	if opts.KeyInterval < 0 {
		opts.KeyInterval = 0
	}
	if opts.Env == nil {
		opts.Env = map[string]string{}
	}
	if _, ok := opts.Env["PS1"]; !ok {
		opts.Env["PS1"] = defaultSessionPrompt()
	}
}

// getCurrentStyles resolves the active theme styles; a package-level var so
// tests can stub the "no styles available" fallback in defaultSessionPrompt.
var getCurrentStyles = theme.GetCurrentStyles

// defaultSessionPrompt renders a fixed "> " prompt in the same themed
// "command" style (bold, theme Primary color) that simulate-mode casts use,
// so a real shell spawned for a session-mode cast shows a prompt consistent
// with every other recording instead of leaking the shell's own default
// PS1 (which would also include the local hostname/cwd).
func defaultSessionPrompt() string {
	styles := getCurrentStyles()
	if styles == nil {
		return "> "
	}
	renderer := lipgloss.NewRenderer(io.Discard)
	renderer.SetColorProfile(termenv.TrueColor)
	renderer.SetHasDarkBackground(true)
	return styles.Command.Bold(true).Renderer(renderer).Render("> ")
}

func sessionShell(configured string) string {
	if configured != "" {
		return configured
	}
	if shell, ok := os.LookupEnv("SHELL"); ok && shell != "" {
		return shell
	}
	if runtime.GOOS == "windows" {
		return "cmd.exe"
	}
	return "/bin/sh"
}

func sessionEnvironment(env map[string]string) []string {
	if len(env) == 0 {
		return os.Environ()
	}
	merged := make(map[string]string)
	for _, item := range os.Environ() {
		key, value, ok := strings.Cut(item, "=")
		if ok {
			merged[key] = value
		}
	}
	for key, value := range env {
		merged[key] = value
	}
	out := make([]string, 0, len(merged))
	for key, value := range merged {
		out = append(out, key+"="+value)
	}
	return out
}

func safePTYSize(value int) uint16 {
	if value <= 0 {
		return 1
	}
	if value > int(^uint16(0)) {
		return ^uint16(0)
	}
	return uint16(value)
}

func newSessionState(ctx context.Context, output io.Reader, input *syncWriter, closeOutput func() error) *sessionState {
	watchCtx, cancel := context.WithCancel(ctx)
	state := &sessionState{
		input:   input,
		changed: make(chan struct{}, 1),
		done:    make(chan error, 1),
		cancel:  cancel,
	}
	// A nil input would become a typed-nil io.Writer inside the Responder, so
	// only wire query-answering when there is a real input to answer on.
	if input != nil {
		state.responder = query.NewResponder(input)
		state.queryChunks = make(chan []byte, queryChunkBuffer)
		go state.answerQueries()
	}
	go state.readOutput(output)
	go func() {
		<-watchCtx.Done()
		if closeOutput != nil {
			_ = closeOutput()
		}
	}()
	return state
}

// answerQueries scans output chunks, in arrival order, for terminal
// capability queries and answers them. It exits once readOutput closes
// queryChunks.
func (s *sessionState) answerQueries() {
	for chunk := range s.queryChunks {
		s.responder.Scan(chunk)
	}
}

func (s *sessionState) readOutput(output io.Reader) {
	if s.queryChunks != nil {
		defer close(s.queryChunks)
	}
	buf := make([]byte, sessionReadBufferSize+utf8.UTFMax)
	pending := 0
	for {
		n, readErr := output.Read(buf[pending:])
		n += pending
		end := completeUTF8Prefix(buf[:n])
		if end > 0 {
			s.recordOutputChunk(buf[:end])
		}
		pending = copy(buf, buf[end:n])
		if readErr != nil {
			if pending > 0 {
				s.recordOutputChunk(buf[:pending])
			}
			s.finishRead(readErr)
			return
		}
	}
}

func (s *sessionState) recordOutputChunk(chunk []byte) {
	copied := append([]byte(nil), chunk...)
	// Answering a terminal query writes to the PTY input through the
	// syncWriter lock, which a paced "write"/"key" action holds for its
	// entire multi-character duration (see runWriteAction/runKeyAction).
	// This function runs synchronously on the sole output-reading goroutine,
	// so answering inline would stall recording of every later chunk (and
	// the next PTY Read) until that action finishes, bunching recorded
	// timestamps at the end of the action and starving `wait` of output it
	// should have already seen. Chunks are therefore handed to a single
	// background goroutine (see answerQueries); a single one, not one per
	// chunk, because the Responder carries a tail between Scan calls to
	// recognize queries split across PTY reads, which requires chunks to be
	// scanned in arrival order. queryChunks is nil in tests that only care
	// about output capture, not query-answering.
	if s.queryChunks != nil {
		s.queryChunks <- copied
	}
	s.mu.Lock()
	discardWaitBuffer := s.discardWaitBuffer
	discardRecording := s.discardRecording
	// Publish matching output only after the recorder has captured it. A wait
	// ending a playback group must not race the final frame into the next group.
	if !discardRecording {
		_, _ = iolib.GetContext().Data().Write(copied)
	}
	if !discardWaitBuffer {
		_, _ = s.output.Write(copied)
	}
	s.mu.Unlock()
	if !discardWaitBuffer {
		select {
		case s.changed <- struct{}{}:
		default:
		}
	}
}

func (s *sessionState) finishRead(err error) {
	if isExpectedSessionReadError(err) {
		s.done <- nil
		return
	}
	s.done <- err
}

// markInput records that an input action is starting: later waits match only
// output produced from this point on.
func (s *sessionState) markInput() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inputOffset = s.output.Len()
}

// outputSinceInput returns the output received since the most recent input
// action began (all output when no input has been sent yet).
func (s *sessionState) outputSinceInput() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.output.String()
	if s.inputOffset > 0 && s.inputOffset <= len(current) {
		return current[s.inputOffset:]
	}
	return current
}

// setDiscard toggles whether recorded output is written to the live recording
// stream, leaving the wait-matching buffer live either way. It is reversible
// (unlike the teardown-only discardOutput) so scripted "hide"/"show" session
// actions can mute and resume recording mid-session, mirroring VHS's
// Hide/Show directives: Hide only suppresses recorded frames, not internal
// terminal-state tracking, so a "Hide ... Wait ... Show" tape (hidden setup
// commands followed by a Wait for a prompt before Show) still observes hidden
// output to unblock its Wait. That Wait skips the echo of the hidden commands
// the script typed (see session_echo.go), so it unblocks on their output.
func (s *sessionState) setDiscard(discard bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discardRecording = discard
}

// discardOutput suppresses both the recording stream and the wait-matching
// buffer. Used only at session teardown to keep post-exit shell noise (the
// EOT-triggered "^D...$ exit" banner) out of both.
func (s *sessionState) discardOutput() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discardRecording = true
	s.discardWaitBuffer = true
}

func (s *sessionState) stop() {
	if s != nil && s.cancel != nil {
		s.cancel()
	}
}

func isExpectedSessionReadError(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) || strings.Contains(err.Error(), "input/output error")
}

func finishSession(ctx context.Context, proc *sessionProcess, done <-chan error) error {
	var fallback <-chan time.Time
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		timer := time.NewTimer(defaultSessionExitMaxWait)
		defer timer.Stop()
		fallback = timer.C
	}
	// Send EOT so interactive shells exit without echoing an artificial
	// "exit" command into the recording.
	_, _ = proc.input.Write([]byte{4})
	if proc.closeInputOnFinish {
		_ = proc.input.Close()
	}
	select {
	case err := <-done:
		waitErr := waitForSessionProcess(proc, defaultProcessExitMaxWait)
		// Completion can win when cancellation is also ready, or the deadline
		// can expire while reaping. Preserve that cause in either case.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return errors.Join(ctxErr, err, waitErr)
		}
		if err == nil {
			return waitErr
		}
		if waitErr != nil {
			return errors.Join(err, waitErr)
		}
		return err
	case <-ctx.Done():
		proc.kill()
		return errors.Join(ctx.Err(), waitForSessionProcess(proc, defaultProcessExitMaxWait))
	case <-fallback:
		proc.kill()
		return waitForSessionProcess(proc, defaultProcessExitMaxWait)
	}
}

// shellExitOutputLines bounds how much of an exited shell's output is quoted in the error.
const shellExitOutputLines = 2

func finishFailedSessionAction(ctx context.Context, state *sessionState, proc *sessionProcess, shell string, actionErr error) error {
	if errors.Is(actionErr, errSessionInputWrite) {
		// The PTY can reject a write before the reader has recorded the shell's
		// final output and EOF. Give it time to drain before killing the shell.
		drainCtx, cancel := context.WithTimeout(ctx, defaultProcessExitMaxWait)
		defer cancel()
		select {
		case <-state.done:
			waitErr := waitForSessionProcess(proc, defaultProcessExitMaxWait)
			if !errors.Is(waitErr, errSessionProcessWaitTimeout) {
				return errors.Join(ctx.Err(), sessionShellExitError(state, shell, waitErr, lastOutputLines))
			}
		case <-drainCtx.Done():
		}
	} else if exitErr := sessionShellExitedError(state, proc, shell); exitErr != nil {
		return exitErr
	}
	proc.kill()
	return errors.Join(actionErr, ctx.Err(), reapKilledSessionProcess(proc))
}

// finishSessionWithDiagnostics keeps late shell failures consistent with startup failures.
func finishSessionWithDiagnostics(ctx context.Context, proc *sessionProcess, state *sessionState, shell string) error {
	// Hide teardown output from the recording, but retain it for error reporting.
	state.setDiscard(true)
	err := finishSession(ctx, proc, state.done)
	if err != nil && ctx.Err() == nil {
		return sessionShellExitError(state, shell, err, firstOutputLines)
	}
	return err
}

// sessionShellExitedError reports a session shell that has already exited, naming the shell, its exit status, and
// the first lines it printed, so a bad shell setting (an unknown option, a missing rc file) surfaces the shell's own
// message instead of a later PTY write error. It returns nil while the shell is still running.
func sessionShellExitedError(state *sessionState, proc *sessionProcess, configuredShell string) error {
	select {
	case <-state.done:
	default:
		return nil
	}
	return sessionShellExitError(state, configuredShell, waitForSessionProcess(proc, defaultProcessExitMaxWait), firstOutputLines)
}

func sessionShellExitError(state *sessionState, configuredShell string, waitErr error, position outputPosition) error {
	state.mu.Lock()
	output := ansi.Strip(state.output.String())
	state.mu.Unlock()
	excerpt := shellOutputExcerpt(output, position)
	if waitErr == nil {
		return fmt.Errorf("%w: %q (exited): %s", errUtils.ErrCastSessionShellExited, sessionShell(configuredShell), excerpt)
	}
	return fmt.Errorf("%w: %q (%w): %s", errUtils.ErrCastSessionShellExited, sessionShell(configuredShell), waitErr, excerpt)
}

type outputPosition int

const (
	firstOutputLines outputPosition = iota
	lastOutputLines
)

// shellOutputExcerpt returns the first or last non-empty lines in their original order.
func shellOutputExcerpt(output string, position outputPosition) string {
	raw := strings.Split(strings.ReplaceAll(output, "\r", ""), "\n")
	scan := slices.All(raw)
	if position == lastOutputLines {
		scan = slices.Backward(raw)
	}
	var lines []string
	for _, line := range scan {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
		if len(lines) == shellExitOutputLines {
			break
		}
	}
	if len(lines) == 0 {
		return "no output"
	}
	if position == lastOutputLines {
		slices.Reverse(lines)
	}
	return strings.Join(lines, "; ")
}

// reapKilledSessionProcess waits for a session shell this package just killed
// after a failed action. The shell's own exit error ("signal: killed") is the
// expected result of that kill and would only obscure the action error that
// caused it, so only a failure to reap the process at all is reported.
func reapKilledSessionProcess(proc *sessionProcess) error {
	if err := waitForSessionProcess(proc, defaultProcessExitMaxWait); errors.Is(err, errSessionProcessWaitTimeout) {
		return err
	}
	return nil
}

func waitForSessionProcess(proc *sessionProcess, timeout time.Duration) error {
	if proc == nil || proc.wait == nil {
		return nil
	}
	done := make(chan error, 1)
	go func() {
		done <- proc.wait()
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		return errSessionProcessWaitTimeout
	}
}
