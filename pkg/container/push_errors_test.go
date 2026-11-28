package container

import (
	"errors"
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
