package permission

import (
	"context"

	errUtils "github.com/cloudposse/atmos/errors"
)

// NonInteractivePrompter is a Prompter for callers that must never prompt, such as the
// MCP server (stdio carries the protocol) or unattended analysis. It refuses every request
// that needs confirmation and explains how to let the tool run without one.
type NonInteractivePrompter struct{}

// NewNonInteractivePrompter creates a prompter that never prompts.
func NewNonInteractivePrompter() *NonInteractivePrompter {
	return &NonInteractivePrompter{}
}

// Prompt refuses the request with ErrInteractiveNotAvailable and a hint.
func (p *NonInteractivePrompter) Prompt(_ context.Context, tool Tool, _ map[string]interface{}) (bool, error) {
	name := tool.Name()
	return false, errUtils.Build(errUtils.ErrInteractiveNotAvailable).
		WithExplanationf("Tool `%s` needs confirmation, and nobody can be asked here.", name).
		WithContext("tool", name).
		WithHintf("Add `%s` to `ai.tools.allowed` to let it run without confirmation (when that list is set, only the tools it names are offered, so keep the others you need).", name).
		WithHint("Or set `ai.tools.mode: allow` to run tools that need approval without a prompt (tools in `ai.tools.restricted` still need `ai.tools.allowed`).").
		Err()
}
