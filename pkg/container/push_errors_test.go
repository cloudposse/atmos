package container

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestIsImmutableTagRejection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"ECR immutable tag", errors.New("tag invalid: The image tag 'instance-abc' already exists in the 'platform/core-backend' repository and cannot be overwritten because the tag is immutable."), true},
		{"wrapped and mixed case", errors.New("docker buildx build failed: TAG INVALID: tag is IMMUTABLE"), true},
		{"unrelated build failure", errors.New("process \"/bin/sh -c make\" did not complete successfully: exit code 2"), false},
		{"denied", errors.New("denied: requested access to the resource is denied"), false},
		{"unauthorized", errors.New("unauthorized: authentication required"), false},
		{"immutable without a rejection phrase", errors.New("the filesystem is immutable"), false},
		{"already exists without immutable", errors.New("container name already exists"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, IsImmutableTagRejection(tt.err))
		})
	}
}

const buildxECRRejection = "ERROR: failed to build: failed to solve: failed to push 123455.dkr.ecr.us-east-2.amazonaws.com/platform/core-backend:instance-abc: " +
	"tag invalid: The image tag 'instance-abc' already exists in the 'platform/core-backend' repository and cannot be overwritten because the tag is immutable."

// buildFailure wraps build output the way DockerRuntime.Build does.
func buildFailure(output string) error {
	return dockerBuildError(errors.New("exit status 1"), []byte(output))
}

const (
	ecrManifestURL = "https://123455.dkr.ecr.us-east-2.amazonaws.com/v2/platform/core-backend/manifests/instance-abc"
	ecrBlobURL     = "https://123455.dkr.ecr.us-east-2.amazonaws.com/v2/platform/core-backend/blobs/uploads/9d1c?digest=sha256%3Aabc"
	// A repository whose name contains a "manifests" segment: only the position before the reference
	// identifies a manifest request.
	manifestsRepoBlobURL     = "https://registry.example.com/v2/manifests/app/blobs/uploads/9d1c?digest=sha256%3Aabc"
	manifestsRepoManifestURL = "https://registry.example.com/v2/manifests/app/manifests/v1"
)

// buildxStatusLine is the BuildKit terminal error for a rejected push that carries only the HTTP
// status line from containerd's pusher, without the registry's message.
func buildxStatusLine(method, url, status string) string {
	return "ERROR: failed to solve: failed to push 123455.dkr.ecr.us-east-2.amazonaws.com/platform/core-backend:instance-abc: " +
		"unexpected status from " + method + " request to " + url + ": " + status + "\n"
}

func TestIsBuildPushRejection(t *testing.T) {
	t.Parallel()

	noisyStep := "#9 [5/6] RUN ./check.sh\n#9 0.3 immutable binding already exists, tag invalid, cannot be overwritten\n#9 DONE 0.4s\n"
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"buildx registry rejection", buildFailure("#12 pushing layers 0.2s done\n" + buildxECRRejection + "\n"), true},
		{"rejection followed by trailing lines", buildFailure(noisyStep + buildxECRRejection + "\nView build details: docker-desktop://dashboard/build/x\n"), true},
		{"rejection with carriage returns", buildFailure(strings.ReplaceAll("#1 x\n"+buildxECRRejection+"\n", "\n", "\r\n")), true},
		{"step output has the phrases but the terminal error is a build failure", buildFailure(noisyStep + "ERROR: failed to solve: process \"/bin/sh -c ./check.sh\" did not complete successfully: exit code: 2\n"), false},
		{"phrases only in a non-terminal ERROR line", buildFailure("ERROR: failed to push x: tag invalid: immutable already exists\nERROR: failed to solve: exit code: 1\n"), false},
		{"no ERROR line at all", buildFailure(noisyStep), false},
		{"phrases in a step line that is not terminal and no ERROR line", buildFailure("failed to push x: tag invalid immutable already exists"), false},
		{"push failure for another reason", buildFailure("ERROR: failed to solve: failed to push registry.example.com/app:v1: denied: requested access to the resource is denied\n"), false},
		{"unauthorized push", buildFailure("ERROR: failed to solve: failed to push registry.example.com/app:v1: unauthorized: authentication required\n"), false},
		{"compiler error about an immutable variable", buildFailure("ERROR: failed to solve: process \"/bin/sh -c make\" did not complete successfully: immutable variable x already exists\n"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, IsBuildPushRejection(tt.err))
		})
	}
}

