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
	remove     func() error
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
	remove := sync.OnceValue(func() error {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("%w: workflow credential directory: %w", errUtils.ErrRemoveDirectory, err)
		}
		return nil
	})
	f.dir, f.remove = dir, remove
	f.unregister = signals.RegisterFinalExitCleanup(func() {
		if err := remove(); err != nil {
			log.Warn("Failed to remove workflow credential files", "error", err)
		}
	})
	return dir, nil
}

func (f *workflowCredentialFiles) cleanup(result *error) {
	if !f.owned() {
		return
	}
	defer f.unregister()
	if err := f.remove(); err != nil {
		*result = errors.Join(*result, err)
	}
}
