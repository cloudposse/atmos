package exec

// Messages that jsonschema reports when a value fails a `^!include` file-reference pattern branch.
var manifestSchemaIncludePatterns = map[string]bool{
	"does not match pattern '^!include'":         true,
	"does not match pattern '^!(include|unset)'": true,
}

// isManifestSchemaIncludePattern reports whether a schema error message is a failed
// file-reference (`!include`) pattern branch.
func isManifestSchemaIncludePattern(message string) bool {
	return manifestSchemaIncludePatterns[message]
}

// manifestSchemaIncludeNote returns the file-reference guidance for path when the value at
// path failed an `!include` pattern branch, or an empty string otherwise.
func manifestSchemaIncludeNote(items []manifestSchemaErrorItem, path string) string {
	for index := range items {
		if items[index].includeRef && items[index].path == path {
			return items[index].message
		}
	}
	return ""
}

// manifestSchemaTypeRenderedAt reports whether a type-mismatch finding for path is rendered,
// in which case it already carries the `!include` guidance and the separate finding is dropped.
// A type mismatch is rendered when it is not a cascade of a more specific finding (see
// renderManifestSchemaErrorItems).
func manifestSchemaTypeRenderedAt(items []manifestSchemaErrorItem, path string) bool {
	for index := range items {
		candidate := items[index]
		if candidate.types == nil || candidate.types.path != path {
			continue
		}
		if !manifestSchemaItemHasSpecificFinding(items, index, path) && !manifestSchemaItemHasDescendant(items, index, path) {
			return true
		}
	}
	return false
}
