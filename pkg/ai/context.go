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
	// JSON null, number, and boolean members. Only a double-quoted key followed by a colon counts as
	// a JSON member. The value stops at the JSON value boundary (a comma that ends the member, or a
	// closing bracket followed by another boundary or the end of the line) so sibling fields on the
	// same line are kept. A value with more text after it, such as the YAML scalars "123, extra words"
	// and "123}tail", is left to the pattern below.
	{
		regexp.MustCompile(`(?im)((?:password|secret|token|api_key|access_key|secret_key)[A-Za-z0-9_.-]*")[ \t]*:[ \t]*(?:null|true|false|-?[0-9][0-9.eE+-]*)([ \t]*(?:,[ \t]*(?:\r?$|")|[}\]][ \t]*(?:[,}\]]|\r?$)))`),
		`${1}: "***MASKED***"${2}`,
	},
	// Generic "password", "secret", "token" in YAML/JSON (key: value). The closing quote of a quoted
	// key stays part of the key, so the replacement keeps JSON keys well formed.
	{
		regexp.MustCompile(`(?i)((?:password|secret|token|api_key|access_key|secret_key)[A-Za-z0-9_.-]*["']?)\s*[:=]\s*(?:"(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|[^"'\s][^\n]*|["'][^\n]*)`),
		`${1}: "***MASKED***"`,
	},
}

// RedactSecrets replaces sensitive information with a masked value.
func RedactSecrets(text string) string {
	defer perf.Track(nil, "ai.RedactSecrets")()

	redacted := redactBlockScalars(redactBracketedCollections(text))
	for _, r := range secretRedactions {
		redacted = r.pattern.ReplaceAllString(redacted, r.replacement)
	}
	return redacted
}

// secretBlockScalarKey matches a YAML key that holds a secret and opens a block scalar (| or >).
// Group 1 is the key's indentation and group 2 is the key name.
var secretBlockScalarKey = regexp.MustCompile(`(?i)^([ \t]*)([^\s:#]*(?:password|secret|token|api_key|access_key|secret_key)[^\s:#]*)[ \t]*:[ \t]*[|>][-+0-9]*(?:[ \t]+#.*)?[ \t\r]*$`)

// secretHeredocKey matches an HCL key that holds a secret and opens a heredoc (<<EOT or <<-EOT).
// Group 1 is the key's indentation, group 2 the key name, and group 3 the heredoc delimiter.
var secretHeredocKey = regexp.MustCompile(`(?i)^([ \t]*)("?[^\s=:#"]*(?:password|secret|token|api_key|access_key|secret_key)[^\s=:#"]*"?)[ \t]*[=:][ \t]*<<-?([A-Za-z_][A-Za-z0-9_]*)[ \t\r]*$`)

// secretCollectionKey matches a YAML key that holds a secret and has no value on its own line,
// so a block mapping or sequence may follow. Group 1 is the key's indentation and group 2 the key name.
var secretCollectionKey = regexp.MustCompile(`(?i)^([ \t]*)([^\s:#]*(?:password|secret|token|api_key|access_key|secret_key)[^\s:#]*)[ \t]*:[ \t]*(?:#.*)?[ \t\r]*$`)

// secretBracketKey matches a key that holds a secret and opens a JSON or flow collection ([ or {).
// The match includes any quotes around the key and ends right after the opening bracket.
// Group 1 is the key.
var secretBracketKey = regexp.MustCompile(`(?i)(["']?[A-Za-z0-9_.-]*(?:password|secret|token|api_key|access_key|secret_key)[A-Za-z0-9_.-]*["']?)[ \t]*[:=][ \t\r\n]*[\[{]`)

// maskedValue is the replacement for a secret value.
const maskedValue = `"***MASKED***"`

// redactBracketedCollections replaces a JSON or flow collection ([...] or {...}) that is the value
// of a secret key, through its matching closing bracket, even when it spans several lines. An
// unterminated collection is masked to the end of the text.
func redactBracketedCollections(text string) string {
	var out strings.Builder
	pos := 0
	for {
		start, open, ok := nextSecretCollection(text, pos)
		if !ok {
			break
		}
		key := strings.TrimRight(text[start:open], " \t\r\n:=")
		out.WriteString(text[pos:start])
		out.WriteString(key + ": " + maskedValue)
		pos = matchingBracketEnd(text, open)
	}
	out.WriteString(text[pos:])
	return out.String()
}

