package tui

// welcomeMessage introduces Atmos AI at the start of a new chat session, whether started
// via `atmos ai chat` or via the in-TUI "create session" form. It skips a top-level heading
// on purpose — the header bar above the transcript already reads "Atmos AI Assistant" and
// the message role label already reads "Atmos AI", so restating the name a third time here
// is just noise.
const welcomeMessage = `I'm here to help you with your Atmos infrastructure management. I can:

- Describe components and their configurations
- List available components and stacks
- Validate stack configurations
- Generate Terraform plans (read-only)
- Answer questions about Atmos concepts and best practices
- Help debug configuration issues

**Try asking me something like:**

- "List all available components"
- "Describe the vpc component in the dev stack"
- "What are Atmos stacks?"
- "How do I validate my stack configuration?"

What would you like to know?`

// noSkillsHint is shown after the welcome message when no skill is installed or configured.
const noSkillsHint = "No AI skills are installed, so a general-purpose prompt is used. " +
	"Install specialized skills with `atmos ai skill install cloudposse/atmos`, then restart `atmos ai chat` " +
	"and press Ctrl+A to switch skills. Chat loads skills when it starts."

// addWelcomeMessage appends the standard welcome message as an assistant turn, followed by a
// hint to install skills when none are available.
func (m *ChatModel) addWelcomeMessage() {
	m.addMessage(roleAssistant, welcomeMessage)
	if m.skillsMissing {
		m.addMessage(roleSystem, noSkillsHint)
	}
}
