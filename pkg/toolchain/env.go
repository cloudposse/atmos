package toolchain

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/ui"
)

const (
	// SingleQuote is used for shell escaping.
	singleQuote = "'"
	// SingleQuoteEscaped is the escaped form for single-quoted shell strings.
	singleQuoteEscaped = "'\\''"

	// Output format names, shared by the emit/format switch statements below.
	formatBash       = "bash"
	formatFish       = "fish"
	formatPowershell = "powershell"
	formatDotenv     = "dotenv"
)

// EmitEnv outputs the PATH entries for installed toolchain binaries in shell-specific format.
// The format parameter specifies the output format (bash, fish, powershell, json, dotenv, github),
// relativeFlag uses relative paths instead of absolute, and outputPath optionally writes to a file.
func EmitEnv(format string, relativeFlag bool, outputPath string) error {
	defer perf.Track(nil, "toolchain.EmitEnv")()

	installer := NewInstaller()
	proxyEnv, err := PrepareProxyEnvironment(GetAtmosConfig())
	if err != nil {
		return err
	}

	// Read tool-versions file from the configured path.
	toolVersions, err := LoadToolVersions(GetToolVersionsFilePath())
	if err != nil {
		if os.IsNotExist(err) {
			return errUtils.Build(ErrToolNotFound).
				WithExplanation("no tools configured in tool-versions file").
				WithHint("Run 'atmos toolchain add <tool@version>' to add tools to .tool-versions").
				Err()
		}
		return fmt.Errorf("%w: reading %s: %w", ErrFileOperation, GetToolVersionsFilePath(), err)
	}

	if len(toolVersions.Tools) == 0 {
		return errUtils.Build(ErrToolNotFound).
			WithExplanation("no tools found in .tool-versions file").
			WithHint("Run 'atmos toolchain add <tool@version>' to add tools to .tool-versions").
			Err()
	}

	// Build PATH entries for each tool using the helper from path_helpers.go.
	pathEntries, toolPaths, err := buildPathEntries(toolVersions, installer, relativeFlag)
	if err != nil && proxyEnv.Path == "" {
		return err
	}
	if proxyEnv.Path != "" {
		pathEntries = append([]string{proxyEnv.Path}, pathEntries...)
	}

	// Get current PATH and construct the final PATH value.
	currentPath := getCurrentPath()
	finalPath := constructFinalPath(pathEntries, currentPath)

	// Output based on the requested format.
	paths := envPathResult{ToolPaths: toolPaths, PathEntries: pathEntries, FinalPath: finalPath}
	return emitEnvOutput(paths, format, outputPath, proxyEnv)
}

// envPathResult bundles the artifacts of building PATH entries (the per-tool
// paths, the raw entries, and the constructed final PATH string) so they can
// be threaded through the emit/format helpers as a single argument.
type envPathResult struct {
	ToolPaths   []ToolPath
	PathEntries []string
	FinalPath   string
}

// emitEnvOutput outputs environment variables in the requested format.
func emitEnvOutput(paths envPathResult, format, outputPath string, proxyEnv ProxyEnvironment) error {
	// If outputPath is specified, append to file instead of stdout.
	if outputPath != "" {
		return appendToFile(outputPath, format, paths.PathEntries, paths.FinalPath, proxyEnv)
	}

	if err := emitFormat(format, paths, proxyEnv); err != nil {
		return err
	}

	// emitProxyExports is a no-op for the json/github formats (they carry any
	// proxy context in their own output, see emitJSONPath/formatProxyExports),
	// so it is always safe to call after emitFormat.
	return emitProxyExports(format, proxyEnv)
}

// emitFormat writes the environment output for format to stdout, dispatching
// to the shell-specific emitter (or the JSON/GitHub Actions emitters).
func emitFormat(format string, paths envPathResult, proxyEnv ProxyEnvironment) error {
	switch format {
	case "json":
		return emitJSONPath(paths.ToolPaths, paths.FinalPath, proxyEnv)
	case "github":
		return emitGitHubEnv(paths.PathEntries)
	case formatDotenv:
		return emitDotenvEnv(paths.FinalPath)
	case formatFish:
		return emitFishEnv(paths.FinalPath)
	case formatPowershell:
		return emitPowershellEnv(paths.FinalPath)
	default:
		// formatBash and any unrecognized format fall back to bash export syntax.
		return emitBashEnv(paths.FinalPath)
	}
}

