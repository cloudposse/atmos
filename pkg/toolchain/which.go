package toolchain

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const versionSplit = "@"

// WhichExec prints the absolute path to the resolved tool binary for toolName (optionally with @version).
// Returns an error if the tool is not configured or not installed.
func WhichExec(toolName string) error {
	defer perf.Track(nil, "toolchain.WhichExec")()

	binaryPath, err := findBinaryPath(toolName)
	if err != nil {
		return err
	}
	return data.Writeln(binaryPath)
}

func findBinaryPath(toolNameFull string) (string, error) {
	// Extract tool name and version from input
	toolName := toolNameFull
	var version string
	if strings.Contains(toolName, versionSplit) {
		parts := strings.Split(toolNameFull, versionSplit)
		toolName = parts[0]
		version = parts[1]
	}

	if selection, err := ResolveInstalledSystem(context.Background(), GetAtmosConfig(), toolName, version); err != nil || selection != nil {
		if err != nil {
			return "", err
		}
		if !selection.Ready {
			return "", fmt.Errorf("%w: %s is not installed", ErrToolNotFound, toolName)
		}
		if selection.Binary == "" {
			return "", fmt.Errorf("%w: %s provides no executable; use toolchain packages status", ErrToolNotFound, toolName)
		}
		return selection.Binary, nil
	}

	// Look up the tool using the resolver, so aliases (e.g. "helm") match
	// entries stored under their canonical owner/repo key ("helm/helm") and
	// vice versa. The write side already canonicalizes for dedup — this keeps
	// the read side symmetric.
	config := GetAtmosConfig()
	installer := NewInstallerForConfig(config)
	offline := config != nil && config.Toolchain.EffectiveInstall() == schema.ToolchainInstallNever
	if version == "" {
		toolVersions, err := LoadToolVersions(GetToolVersionsFilePath())
		if err != nil {
			return "", fmt.Errorf("failed to load .tool-versions file: %w", err)
		}
		resolver := installer.GetResolver()
		if offline {
			resolver = installedNameResolver{installer}
		}
		_, defaultVersion, found := LookupToolVersion(toolName, toolVersions, resolver)
		if !found {
			return "", fmt.Errorf("%w: tool '%s' not configured in .tool-versions", ErrToolNotFound, toolName)
		}
		// The first declared version is the default; explicit versions need no manifest.
		version = defaultVersion
	}

	// Bind the original selector after choosing the version so backend and registry preferences survive alias lookup.
	var owner, repo string
	var err error
	if offline {
		owner, repo, err = installer.ResolveInstalledIdentity(toolName, version)
	} else {
		installer, owner, repo, err = installer.BindToolSpec(toolName, version)
	}
	if err != nil {
		return "", fmt.Errorf("failed to resolve tool '%s': %w", toolName, err)
	}

	binaryPath, err := installer.FindBinaryPath(owner, repo, version)
	if errors.Is(err, ErrToolNotFound) {
		return "", fmt.Errorf("%w: tool '%s' is configured but not installed", err, toolName)
	}
	return binaryPath, err
}

type installedNameResolver struct{ installer *Installer }

func (r installedNameResolver) Resolve(name string) (string, string, error) {
	defer perf.Track(nil, "toolchain.installedNameResolver.Resolve")()

	return r.installer.ResolveInstalledIdentity(name, "")
}
