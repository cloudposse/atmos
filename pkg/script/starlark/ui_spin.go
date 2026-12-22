package starlark

import (
	"strings"
	"sync"

	"go.starlark.net/starlark"

	"github.com/cloudposse/atmos/pkg/ci"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/terminal"
	"github.com/cloudposse/atmos/pkg/ui/spinner"
)

const activeSpinnerKey = "atmos.ui.spin"

// uiSpin runs the callback synchronously on the caller's thread. The callback
// owns polling and returns its result directly, including any failure.
func (s *session) uiSpin(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	defer perf.Track(nil, "starlark.uiSpin")()

	var title string
	var callback starlark.Callable
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "title", &title, "callback", &callback); err != nil {
		return nil, err
	}
	if strings.TrimSpace(title) == "" {
		return nil, invalidArg("ui.spin: title must not be empty")
	}
	if err := threadContext(t).Err(); err != nil {
		return nil, err
	}
	if s.ownsTerminal(t) && !ci.IsCI() {
		term := terminal.New()
		if term.IsTTY(terminal.Stdout) && term.IsTTY(terminal.Stderr) {
			activity := spinner.New(title)
			activity.SetInterruptHandler(s.interrupt.request)
			// Either output stream can write first. Wait for the renderer to
			// restore the terminal before forwarding any bytes.
			stop := sync.OnceFunc(activity.Stop)
			t.SetLocal(activeSpinnerKey, stop)
			defer t.SetLocal(activeSpinnerKey, nil)
			s.mu.Lock()
			if s.stopSpinner != nil {
				s.stopSpinner()
			}
			s.stopSpinner = stop
			activity.Start()
			s.mu.Unlock()
			defer func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				stop()
				s.stopSpinner = nil
			}()
		}
	}
	return starlark.Call(t, callback, nil, nil)
}
