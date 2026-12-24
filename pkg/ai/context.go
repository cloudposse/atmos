package ai

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/charmbracelet/huh"

	errUtils "github.com/cloudposse/atmos/errors"
	uiutils "github.com/cloudposse/atmos/internal/tui/utils"
	aiContext "github.com/cloudposse/atmos/pkg/ai/context"
	iolib "github.com/cloudposse/atmos/pkg/io"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terminal"
)

const (
	// DefaultMaxContextFiles is the default maximum number of stack files to include in AI context.
	DefaultMaxContextFiles = 10
	// DefaultMaxContextLines is the default maximum number of lines per stack file in AI context.
	DefaultMaxContextLines = 500

	// Separator used to split and join the lines of stack files and context text.
	lineSeparator = "\n"
)

// findStackFiles searches for stack configuration files in the given path.
func findStackFiles(stacksPath string) ([]string, error) {
	stackFiles, err := filepath.Glob(stacksPath + string(filepath.Separator) + "**/*.yaml")
	if err != nil {
		return nil, fmt.Errorf("failed to find stack files: %w", err)
	}

	// Add more patterns for common stack file locations.
	yamlFiles, err := filepath.Glob(stacksPath + string(filepath.Separator) + "*.yaml")
	if err == nil {
		stackFiles = append(stackFiles, yamlFiles...)
	}

	ymlFiles, err := filepath.Glob(stacksPath + string(filepath.Separator) + "**/*.yml")
	if err == nil {
		stackFiles = append(stackFiles, ymlFiles...)
	}

	if len(stackFiles) == 0 {
		return nil, fmt.Errorf("%w in %s", errUtils.ErrAINoStackFilesFound, stacksPath)
	}

	return stackFiles, nil
}

// formatFileContent reads and formats a stack file with optional line truncation.
func formatFileContent(file string, maxLines int) string {
	content, err := os.ReadFile(file)
	if err != nil {
		return fmt.Sprintf("Error reading file: %v\n", err)
	}

	// Redact the complete file first so truncation cannot remove the closing quote or
	// terminator of a secret value and leave its prefix unmasked.
	redacted := redactContext(string(content))
	lines := strings.Split(redacted, lineSeparator)
	if len(lines) > maxLines {
		truncated := strings.Join(lines[:maxLines], lineSeparator)
		truncatedCount := len(lines) - maxLines
		return truncated + fmt.Sprintf("\n... (truncated, %d more lines)", truncatedCount)
	}

	return redacted
}

// gatherDiscoveredContext attempts automatic context discovery and returns the context string.
// Returns empty string if discovery is not enabled, fails, or finds no files.
func gatherDiscoveredContext(atmosConfig *schema.AtmosConfiguration) string {
	if !atmosConfig.AI.Context.Enabled {
		return ""
	}

	log.Debug("Using automatic context discovery")

	discoverer, err := aiContext.NewDiscoverer(atmosConfig.BasePath, &atmosConfig.AI.Context)
	if err != nil {
		log.Warnf("Failed to create context discoverer: %v", err)
		return ""
	}

	result, err := discoverer.Discover()
	if err != nil {
		log.Warnf("Failed to discover context files: %v", err)
		return ""
	}

	if len(result.Files) == 0 {
		return ""
	}

	// Redact each file on its own, so an unclosed quote or bracket in one file cannot change how
	// the next file is read.
	for _, file := range result.Files {
		file.Content = []byte(redactContext(string(file.Content)))
	}

	discoveredContext := aiContext.FormatFilesContext(result)
	if discoveredContext == "" {
		return ""
	}

	// Show file list if configured.
	if atmosConfig.AI.Context.ShowFiles {
		log.Infof("Auto-discovered %d files for context", len(result.Files))
		for _, file := range result.Files {
			log.Debugf("  - %s (%d bytes)", file.RelativePath, file.Size)
		}
	}

	return discoveredContext
}

