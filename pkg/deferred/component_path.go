package deferred

import (
	"slices"

	"github.com/cloudposse/atmos/pkg/perf"
)

// componentPathFields are the fields that decide where a component's files live. A templated
// `metadata.component` must be rendered even when a query asks for other fields, otherwise the
// component directory is resolved from the raw template string.
var componentPathFields = [][]string{
	{"component"},
	{"metadata", "component"},
	{"base_path"},
}

// IncludeComponentPathFields adds the fields that decide a component's directory to narrowed evaluation paths.
//
// Nil paths mean full evaluation and empty paths mean no evaluation; both are returned unchanged.
// The input slice is never modified.
func IncludeComponentPathFields(paths [][]string) [][]string {
	defer perf.Track(nil, "deferred.IncludeComponentPathFields")()

	if len(paths) == 0 {
		return paths
	}
	result := slices.Clone(paths)
	for _, field := range componentPathFields {
		if !slices.ContainsFunc(result, func(path []string) bool { return slices.Equal(path, field) }) {
			result = append(result, slices.Clone(field))
		}
	}
	return result
}
