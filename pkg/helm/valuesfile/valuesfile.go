// Package valuesfile resolves the paths of local chart and values file references of native
// Helm components. Both the Helm runtime and `describe affected` use it, so a values file is
// read from the same path that change detection watches.
package valuesfile

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
)

// Resolve returns the path Atmos reads for a local chart or values file reference of a
// native Helm component.
//
//   - An empty reference, an empty component path, or an absolute reference is returned unchanged.
//   - A reference that starts with "." (such as "./values.yaml" or "../shared/values.yaml"), or
//     that exists on disk relative to componentPath, resolves against componentPath.
//   - Any other reference is returned unchanged, so it resolves against the current working
//     directory (repository references such as "bitnami/nginx" also pass through this way).
func Resolve(ref, componentPath string) string {
	defer perf.Track(nil, "valuesfile.Resolve")()

	if ref == "" || componentPath == "" || filepath.IsAbs(ref) {
		return ref
	}
	if strings.HasPrefix(ref, ".") || existsRelative(componentPath, ref) {
		return filepath.Join(componentPath, ref)
	}
	return ref
}

func existsRelative(base, ref string) bool {
	_, err := os.Stat(filepath.Join(base, ref))
	return err == nil
}