// gatherLegacyStackContext reads stack files and formats them as context for AI.
func gatherLegacyStackContext(atmosConfig *schema.AtmosConfiguration) (string, error) {
	log.Debug("Using legacy stack file context gathering")

	// Get stacks path.
	stacksPath := filepath.Join(atmosConfig.BasePath, atmosConfig.Stacks.BasePath)

	// Find stack files.
	stackFiles, err := findStackFiles(stacksPath)
	if err != nil {
		return "", err
	}

	var context strings.Builder

	// Limit the number of files to prevent overwhelming the AI.
	// Use configured value or default.
	maxFiles := DefaultMaxContextFiles
	if atmosConfig.AI.MaxContextFiles > 0 {
		maxFiles = atmosConfig.AI.MaxContextFiles
	}

	if len(stackFiles) > maxFiles {
		stackFiles = stackFiles[:maxFiles]
		fmt.Fprintf(&context, "Note: Showing first %d stack files (out of %d total)\n\n", maxFiles, len(stackFiles))
	}

	context.WriteString("=== Atmos Stack Configurations ===\n\n")

	// Get max lines configuration.
	maxLines := DefaultMaxContextLines
	if atmosConfig.AI.MaxContextLines > 0 {
		maxLines = atmosConfig.AI.MaxContextLines
	}

	for _, file := range stackFiles {
		relPath, _ := filepath.Rel(atmosConfig.BasePath, file)
		fmt.Fprintf(&context, "File: %s\n", relPath)
		context.WriteString("```yaml\n")

		content := formatFileContent(file, maxLines)
		context.WriteString(content)

		context.WriteString("\n```\n\n")
	}

	return context.String(), nil
}

// GatherStackContext reads stack configurations and returns them as context for AI.
// Every path redacts secrets before returning, so callers can send the result as is.
func GatherStackContext(atmosConfig *schema.AtmosConfiguration) (string, error) {
	defer perf.Track(atmosConfig, "ai.GatherStackContext")()

	// Try automatic context discovery first.
	if discoveredContext := gatherDiscoveredContext(atmosConfig); discoveredContext != "" {
		return redactContext(discoveredContext), nil
	}

	// Fallback to original stack file gathering.
	legacyContext, err := gatherLegacyStackContext(atmosConfig)
	if err != nil {
		return "", err
	}
	return redactContext(legacyContext), nil
}

// PromptForConsent asks the user for consent to send context to AI.
func PromptForConsent() (bool, error) {
	// Prompts require a TTY; fail loudly instead of silently defaulting to deny.
	if !terminal.New().IsTTY(terminal.Stdin) {
		return false, errUtils.ErrInteractiveNotAvailable
	}

	var consented bool
	confirm := uiutils.NewAtmosConfirm().
		Title("Send stack files to AI provider for analysis?").
		Description("This question may benefit from your stack configurations.").
		Affirmative("Yes").
		Negative("No").
		Value(&consented).
		WithTheme(uiutils.NewAtmosHuhTheme())

	if err := confirm.Run(); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return false, errUtils.ErrUserAborted
		}
		return false, fmt.Errorf("consent prompt failed: %w", err)
	}

	return consented, nil
}

// consentPrompt asks the user whether stack context may be sent. Tests replace it.
var consentPrompt = PromptForConsent

// ShouldSendContext reports whether stack context may be attached to an AI prompt.
//
// The ai.send_context setting turns sending on. ATMOS_AI_SEND_CONTEXT overrides it when the
// configuration is loaded. When ai.prompt_on_send is also set, the user must confirm each time.
// Without a terminal the confirmation cannot be shown, so nothing is sent and
// ErrInteractiveNotAvailable is returned for the caller to report.
func ShouldSendContext(atmosConfig *schema.AtmosConfiguration) (bool, error) {
	defer perf.Track(atmosConfig, "ai.ShouldSendContext")()

	if atmosConfig == nil || !atmosConfig.AI.SendContext {
		return false, nil
	}

	if !atmosConfig.AI.PromptOnSend {
		return true, nil
	}

	consent, err := consentPrompt()
	if err != nil {
		return false, err
	}
	return consent, nil
}

// secretRedaction is one pattern RedactSecrets replaces.
type secretRedaction struct {
	pattern     *regexp.Regexp
	replacement string
}

// secretRedactions are applied in order. Group references use the ${n} form so that a
// following underscore is not read as part of the group name.
var secretRedactions = []secretRedaction{
	// AWS Access Key ID (AKIA...).
	{regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{16}\b`), "${1}****************"},
	// GitHub Personal Access Token (classic and fine-grained).
	{regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr|github_pat)_[a-zA-Z0-9_]{36,}\b`), "${1}_****************"},
	// Complete private key block, from the BEGIN line through the END line.
	{
		regexp.MustCompile(`(?s)-----BEGIN (?:[A-Z ]+ )?PRIVATE KEY-----.*?-----END (?:[A-Z ]+ )?PRIVATE KEY-----`),
		"-----BEGIN *** PRIVATE KEY-----\n***MASKED***\n-----END *** PRIVATE KEY-----",
	},
	// Private Key Header, for a block whose END line is missing.
	{regexp.MustCompile(`-----BEGIN (?:[A-Z ]+ )?PRIVATE KEY-----`), "-----BEGIN *** PRIVATE KEY-----"},
}

