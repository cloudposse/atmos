package skills

import (
	"github.com/cloudposse/atmos/pkg/ai/tools/permission"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Skill represents a specialized AI assistant with specific expertise and tool access.
// Skills follow the Agent Skills open standard (https://agentskills.io).
type Skill struct {
	// Name is the unique identifier for the skill (e.g., "stack-analyzer").
	Name string

	// DisplayName is the user-facing name (e.g., "Stack Analyzer").
	DisplayName string

	// Description explains what this skill does.
	Description string

	// SystemPrompt contains specialized instructions for the AI.
	SystemPrompt string

	// AllowedTools lists tool names this skill can use.
	// Empty list means all tools are allowed.
	AllowedTools []string

	// RestrictedTools lists tools requiring extra confirmation.
	RestrictedTools []string

	// Category groups skills by purpose (e.g., "analysis", "refactor", "security").
	Category string

	// IsBuiltIn indicates if this is a built-in skill.
	IsBuiltIn bool
}

// NewFallbackSkill returns a minimal fallback skill for when no skills are installed.
func NewFallbackSkill() *Skill {
	return &Skill{
		Name:         "general",
		DisplayName:  "General",
		Description:  "General-purpose assistant for Atmos operations",
		SystemPrompt: "You are Atmos AI, an assistant for cloud infrastructure orchestration using Atmos CLI. You help with Terraform, Helmfile, stack configurations, and infrastructure management. Install specialized skills with 'atmos ai skill install' for deeper domain expertise.",
		Category:     "general",
		IsBuiltIn:    false,
	}
}

// FromConfig creates a Skill from configuration.
func FromConfig(name string, config *schema.AISkillConfig) *Skill {
	return &Skill{
		Name:            name,
		DisplayName:     config.DisplayName,
		Description:     config.Description,
		SystemPrompt:    config.SystemPrompt,
		AllowedTools:    config.AllowedTools,
		RestrictedTools: config.RestrictedTools,
		Category:        config.Category,
		IsBuiltIn:       false,
	}
}

// IsToolAllowed checks if a tool is allowed for this skill. An empty AllowedTools list
// (or a nil skill) allows every tool. Entries match exactly or, when they end in "*",
// by prefix (for example "atmos_describe_*"), like the ai.tools lists. While the skill
// is active in chat, tools it does not allow are neither offered to the model nor run.
func (s *Skill) IsToolAllowed(toolName string) bool {
	// If AllowedTools is empty, all tools are allowed.
	if s == nil || len(s.AllowedTools) == 0 {
		return true
	}

	// Check if tool is in allowed list.
	return matchesAny(toolName, s.AllowedTools)
}

// IsToolRestricted checks if a tool requires extra confirmation. While the skill is
// active in chat, a restricted tool prompts before it runs, like an entry in
// ai.tools.restricted. A nil skill restricts nothing.
func (s *Skill) IsToolRestricted(toolName string) bool {
	if s == nil {
		return false
	}
	return matchesAny(toolName, s.RestrictedTools)
}

// matchesAny reports whether the tool name matches one of the patterns.
func matchesAny(toolName string, patterns []string) bool {
	for _, pattern := range patterns {
		if permission.MatchesPattern(toolName, pattern) {
			return true
		}
	}
	return false
}

// LoadSystemPrompt returns the skill's system prompt.
func (s *Skill) LoadSystemPrompt() (string, error) {
	return s.SystemPrompt, nil
}
