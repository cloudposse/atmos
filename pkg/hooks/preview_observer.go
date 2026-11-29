package hooks

import "sync/atomic"

// PreviewObserver is called once for each hook a dry run previews instead of executing.
type PreviewObserver func(name, kind string, event HookEvent)

// previewObserver holds the installed observer, or nil. It is nil in production.
var previewObserver atomic.Pointer[PreviewObserver]

// SetPreviewObserver installs an observer for previewed hooks and returns a function that
// restores the previous one. It lets tests assert which hooks a dry run previewed without
// parsing UI output, whose formatting depends on the terminal and CI environment (color codes
// can split a preview line). A nil observer removes any installed one. It is safe for concurrent
// use. Production code does not install an observer.
func SetPreviewObserver(observer PreviewObserver) (restore func()) {
	var next *PreviewObserver
	if observer != nil {
		next = &observer
	}
	prev := previewObserver.Swap(next)
	return func() { previewObserver.Store(prev) }
}

// notifyPreviewObserver reports a previewed hook to the installed observer, if any.
func notifyPreviewObserver(name, kind string, event HookEvent) {
	if observer := previewObserver.Load(); observer != nil {
		(*observer)(name, kind, event)
	}
}