// secretAssignment is the generic "password", "secret", "token" pattern for YAML/JSON (key: value).
// RedactSecrets applies it last, after JSON members inside flow collections are masked. The closing
// quote of a quoted key stays part of the key, so the replacement keeps JSON keys well formed. A
// YAML tag or anchor before the value (such as !!str) is masked with it, so a quoted value after
// one is matched through its closing quote, even across lines, including when the tag ends the
// key's line and the quoted value starts on the next. A tag with no value on its line masks only
// itself, and a key with no value matches nothing, so the next line, such as a sibling key, is
// kept. A value on the following lines is indented under the key, and redactBlockScalars masks it.
var secretAssignment = regexp.MustCompile(`(?i)((?:password|secret|token|api_key|access_key|secret_key)[A-Za-z0-9_.-]*["']?)\s*[:=][ \t]*(?:[!&]\S*[ \t]+)*(?:(?:[!&]\S*\s+)?(?:"(?:[^"\\]|\\.)*"|'(?:[^']|'')*')|[^"'\s][^\n]*|["'][^\n]*)`)

// RedactSecrets replaces sensitive information with a masked value.
func RedactSecrets(text string) string {
	defer perf.Track(nil, "ai.RedactSecrets")()

	redacted := redactBlockScalars(redactBracketedCollections(text))
	for _, r := range secretRedactions {
		redacted = r.pattern.ReplaceAllString(redacted, r.replacement)
	}
	redacted = redactFlowMembers(redacted)
	return secretAssignment.ReplaceAllString(redacted, `${1}: "***MASKED***"`)
}

// secretBlockScalarKey matches a YAML key that holds a secret and opens a block scalar (| or >),
// also when a tag or anchor (such as !!str or &pw) comes before the indicator. Group 1 is the key's
// indentation and group 2 is the key name.
var secretBlockScalarKey = regexp.MustCompile(`(?i)^([ \t]*)([^\s:#]*(?:password|secret|token|api_key|access_key|secret_key)[^\s:#]*)[ \t]*:[ \t]*(?:[!&][^\s]*[ \t]+)*[|>][-+0-9]*(?:[ \t]+#.*)?[ \t\r]*$`)

// secretPlainKey matches a YAML key that holds a secret and starts a plain (unquoted) scalar on its
// own line, also after a tag or anchor (such as !!str or &pw). A plain scalar can continue on the
// following lines that are indented deeper than the key. Group 1 is the key's indentation and
// group 2 the key name.
var secretPlainKey = regexp.MustCompile(`(?i)^([ \t]*)([^\s:#]*(?:password|secret|token|api_key|access_key|secret_key)[^\s:#]*)[ \t]*:[ \t]+(?:[!&][^\s]*[ \t]+)*[^\s"'|>\[{!&#<]`)

// secretHeredocKey matches an HCL key that holds a secret and opens a heredoc (<<EOT or <<-EOT).
// Group 1 is the key's indentation, group 2 the key name, and group 3 the heredoc delimiter.
var secretHeredocKey = regexp.MustCompile(`(?i)^([ \t]*)("?[^\s=:#"]*(?:password|secret|token|api_key|access_key|secret_key)[^\s=:#"]*"?)[ \t]*[=:][ \t]*<<-?([A-Za-z_][A-Za-z0-9_]*)[ \t\r]*$`)

// secretCollectionKey matches a YAML key that holds a secret and has no value on its own line,
// so a block mapping or sequence may follow. Group 1 is the key's indentation and group 2 the key name.
var secretCollectionKey = regexp.MustCompile(`(?i)^([ \t]*)([^\s:#]*(?:password|secret|token|api_key|access_key|secret_key)[^\s:#]*)[ \t]*:[ \t]*(?:#.*)?[ \t\r]*$`)

// maskedValue is the replacement for a secret value.
const maskedValue = `"***MASKED***"`

// maskedAssignment follows a key whose value is masked.
const maskedAssignment = ": " + maskedValue

