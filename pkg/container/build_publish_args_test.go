package container

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildBuildArgsPushAndPlatforms(t *testing.T) {
	t.Parallel()

	const image = "123455.dkr.ecr.us-east-2.amazonaws.com/platform/core-backend:instance-abc"
	tests := []struct {
		name   string
		config *BuildConfig
		want   []string
	}{
		{
			name:   "buildx push",
			config: &BuildConfig{Engine: "buildx", Dockerfile: "Dockerfile", Context: ".", Tags: []string{image}, Push: true},
			want:   []string{"buildx", "build", "--push", "-t", image, "-f", "Dockerfile", "."},
		},
		{
			name:   "buildx single platform",
			config: &BuildConfig{Engine: "buildx", Dockerfile: "Dockerfile", Context: ".", Platforms: []string{"linux/amd64"}},
			want:   []string{"buildx", "build", "--platform", "linux/amd64", "-f", "Dockerfile", "."},
		},
		{
			name:   "buildx multiple platforms keep declared order",
			config: &BuildConfig{Engine: "buildx", Dockerfile: "Dockerfile", Context: ".", Platforms: []string{"linux/arm64", "linux/amd64"}},
			want:   []string{"buildx", "build", "--platform", "linux/arm64,linux/amd64", "-f", "Dockerfile", "."},
		},
		{
			name:   "buildx platforms and push",
			config: &BuildConfig{Engine: "buildx", Dockerfile: "Dockerfile", Context: ".", Tags: []string{image}, Platforms: []string{"linux/amd64"}, Push: true, Target: "instance"},
			want:   []string{"buildx", "build", "--platform", "linux/amd64", "--push", "--target", "instance", "-t", image, "-f", "Dockerfile", "."},
		},
		{
			name:   "non-buildx ignores push and platforms",
			config: &BuildConfig{Dockerfile: "Dockerfile", Context: ".", Platforms: []string{"linux/amd64"}, Push: true},
			want:   []string{"build", "-f", "Dockerfile", "."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := buildBuildArgs(tt.config)
			require.NotEmpty(t, got)
			assert.Equal(t, tt.want[0], got[0])
			assert.Equal(t, tt.want[len(tt.want)-1], got[len(got)-1])
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestBuildImageBuildPreviewShowsPushAndPlatforms(t *testing.T) {
	t.Parallel()

	preview := BuildImageBuildPreview("docker", &BuildConfig{
		Engine: "buildx", Dockerfile: "Dockerfile", Context: ".", Tags: []string{"app:v1"},
		Platforms: []string{"linux/amd64"}, Push: true,
	})
	assert.Equal(t, "docker buildx build --platform linux/amd64 --push -t app:v1 -f Dockerfile .", preview)
}
