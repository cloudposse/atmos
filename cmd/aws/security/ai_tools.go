package security

import (
	"github.com/cloudposse/atmos/pkg/ai/tools"
	atmosTools "github.com/cloudposse/atmos/pkg/ai/tools/atmos"
	"github.com/cloudposse/atmos/pkg/ai/tools/permission"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// initReadOnlyTools creates a read-only tool registry and executor for AI security analysis.
// Finding text comes from AWS and is untrusted, so the model is offered only tools that
// never need approval (read, describe, list, validate); tools that write files, change
// configuration, or run commands are never registered. Nobody is asked during analysis,
// so the checker is non-interactive: ai.tools.blocked is enforced and restricted tools
// are refused unless they are also in ai.tools.allowed.
// Returns nil, nil if tool setup fails (analysis falls back to single-prompt mode).
func initReadOnlyTools(atmosConfig *schema.AtmosConfiguration) (*tools.Registry, *tools.Executor) {
	registry := tools.NewRegistry()
	if err := atmosTools.RegisterReadOnlyTools(registry, atmosConfig); err != nil {
		log.Debug("Failed to register tools for security analysis", "error", err)
		return nil, nil
	}

	permChecker, err := permission.NewFromConfig(atmosConfig, permission.WithNonInteractive())
	if err != nil {
		ui.Warningf("AI tools unavailable for security analysis: %v (continuing without tools)", err)
		return nil, nil
	}
	executor := tools.NewExecutor(registry, permChecker, tools.DefaultTimeout)

	log.Debug("Initialized tools for security analysis", "count", registry.Count())
	return registry, executor
}
