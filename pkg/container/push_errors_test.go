package container

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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
	return errors.New("container runtime operation failed: docker build failed: exit status 1: " + output)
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

func TestIsImmutableTagRejectionDockerPush(t *testing.T) {
	t.Parallel()

	rejection := errors.New("container runtime operation failed: docker push failed: exit status 1: The push refers to repository [123455.dkr.ecr.us-east-2.amazonaws.com/platform/core-backend]\n" +
		"tag invalid: The image tag 'instance-abc' already exists in the 'platform/core-backend' repository and cannot be overwritten because the tag is immutable.\n")
	assert.True(t, IsImmutableTagRejection(rejection))
	assert.False(t, IsImmutableTagRejection(errors.New("docker push failed: denied: requested access to the resource is denied")))
}
