package exec

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/signals"
)

// workflowCredentialFiles owns only storage created by this workflow.
type workflowCredentialFiles struct {
	mu         sync.Mutex
	dir        string
	removed    bool
	unregister func()
}

func (f *workflowCredentialFiles) owned() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dir != ""
}

func (f *workflowCredentialFiles) allocate() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.dir != "" {
		return f.dir, nil
	}
	base, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", fmt.Errorf("%w: workflow credential directory: %w", errUtils.ErrPathResolution, err)
	}
	dir, err := os.MkdirTemp(base, "atmos-workflow-")
	if err != nil {
		return "", fmt.Errorf("%w: workflow credential directory: %w", errUtils.ErrCreateTempDir, err)
	}
	f.dir = dir
	f.unregister = signals.RegisterFinalExitCleanup(func() {
		if err := f.remove(); err != nil {
			log.Warn("Failed to remove workflow credential files", "error", err)
		}
	})
	return dir, nil
}

func (f *workflowCredentialFiles) cleanup(result *error) {
	if !f.owned() {
		return
	}
	if err := f.remove(); err != nil {
		// Keep the exit cleanup so a signal exit can still retry the removal.
		*result = errors.Join(*result, err)
		return
	}
	f.unregister()
}

// remove deletes the workflow's directory. A failed attempt is not cached, so a
// later call retries it; calls are serialized with allocation.
func (f *workflowCredentialFiles) remove() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.dir == "" || f.removed {
		return nil
	}
	if err := os.RemoveAll(f.dir); err != nil {
		return fmt.Errorf("%w: workflow credential directory: %w", errUtils.ErrRemoveDirectory, err)
	}
	f.removed = true
	return nil
}