// emitGitHubEnv outputs paths in GitHub Actions GITHUB_PATH format.
// Per GitHub docs: each directory on its own line, appended to $GITHUB_PATH.
// Does NOT include the current PATH - just the tool directories to add.
func emitGitHubEnv(pathEntries []string) error {
	return data.Write(formatGitHubContent(pathEntries))
}

// formatContentForFile generates the content string for a given format.
func formatContentForFile(format string, pathEntries []string, finalPath string, proxyEnvs ...ProxyEnvironment) string {
	proxyEnv := optionalProxyEnvironment(proxyEnvs)
	switch format {
	case "github":
		return formatGitHubContent(pathEntries)
	case formatBash:
		return formatBashContent(finalPath) + formatProxyExports(formatBash, proxyEnv)
	case formatDotenv:
		return formatDotenvContent(finalPath) + formatProxyExports(formatDotenv, proxyEnv)
	case formatFish:
		return formatFishContent(finalPath) + formatProxyExports(formatFish, proxyEnv)
	case formatPowershell:
		return formatPowershellContent(finalPath) + formatProxyExports(formatPowershell, proxyEnv)
	case "json":
		// Use json.Marshal for proper escaping of special characters.
		jsonData := map[string]string{"final_path": finalPath}
		bytes, err := json.Marshal(jsonData)
		if err != nil {
			// Fallback to simple format if marshaling fails (shouldn't happen for strings).
			return fmt.Sprintf(`{"final_path":"%s"}`+"\n", finalPath)
		}
		return string(bytes) + "\n"
	default:
		return formatBashContent(finalPath) + formatProxyExports(formatBash, proxyEnv)
	}
}

func formatGitHubContent(pathEntries []string) string {
	var sb strings.Builder
	// The Actions runner prepends each line. Write the highest-priority directory last.
	for _, p := range slices.Backward(pathEntries) {
		sb.WriteString(p)
		sb.WriteString("\n")
	}
	return sb.String()
}

func formatBashContent(finalPath string) string {
	safe := strings.ReplaceAll(finalPath, singleQuote, singleQuoteEscaped)
	return fmt.Sprintf("export PATH='%s'\n", safe)
}

func formatDotenvContent(finalPath string) string {
	safe := strings.ReplaceAll(finalPath, singleQuote, singleQuoteEscaped)
	return fmt.Sprintf("PATH='%s'\n", safe)
}

func formatFishContent(finalPath string) string {
	paths := strings.Split(finalPath, string(os.PathListSeparator))
	var escapedPaths []string
	for _, p := range paths {
		escaped := strings.ReplaceAll(p, singleQuote, "\\'")
		escapedPaths = append(escapedPaths, fmt.Sprintf("'%s'", escaped))
	}
	return fmt.Sprintf("set -gx PATH %s\n", strings.Join(escapedPaths, " "))
}

func formatPowershellContent(finalPath string) string {
	safe := strings.ReplaceAll(finalPath, "\"", "`\"")
	safe = strings.ReplaceAll(safe, "$", "`$")
	return fmt.Sprintf("$env:PATH = \"%s\"\n", safe)
}

// appendToFile appends the environment output to a file (append mode).
func appendToFile(outputPath, format string, pathEntries []string, finalPath string, proxyEnvs ...ProxyEnvironment) error {
	proxyEnv := optionalProxyEnvironment(proxyEnvs)
	content := formatContentForFile(format, pathEntries, finalPath, proxyEnv)

	f, err := os.OpenFile(outputPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, defaultFileWritePermissions)
	if err != nil {
		return fmt.Errorf("failed to open file %s: %w", outputPath, err)
	}
	defer f.Close()

	if _, err := f.WriteString(content); err != nil {
		return fmt.Errorf("failed to write to file %s: %w", outputPath, err)
	}

	ui.Successf("Appended PATH to %s", outputPath)
	return nil
}