// redactBlockScalars replaces the body of a multiline value that belongs to a secret field:
// a YAML block scalar, a YAML block mapping or sequence, or an HCL heredoc.
func redactBlockScalars(text string) string {
	lines := strings.Split(text, lineSeparator)
	starts := lineStarts(lines)
	scan := &syntaxScanner{text: text}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		// A key-like line inside a multiline quoted value is part of that value, not a key.
		if lineInsideQuote(scan, starts[i], lines[i]) {
			out = append(out, lines[i])
			continue
		}
		replacement, last, ok := maskMultilineValue(lines, i)
		if !ok {
			out = append(out, lines[i])
			continue
		}
		out = append(out, replacement)
		i = last
	}
	return strings.Join(out, lineSeparator)
}

// lineStarts returns the offset of each line in the text that lines was split from.
func lineStarts(lines []string) []int {
	starts := make([]int, len(lines))
	offset := 0
	for i, line := range lines {
		starts[i] = offset
		offset += len(line) + len(lineSeparator)
	}
	return starts
}

// lineInsideQuote reports whether the first non-blank character of line, which starts at offset
// start, lies inside a quoted scalar that opened on an earlier line or earlier on the same line.
// Lines must be queried in increasing order.
func lineInsideQuote(scan *syntaxScanner, start int, line string) bool {
	first := start + len(line) - len(strings.TrimLeft(line, " \t"))
	_, _, inside := scan.quotedAt(first)
	return inside
}

// maskMultilineValue reports whether lines[i] opens a multiline secret value. When it does, it
// returns the single replacement line and the index of the last line the value occupies.
func maskMultilineValue(lines []string, i int) (replacement string, last int, ok bool) {
	if match := secretBlockScalarKey.FindStringSubmatch(lines[i]); match != nil {
		return match[1] + match[2] + maskedAssignment, lastBodyLine(lines, i, match[1], false), true
	}
	if match := secretCollectionKey.FindStringSubmatch(lines[i]); match != nil {
		// A key with no body is an empty value, which the scalar patterns handle.
		if last = lastBodyLine(lines, i, match[1], true); last > i {
			return match[1] + match[2] + maskedAssignment, last, true
		}
		return "", 0, false
	}
	if match := secretHeredocKey.FindStringSubmatch(lines[i]); match != nil {
		return match[1] + match[2] + maskedAssignment, heredocEnd(lines, i, match[3]), true
	}
	if match := secretPlainKey.FindStringSubmatch(lines[i]); match != nil {
		// A single-line plain value is left to secretAssignment.
		if last = lastContinuationLine(lines, i, match[1]); last > i {
			return match[1] + match[2] + maskedAssignment, last, true
		}
	}
	return "", 0, false
}

// lastContinuationLine returns the index of the last non-blank line that continues the plain
// scalar starting at lines[i], or i when the scalar ends on its own line.
func lastContinuationLine(lines []string, i int, indent string) int {
	last := lastBodyLine(lines, i, indent, false)
	for last > i && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	return last
}

// lastBodyLine returns the index of the last line that belongs to the value opened at lines[i]:
// every following line that is blank or indented deeper than the key. With sequences set, a
// list item at the key's own indentation also belongs to the value, as YAML allows. A standalone
// comment line does not end the value at any indentation: the line after it decides.
func lastBodyLine(lines []string, i int, indent string, sequences bool) int {
	last := i
	for j := i + 1; j < len(lines); j++ {
		switch {
		case continuesBody(lines[j], indent, sequences):
			last = j
		case strings.HasPrefix(strings.TrimLeft(lines[j], " \t"), "#"):
			// A comment is kept only if a later line continues the value.
		default:
			return last
		}
	}
	return last
}

// continuesBody reports whether line is part of a value whose key has the given indentation.
func continuesBody(line, indent string, sequences bool) bool {
	if strings.TrimSpace(line) == "" || strings.HasPrefix(line, indent+" ") || strings.HasPrefix(line, indent+"\t") {
		return true
	}
	return sequences && (strings.HasPrefix(line, indent+"- ") || strings.TrimRight(line, "\r") == indent+"-")
}

// heredocEnd returns the index of the line that closes the heredoc opened at lines[i] with the
// given delimiter. An unterminated heredoc runs to the last line.
func heredocEnd(lines []string, i int, delimiter string) int {
	for i+1 < len(lines) {
		i++
		if strings.TrimSpace(lines[i]) == delimiter {
			break
		}
	}
	return i
}

// redactContext removes secrets from context before it is sent to an AI provider. The I/O
// masker covers registered secrets (for example, values of AWS_SECRET_ACCESS_KEY) and the
// built-in token patterns. RedactSecrets then covers secret-looking YAML/JSON fields.
func redactContext(text string) string {
	return RedactSecrets(iolib.MaskString(text))
}
