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
//
// Use it only on plain push output (`docker push`), where every line is registry output. Build
// output mixes in the logs of arbitrary build steps; use IsBuildPushRejection for it.
func IsImmutableTagRejection(err error) bool {
	defer perf.Track(nil, "container.IsImmutableTagRejection")()

	if err == nil {
		return false
	}
	return mentionsImmutableRejection(err.Error())
}

// IsBuildPushRejection reports whether a failed `docker buildx build --push` ended because the
// registry refused the push of an immutable tag.
//
// The build error carries the whole build log, including the output of every Dockerfile step, so
// matching the full text could mistake a step that merely prints "immutable" and "already exists"
// for a registry rejection. Only the terminal Buildx error counts: the text from the last line
// that starts with "ERROR:". BuildKit's image exporter wraps a failed push as "failed to push
// <ref>: ...", so the terminal error must name a push (or export) failure before the immutability
// phrases are applied. Step output is prefixed ("#12 3.4 ...") and never starts a line with
// "ERROR:", and the terminal error follows all of it.
func IsBuildPushRejection(err error) bool {
	defer perf.Track(nil, "container.IsBuildPushRejection")()

	if err == nil {
		return false
	}
	terminal := terminalBuildError(err.Error())
	lower := strings.ToLower(terminal)
	if !strings.Contains(lower, "failed to push") && !strings.Contains(lower, "failed to export") {
		return false
	}
	return mentionsImmutableRejection(lower)
}

// terminalBuildError returns the text from the last line starting with "ERROR:" to the end of the
// build output, or an empty string when the output has no such line.
func terminalBuildError(output string) string {
	lines := strings.Split(strings.ReplaceAll(output, "\r", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "ERROR:") {
			return strings.Join(lines[i:], "\n")
		}
	}
	return ""
}

// mentionsImmutableRejection reports whether text names immutability together with one of the
// registry rejection phrases.
func mentionsImmutableRejection(text string) bool {
	text = strings.ToLower(text)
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
