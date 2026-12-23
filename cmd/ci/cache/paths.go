package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	cachepkg "github.com/cloudposse/atmos/pkg/ci/cache"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/flags"
	ghactions "github.com/cloudposse/atmos/pkg/github/actions"
)

// formatGitHub is the default output format: append key/path/restore-keys to
// $GITHUB_OUTPUT for a following actions/cache step, and — when $GITHUB_ENV
// is set — also as ATMOS_CACHE_* job-level env vars for a nested composite's
// post step (see emitGitHubCachePaths).
const formatGitHub = "github"

var cachePathsParser *flags.StandardParser

// cachePathsCmd prints the resolved cache key, paths, and restore-keys so they
// can be fed to a cache mechanism (e.g. GitHub's actions/cache). It needs no CI
// provider/runtime token — only the resolved ci.cache configuration.
var cachePathsCmd = &cobra.Command{
	Use:   "paths",
	Short: "Print the cache key and paths (for use with actions/cache)",
	Long: `Print the resolved cache key, paths, and restore-keys.

This lets a native cache (such as GitHub's actions/cache) do the storage while
Atmos supplies what to cache from your ci.cache configuration. It requires no CI
provider or runtime token, so it works on any OS/CI.

With --format=github the values are written to $GITHUB_OUTPUT (key, path,
restore-keys) so a following actions/cache step can reference them as step
outputs. When $GITHUB_ENV is also set, the same values are written there as
ATMOS_CACHE_KEY/ATMOS_CACHE_PATH/ATMOS_CACHE_RESTORE_KEYS, for a consumer
that can't see this step's outputs directly (e.g. a nested composite
action's own post step).`,
	Args: cobra.NoArgs,
	RunE: runCachePaths,
}

// cachePathsData is the structured form used for json/yaml output.
type cachePathsData struct {
	Key          string   `json:"key" yaml:"key"`
	Paths        []string `json:"paths" yaml:"paths"`
	ExcludePaths []string `json:"exclude_paths,omitempty" yaml:"exclude_paths,omitempty"`
	RestoreKeys  []string `json:"restore_keys" yaml:"restore_keys"`
}

func runCachePaths(cmd *cobra.Command, _ []string) error {
	v := viper.GetViper()
	if err := cachePathsParser.BindFlagsToViper(cmd, v); err != nil {
		return err
	}

	formatStr := v.GetString("format")
	if formatStr == "" {
		formatStr = formatGitHub
	}

	resolved, err := resolveCacheConfig(cmd, cacheOverrides{
		key:   v.GetString(fieldKey),
		root:  v.GetString("root"),
		paths: v.GetStringSlice("path"),
	})
	if err != nil {
		return err
	}

	paths := cacheResolvedPaths(resolved)
	excludes := cacheResolvedExcludes(resolved)
	return emitCachePaths(formatStr, resolved, paths, excludes)
}

// cacheResolvedPaths returns the absolute paths a cache should store: the whole
// cache root when no includes are configured, otherwise each include resolved
// against the root.
func cacheResolvedPaths(cfg *cachepkg.Config) []string {
	if len(cfg.Includes) == 0 {
		return []string{cfg.Root}
	}
	out := make([]string, 0, len(cfg.Includes))
	for _, inc := range cfg.Includes {
		out = append(out, filepath.Join(cfg.Root, inc))
	}
	return out
}

// cacheResolvedExcludes returns the absolute directories that must never be
// cached: the default exclusions plus the Terraform registry cache certificate
// directory at its configured location when it lies under the cache root.
func cacheResolvedExcludes(cfg *cachepkg.Config) []string {
	excludes := cfg.ExcludedPaths()
	out := make([]string, 0, len(excludes))
	for _, ex := range excludes {
		out = append(out, filepath.Join(cfg.Root, ex))
	}
	return out
}

// githubGlobLines renders paths/excludes as actions/cache-compatible glob
// lines for the `path:` input, pairing include/exclude patterns at the same
// wildcard depth. @actions/glob (which actions/cache uses to resolve `path:`)
// only honors a `!`-prefixed exclusion of a subdirectory when the paired
// include is also a wildcard pattern at the same depth — a bare directory
// include makes actions/cache use implicitDescendants:false, under which the
// exclusion silently matches nothing (see the still-open
// https://github.com/actions/toolkit/issues/713). Suffixing both include and
// exclude with "/**" is the documented workaround.
func githubGlobLines(paths, excludes []string) []string {
	lines := make([]string, 0, len(paths)+len(excludes))
	for _, p := range paths {
		lines = append(lines, filepath.ToSlash(filepath.Join(p, "**")))
	}
	for _, ex := range excludes {
		lines = append(lines, "!"+filepath.ToSlash(filepath.Join(ex, "**")))
	}
	return lines
}

