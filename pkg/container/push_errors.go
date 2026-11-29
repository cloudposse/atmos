package container

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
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
	return mentionsImmutableRejection(lower) || isManifestPutRejection(lower)
}

// manifestPutStatusPattern matches the status line that containerd's registry pusher, which
// BuildKit uses for `--push`, reports for an unexpected response: "unexpected status from PUT
// request to <url>: <status>". The error text carries the HTTP status and the request URL but not
// the registry's response body, so an ECR immutable-tag rejection can arrive without its message.
var manifestPutStatusPattern = regexp.MustCompile(`unexpected status from put request to (\S+): (\d{3})\b`)

// isManifestPutRejection reports whether text carries a rejected manifest PUT whose client-error
// status registries use for immutable tags: 400 (ECR) or 409. The request URL must be a manifest
// URL (the path segment before the reference is "manifests"), so a failed blob upload is not a
// candidate, and authentication, authorization, missing repository, rate limit, and server
// statuses (401, 403, 404, 429, 5xx) never match.
//
// The status alone does not prove the tag is immutable (a 400 can also mean an invalid manifest),
// so a match is only a candidate: the caller must confirm every tag exists in the registry before
// treating the push as published by another run.
func isManifestPutRejection(text string) bool {
	match := manifestPutStatusPattern.FindStringSubmatch(strings.ToLower(text))
	if match == nil {
		return false
	}
	status, err := strconv.Atoi(match[2])
	if err != nil || (status != http.StatusBadRequest && status != http.StatusConflict) {
		return false
	}
	parsed, err := url.Parse(match[1])
	if err != nil {
		return false
	}
	return isManifestPath(parsed.Path)
}

// isManifestPath reports whether a registry API path addresses a manifest: the segment before
// the final reference must be "manifests". Matching by position keeps a repository whose name
// contains a "manifests" segment (for example "/v2/manifests/app/blobs/uploads/<id>") from
// turning a failed blob upload into a candidate.
func isManifestPath(path string) bool {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	const minSegments = 4 // The shortest manifest path is v2/<repository>/manifests/<reference>.
	if len(segments) < minSegments {
		return false
	}
	return segments[len(segments)-2] == "manifests"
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
