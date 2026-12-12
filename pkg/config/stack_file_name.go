package config

import (
	"path/filepath"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// StackFileName returns the name under which the stack processor stores the stack config of
// filePath: the path relative to stacksBasePath (or to the file's directory when the base path
// is empty) without the .yaml or .yml extension.
func StackFileName(stacksBasePath, filePath string) string {
	defer perf.Track(nil, "config.StackFileName")()

	stackBasePath := stacksBasePath
	if len(stackBasePath) < 1 {
		stackBasePath = filepath.Dir(filePath)
	}
	return strings.TrimSuffix(
		strings.TrimSuffix(
			u.TrimBasePathFromPath(stackBasePath+"/", filePath),
			u.DefaultStackConfigFileExtension,
		),
		".yml",
	)
}
