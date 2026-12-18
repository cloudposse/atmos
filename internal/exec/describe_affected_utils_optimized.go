package exec

import (
	"path/filepath"
	"sync/atomic"

	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// isComponentFolderChangedIndexed checks if the component folder changed using the indexed files.
// This is an optimized version that only checks relevant files.
// Now with pattern caching for additional improvement.
func isComponentFolderChangedIndexed(
	component string,
	componentType string,
	atmosConfig *schema.AtmosConfiguration,
	filesIndex *changedFilesIndex,
	patternCache *componentPathPatternCache,
) (bool, error) {
	// Get cached pattern.
	componentPathPattern, err := patternCache.getComponentPathPattern(component, componentType, atmosConfig)
	if err != nil {
		return false, err
	}

	// An empty pattern means the component type has no filesystem source tree (e.g. emulator),
	// so no changed file can match it.
	if componentPathPattern == "" {
		return false, nil
	}

	// Only check files relevant to this component type.
	relevantFiles := filesIndex.getRelevantFiles(componentType, atmosConfig)

	for _, changedFile := range relevantFiles {
		// Files are already absolute paths (normalized by changedFilesIndex during creation).
		match, err := u.PathMatch(componentPathPattern, changedFile)
		if err != nil {
			return false, err
		}

		if match {
			return true, nil
		}
	}

	return false, nil
}

// areTerraformComponentModulesChangedIndexed checks if terraform modules changed using indexed files.
// This is an optimized version with cached module patterns to avoid expensive tfconfig.LoadModule() calls.
func areTerraformComponentModulesChangedIndexed(
	component string,
	atmosConfig *schema.AtmosConfiguration,
	filesIndex *changedFilesIndex,
	patternCache *componentPathPatternCache,
) (bool, error) {
	// Get cached module patterns (avoids expensive tfconfig.LoadModule()).
	modulePatterns, err := patternCache.getTerraformModulePatterns(component, atmosConfig)
	if err != nil {
		return false, err
	}

	// If no modules, return early.
	if len(modulePatterns) == 0 {
		return false, nil
	}

	// Check every changed file, not only those under the Terraform base path. Local modules are
	// commonly kept outside it (for example `modules/label` referenced as `../../modules/label`),
	// and a change there must still mark the component as affected.
	allFiles := filesIndex.getAllFiles()

	// Check each file against all patterns (inverted loop order for better performance).
	for _, changedFile := range allFiles {
		for _, pattern := range modulePatterns {
			match, err := u.PathMatch(pattern, changedFile)
			if err != nil {
				return false, err
			}

			if match {
				return true, nil
			}
		}
	}

	return false, nil
}

// watchPatternScans counts dependencies that had to be matched against the whole change set
// because they contain glob syntax. Literal dependencies never increment it.
var watchPatternScans atomic.Int64

// isComponentDependentFolderOrFileChangedIndexed checks dependencies using indexed files.
// This is an optimized version that reduces file iterations.
//
//nolint:revive // Dependency checking requires nested loops and multiple return values for complete status
func isComponentDependentFolderOrFileChangedIndexed(
	filesIndex *changedFilesIndex,
	deps []schema.ComponentDependency,
) (bool, string, string, error) {
	isChanged := false
	changedType := ""
	changedFileOrFolder := ""

	// Get all files once (dependencies can span multiple component types).
	allChangedFiles := filesIndex.getAllFiles()

	for i := range deps {
		if isChanged {
			break
		}

		dep := &deps[i]

		// Determine dependency type and set variables accordingly.
		var pathPatternSuffix string
		switch {
		case dep.IsFileDependency():
			changedType = "file"
			changedFileOrFolder = dep.Path
			pathPatternSuffix = ""
		case dep.IsFolderDependency():
			changedType = "folder"
			changedFileOrFolder = dep.Path
			pathPatternSuffix = "/**"
		default:
			// Skip non-file/folder dependencies.
			continue
		}

		changedFileOrFolderAbs, err := filepath.Abs(changedFileOrFolder)
		if err != nil {
			return false, "", "", err
		}

		// Literal paths are answered from the index. Matching every dependency against every
		// changed file made selection grow with units times changed files.
		if dep.LiteralPath || !schema.HasDependencyGlob(changedFileOrFolderAbs) {
			if (pathPatternSuffix == "" && filesIndex.isChangedFile(changedFileOrFolderAbs)) ||
				(pathPatternSuffix != "" && filesIndex.hasChangedUnder(changedFileOrFolderAbs)) {
				isChanged = true
			}
			continue
		}

		pathPattern := changedFileOrFolderAbs + pathPatternSuffix

		watchPatternScans.Add(1)
		for _, changedFile := range allChangedFiles {
			// Files are already absolute paths (normalized by changedFilesIndex during creation).
			match, err := u.PathMatch(pathPattern, changedFile)
			if err != nil {
				return false, "", "", err
			}

			if match {
				isChanged = true
				break
			}
		}
	}

	return isChanged, changedType, changedFileOrFolder, nil
}