// emitGitHubCachePaths writes key/path/restore-keys as $GITHUB_OUTPUT step
// outputs (for a same-job actions/cache step to reference), and — whenever
// $GITHUB_ENV is set — also as ATMOS_CACHE_* job-level env vars. Both are
// needed when this command runs inside actions/cache: a post step of a
// composite action nested inside another composite can't see the outer
// step's steps.*.outputs (actions/runner#2800), but it can see the job env,
// so actions/cache's own save/restore steps read the env vars instead.
// Both destinations use pkg/env's GitHub Actions formatter, which already
// picks a collision-safe delimiter for multiline values — callers don't
// hand-roll that themselves.
func emitGitHubCachePaths(cfg *cachepkg.Config, paths, excludes []string) error {
	if cfg.Key == "" {
		return errUtils.Build(errUtils.ErrCacheKeyRequired).
			WithExplanation("Atmos cache metadata did not include a cache key").
			WithHint("Check your ci.cache configuration and the toolchain lockfile it derives the key from").
			Err()
	}
	pathValue := strings.Join(githubGlobLines(paths, excludes), "\n")
	if pathValue == "" {
		return errUtils.Build(errUtils.ErrCachePathsRequired).
			WithExplanation("Atmos cache metadata did not include any cache paths").
			WithHint("Check your ci.cache configuration").
			Err()
	}
	restoreKeysValue := strings.Join(cfg.RestoreKeys, "\n")

	// key, path (multiline), restore-keys (multiline) → $GITHUB_OUTPUT
	// (heredoc handled by pkg/env); falls back to stdout when not in CI.
	if err := env.Output(map[string]string{
		"key":          cfg.Key,
		"path":         pathValue,
		"restore-keys": restoreKeysValue,
	}, formatGitHub, ghactions.GetOutputPath()); err != nil {
		return err
	}

	if envPath := ghactions.GetEnvPath(); envPath != "" {
		if err := env.Output(map[string]string{
			"ATMOS_CACHE_KEY":          cfg.Key,
			"ATMOS_CACHE_PATH":         pathValue,
			"ATMOS_CACHE_RESTORE_KEYS": restoreKeysValue,
		}, formatGitHub, envPath); err != nil {
			return fmt.Errorf("write cache metadata to GITHUB_ENV: %w", err)
		}
	}
	return nil
}

// emitCachePaths renders the key/paths/restore-keys in the requested format.
func emitCachePaths(formatStr string, cfg *cachepkg.Config, paths []string, excludes []string) error {
	switch formatStr {
	case formatGitHub:
		return emitGitHubCachePaths(cfg, paths, excludes)
	case "env":
		return env.Output(map[string]string{
			"ATMOS_CI_CACHE_KEY":           cfg.Key,
			"ATMOS_CI_CACHE_PATHS":         strings.Join(paths, string(os.PathListSeparator)),
			"ATMOS_CI_CACHE_EXCLUDE_PATHS": strings.Join(excludes, string(os.PathListSeparator)),
			"ATMOS_CI_CACHE_RESTORE_KEYS":  strings.Join(cfg.RestoreKeys, "\n"),
		}, "env", "")
	case "json":
		return data.WriteJSON(cachePathsData{Key: cfg.Key, Paths: paths, ExcludePaths: excludes, RestoreKeys: cfg.RestoreKeys})
	case "yaml":
		return data.WriteYAML(cachePathsData{Key: cfg.Key, Paths: paths, ExcludePaths: excludes, RestoreKeys: cfg.RestoreKeys})
	default:
		return errUtils.Build(errUtils.ErrInvalidFormat).
			WithExplanationf("unsupported format: %s", formatStr).
			WithHint("Use one of: github, json, yaml, env").
			Err()
	}
}

func init() {
	cachePathsParser = flags.NewStandardParser(
		flags.WithStringFlag(fieldKey, "k", "", "Exact cache key (defaults to a key derived from the toolchain lockfile)"),
		flags.WithStringSliceFlag("path", "p", nil, "Root-relative subpaths (defaults to the entire cache root)"),
		flags.WithStringFlag("root", "", "", "Override the cache root directory"),
		flags.WithStringFlag("format", "", formatGitHub, "Output format: github, json, yaml, env"),
		flags.WithEnvVars(fieldKey, "ATMOS_CI_CACHE_KEY"),
		flags.WithEnvVars("path", "ATMOS_CI_CACHE_PATHS"),
		flags.WithEnvVars("root", "ATMOS_CI_CACHE_ROOT"),
		flags.WithEnvVars("format", "ATMOS_CI_CACHE_FORMAT"),
	)
	cachePathsParser.RegisterFlags(cachePathsCmd)
	if err := cachePathsParser.BindToViper(viper.GetViper()); err != nil {
		panic(fmt.Sprintf("failed to bind cache paths flags: %v", err))
	}
	internal.RegisterCommandMetadata(
		cachePathsCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/ci/cache/paths"),
	)
}
