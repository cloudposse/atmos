package component

// withoutAbstractMatches drops abstract components (`metadata.type: abstract`) from the matches.
// When every match is abstract, the matches are returned unchanged so the folder still resolves
// to a component that can be inspected.
func withoutAbstractMatches(typeComponentsMap map[string]any, matches []string) []string {
	concrete := make([]string, 0, len(matches))
	for _, match := range matches {
		if !isAbstractComponent(typeComponentsMap[match]) {
			concrete = append(concrete, match)
		}
	}
	if len(concrete) == 0 {
		return matches
	}
	return concrete
}

// isAbstractComponent reports whether a stack component section sets `metadata.type: abstract`.
func isAbstractComponent(componentConfig any) bool {
	componentConfigMap, ok := componentConfig.(map[string]any)
	if !ok {
		return false
	}
	metadata, ok := componentConfigMap["metadata"].(map[string]any)
	if !ok {
		return false
	}
	metadataType, ok := metadata["type"].(string)
	return ok && metadataType == "abstract"
}
