package registry

import (
	"cmp"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
)

// RankAndPage places exact names ahead of exact aliases or backend IDs, then
// partial matches. Stable sorting retains provider priority for ties.
func (c SearchConfig) RankAndPage(results []*Tool, query string) []*Tool {
	defer perf.Track(nil, "registry.SearchConfig.RankAndPage")()
	if query != "" {
		slices.SortStableFunc(results, func(a, b *Tool) int {
			return cmp.Compare(searchRank(a, query), searchRank(b, query))
		})
	}
	results = results[min(max(0, c.Offset), len(results)):]
	if c.Limit > 0 && c.Limit < len(results) {
		return results[:c.Limit]
	}
	return results
}

func searchRank(tool *Tool, query string) int {
	const (
		exactName = iota
		exactAlias
		partial
	)
	name := tool.Name
	if name == "" {
		name = tool.RepoName
	}
	if strings.EqualFold(name, query) || strings.EqualFold(tool.Locator, query) {
		return exactName
	}
	if strings.EqualFold(tool.RepoName, query) || strings.EqualFold(tool.RepoOwner+"/"+tool.RepoName, query) || strings.EqualFold(tool.Backend, query) {
		return exactAlias
	}
	for _, name := range tool.searchAliases {
		if strings.EqualFold(name, query) {
			return exactAlias
		}
	}
	return partial
}
