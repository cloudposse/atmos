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
	remove     func() error
	unregister func()
}

func (f *workflowCredentialFiles) owned() bool { return f.remove != nil }

func (f *workflowCredentialFiles) allocate() (string, error) {
	base, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", fmt.Errorf("%w: workflow credential directory: %w", errUtils.ErrPathResolution, err)
	}
	dir, err := os.MkdirTemp(base, "atmos-workflow-")
	if err != nil {
		return "", fmt.Errorf("%w: workflow credential directory: %w", errUtils.ErrCreateTempDir, err)
	}
	f.remove = sync.OnceValue(func() error {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("%w: workflow credential directory: %w", errUtils.ErrRemoveDirectory, err)
		}
		return nil
	})
	f.unregister = signals.RegisterExitCleanup(func() {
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
	defer f.unregister()
	if err := f.remove(); err != nil {
		*result = errors.Join(*result, err)
	}
}