func TestIsBuildPushRejectionFirstOutputLine(t *testing.T) {
	t.Parallel()

	// With BUILDKIT_PROGRESS=quiet the terminal error is the first line of the captured output.
	err := buildFailure(buildxECRRejection + "\n")
	assert.True(t, IsBuildPushRejection(err))
	assert.Contains(t, err.Error(), "exit status 1:\nERROR:")
	assert.ErrorIs(t, err, errUtils.ErrContainerRuntimeOperation)
}

func TestIsBuildPushRejectionStatusLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		out  string
		want bool
	}{
		{"manifest PUT 400", buildxStatusLine("PUT", ecrManifestURL, "400 Bad Request"), true},
		{"manifest PUT 409", buildxStatusLine("PUT", ecrManifestURL, "409 Conflict"), true},
		{"manifest PUT 400 after step output", "#12 pushing manifest 0.2s\n" + buildxStatusLine("PUT", ecrManifestURL, "400 Bad Request"), true},
		{"manifest PUT 401", buildxStatusLine("PUT", ecrManifestURL, "401 Unauthorized"), false},
		{"manifest PUT 403", buildxStatusLine("PUT", ecrManifestURL, "403 Forbidden"), false},
		{"manifest PUT 404", buildxStatusLine("PUT", ecrManifestURL, "404 Not Found"), false},
		{"manifest PUT 429", buildxStatusLine("PUT", ecrManifestURL, "429 Too Many Requests"), false},
		{"manifest PUT 500", buildxStatusLine("PUT", ecrManifestURL, "500 Internal Server Error"), false},
		{"blob upload PUT 400", buildxStatusLine("PUT", ecrBlobURL, "400 Bad Request"), false},
		{"blob upload PUT 400 in a repository named manifests", buildxStatusLine("PUT", manifestsRepoBlobURL, "400 Bad Request"), false},
		{"manifest PUT 400 in a repository named manifests", buildxStatusLine("PUT", manifestsRepoManifestURL, "400 Bad Request"), true},
		{"manifest GET 400", buildxStatusLine("GET", ecrManifestURL, "400 Bad Request"), false},
		{"status line in step output, ordinary terminal failure", "#9 0.3 " + strings.TrimSpace(buildxStatusLine("PUT", ecrManifestURL, "400 Bad Request")) + "\nERROR: failed to solve: process \"/bin/sh -c x\" did not complete successfully: exit code: 2\n", false},
		{"not a push failure", "ERROR: failed to solve: unexpected status from PUT request to " + ecrManifestURL + ": 400 Bad Request\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, IsBuildPushRejection(buildFailure(tt.out)))
		})
	}
}

func TestIsManifestPutRejection(t *testing.T) {
	t.Parallel()

	assert.True(t, isManifestPutRejection("unexpected status from PUT request to "+ecrManifestURL+": 400 Bad Request"))
	assert.False(t, isManifestPutRejection("unexpected status from PUT request to "+ecrBlobURL+": 400 Bad Request"))
	assert.False(t, isManifestPutRejection("unexpected status from PUT request to %zz/manifests/x: 400 Bad Request"))
	assert.False(t, isManifestPutRejection("tag invalid: immutable already exists"))
}

func TestIsImmutableTagRejectionDockerPush(t *testing.T) {
	t.Parallel()

	rejection := errors.New("container runtime operation failed: docker push failed: exit status 1: The push refers to repository [123455.dkr.ecr.us-east-2.amazonaws.com/platform/core-backend]\n" +
		"tag invalid: The image tag 'instance-abc' already exists in the 'platform/core-backend' repository and cannot be overwritten because the tag is immutable.\n")
	assert.True(t, IsImmutableTagRejection(rejection))
	assert.False(t, IsImmutableTagRejection(errors.New("docker push failed: denied: requested access to the resource is denied")))
}
