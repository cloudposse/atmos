// Package commandtree connects the live Atmos command registry to the AI tools that
// describe the CLI (atmos_list_commands and atmos_command_help).
//
// pkg/ai/tools/atmos cannot import cmd/internal (Go's internal-package visibility rule
// restricts it to importers rooted at cmd/), so every command that registers those tools
// calls Install first to inject the provider.
package commandtree

import (
	"github.com/cloudposse/atmos/cmd/internal"
	atmosTools "github.com/cloudposse/atmos/pkg/ai/tools/atmos"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Install registers Nodes as the command tree provider for atmos_list_commands and
// atmos_command_help. The tree is snapshotted lazily, when a tool runs.
func Install() {
	atmosTools.SetCommandTreeProvider(Nodes)
}

// Nodes returns a snapshot of every top-level command in the command registry, with its
// registry group and subcommands.
func Nodes() []*atmosTools.CommandNode {
	defer perf.Track(nil, "commandtree.Nodes")()

	var roots []*atmosTools.CommandNode
	for group, providers := range internal.ListProviders() {
		for _, provider := range providers {
			if cmd := provider.GetCommand(); cmd != nil {
				roots = append(roots, atmosTools.NewCommandNodeFromCobra(cmd, group))
			}
		}
	}
	return roots
}
