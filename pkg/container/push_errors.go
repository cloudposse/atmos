package container

import (
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
)

// IsImmutableTagRejection reports whether err indicates that a registry refused a push because
// the tag already exists and the repository has immutable tags.
//
// ECR reports it as: "tag invalid: The image tag 'X' already exists in the 'Y' repository and
// cannot be overwritten because the tag is immutable." Matching is conservative: the text must
// mention immutability and one of the "already exists", "cannot be overwritten", or "tag invalid"
// phrases, so authentication and ordinary build failures never match.
func IsImmutableTagRejection(err error) bool {
	defer perf.Track(nil, "container.IsImmutableTagRejection")()

	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	if !strings.Contains(text, "immutable") {
		return false
	}
	for _, phrase := range []string{"already exists", "cannot be overwritten", "tag invalid"} {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}