// nextSecretCollection finds the next secret key at or after pos whose value is a bracketed
// collection. It returns the start of the key and the index of the opening bracket. Text inside a
// quoted scalar, such as a password that contains "token: [", is not a key and is skipped, so the
// scalar patterns can mask the whole value.
func nextSecretCollection(text string, pos int) (start, open int, ok bool) {
	for {
		loc := secretBracketKey.FindStringSubmatchIndex(text[pos:])
		if loc == nil {
			return 0, 0, false
		}
		keyEnd := pos + loc[3]
		start, open = pos+loc[0], pos+loc[1]-1
		quoteOpen, quoteClose, inside := quotedScalarAround(text, start)
		if !inside {
			return start, open, true
		}
		// The match is the end of a quoted key that contains a space, such as "db password".
		if quoteClose == keyEnd-1 {
			return quoteOpen, open, true
		}
		pos = quoteClose + 1
	}
}

// quotedScalarAround reports whether text[pos] lies inside a quoted scalar that opens earlier on
// the same line, and returns the indexes of its opening and closing quotes. A quote that is not
// closed on its line is ignored, so a stray apostrophe cannot hide the rest of the text.
func quotedScalarAround(text string, pos int) (open, closing int, ok bool) {
	for i := strings.LastIndexByte(text[:pos], '\n') + 1; i < pos; i++ {
		if !opensQuotedScalar(text, i) {
			continue
		}
		end := closingQuote(text, i)
		if end == len(text) || strings.IndexByte(text[i:end], '\n') >= 0 {
			return 0, 0, false
		}
		if end >= pos {
			return i, end, true
		}
		i = end
	}
	return 0, 0, false
}

// opensQuotedScalar reports whether text[i] is a quote that starts a quoted scalar: a double or
// single quote at the start of the text or after whitespace or one of [ { , :. A quote inside a
// word, such as the apostrophe in "it's", is part of a plain scalar.
func opensQuotedScalar(text string, i int) bool {
	if text[i] != '"' && text[i] != '\'' {
		return false
	}
	return i == 0 || strings.IndexByte(" \t\r\n[{,:", text[i-1]) >= 0
}

// matchingBracketEnd returns the index just past the bracket that closes the one at text[open].
// Brackets inside double- or single-quoted scalars are ignored. It returns len(text) when nothing
// closes it.
func matchingBracketEnd(text string, open int) int {
	depth := 0
	for i := open; i < len(text); i++ {
		switch {
		case opensQuotedScalar(text, i):
			i = closingQuote(text, i)
		case text[i] == '[' || text[i] == '{':
			depth++
		case text[i] == ']' || text[i] == '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(text)
}

// closingQuote returns the index of the quote that closes the scalar opened at text[open]. In a
// double-quoted scalar a backslash escapes the next character. In a single-quoted scalar two
// single quotes (”) stand for one quote. It returns len(text) when the scalar is not closed.
func closingQuote(text string, open int) int {
	quote := text[open]
	for i := open + 1; i < len(text); i++ {
		switch {
		case quote == '"' && text[i] == '\\':
			i++
		case text[i] != quote:
		case quote == '\'' && i+1 < len(text) && text[i+1] == '\'':
			i++
		default:
			return i
		}
	}
	return len(text)
}

// redactBlockScalars replaces the body of a multiline value that belongs to a secret field:
// a YAML block scalar, a YAML block mapping or sequence, or an HCL heredoc.
func redactBlockScalars(text string) string {
	lines := strings.Split(text, lineSeparator)
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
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

// maskMultilineValue reports whether lines[i] opens a multiline secret value. When it does, it
// returns the single replacement line and the index of the last line the value occupies.
func maskMultilineValue(lines []string, i int) (replacement string, last int, ok bool) {
	if match := secretBlockScalarKey.FindStringSubmatch(lines[i]); match != nil {
		return match[1] + match[2] + ": " + maskedValue, lastBodyLine(lines, i, match[1], false), true
	}
	if match := secretCollectionKey.FindStringSubmatch(lines[i]); match != nil {
		// A key with no body is an empty value, which the scalar patterns handle.
		if last = lastBodyLine(lines, i, match[1], true); last > i {
			return match[1] + match[2] + ": " + maskedValue, last, true
		}
		return "", 0, false
	}
	if match := secretHeredocKey.FindStringSubmatch(lines[i]); match != nil {
		return match[1] + match[2] + ": " + maskedValue, heredocEnd(lines, i, match[3]), true
	}
	return "", 0, false
}

// lastBodyLine returns the index of the last line that belongs to the value opened at lines[i]:
// every following line that is blank or indented deeper than the key. With sequences set, a
// list item at the key's own indentation also belongs to the value, as YAML allows.
func lastBodyLine(lines []string, i int, indent string, sequences bool) int {
	for i+1 < len(lines) && continuesBody(lines[i+1], indent, sequences) {
		i++
	}
	return i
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