// emitBashEnv outputs PATH as bash/zsh export statement.
func emitBashEnv(finalPath string) error {
	// Escape single quotes for safe single-quoted shell literals: ' -> '\''
	safe := strings.ReplaceAll(finalPath, singleQuote, singleQuoteEscaped)
	return data.Writef("export PATH='%s'\n", safe)
}

// emitDotenvEnv outputs PATH in .env format.
func emitDotenvEnv(finalPath string) error {
	// Use the same safe single-quoted escaping as bash output.
	safe := strings.ReplaceAll(finalPath, singleQuote, singleQuoteEscaped)
	return data.Writef("PATH='%s'\n", safe)
}

// emitFishEnv outputs PATH as fish shell set command.
func emitFishEnv(finalPath string) error {
	// Fish uses space-separated paths, not colon-separated.
	// Convert platform-specific separator to spaces.
	paths := strings.Split(finalPath, string(os.PathListSeparator))
	// Escape single quotes for fish: ' -> \'
	var escapedPaths []string
	for _, p := range paths {
		escaped := strings.ReplaceAll(p, singleQuote, "\\'")
		escapedPaths = append(escapedPaths, fmt.Sprintf("'%s'", escaped))
	}
	return data.Writef("set -gx PATH %s\n", strings.Join(escapedPaths, " "))
}

// emitPowershellEnv outputs PATH as PowerShell $env: assignment.
func emitPowershellEnv(finalPath string) error {
	// PowerShell uses semicolon as path separator on Windows, but we use platform-specific.
	// Escape double quotes and dollar signs for PowerShell strings.
	safe := strings.ReplaceAll(finalPath, "\"", "`\"")
	safe = strings.ReplaceAll(safe, "$", "`$")
	return data.Writef("$env:PATH = \"%s\"\n", safe)
}

// emitJSONPath outputs PATH and tool information in JSON format.
func emitJSONPath(toolPaths []ToolPath, finalPath string, proxyEnvs ...ProxyEnvironment) error {
	proxyEnv := optionalProxyEnvironment(proxyEnvs)
	output := struct {
		Tools     []ToolPath        `json:"tools"`
		FinalPath string            `json:"final_path"`
		Count     int               `json:"count"`
		Proxy     *ProxyEnvironment `json:"proxy,omitempty"`
	}{
		Tools:     toolPaths,
		FinalPath: finalPath,
		Count:     len(toolPaths),
	}
	if proxyEnv.Path != "" {
		output.Proxy = &proxyEnv
	}
	return data.WriteJSON(output)
}

func emitProxyExports(format string, proxyEnv ProxyEnvironment) error {
	if proxyEnv.Path == "" {
		return nil
	}
	return data.Writef("%s", formatProxyExports(format, proxyEnv))
}

func formatProxyExports(format string, proxyEnv ProxyEnvironment) string {
	if proxyEnv.Path == "" || format == "github" || format == "json" {
		return ""
	}
	var builder strings.Builder
	variables := proxyEnv.Variables()
	for _, key := range []string{ProxyConfigPathEnv, ProxyVersionsFileEnv, ProxyInstallPathEnv} {
		value := variables[key]
		if value == "" {
			continue
		}
		switch format {
		case formatFish:
			fmt.Fprintf(&builder, "set -gx %s '%s'\n", key, strings.ReplaceAll(value, singleQuote, "\\'"))
		case formatPowershell:
			fmt.Fprintf(&builder, "$env:%s = \"%s\"\n", key, strings.ReplaceAll(value, "\"", "`\""))
		case formatDotenv:
			fmt.Fprintf(&builder, "%s='%s'\n", key, strings.ReplaceAll(value, singleQuote, singleQuoteEscaped))
		default:
			fmt.Fprintf(&builder, "export %s='%s'\n", key, strings.ReplaceAll(value, singleQuote, singleQuoteEscaped))
		}
	}
	return builder.String()
}

func optionalProxyEnvironment(proxyEnvs []ProxyEnvironment) ProxyEnvironment {
	if len(proxyEnvs) == 0 {
		return ProxyEnvironment{}
	}
	return proxyEnvs[0]
}
