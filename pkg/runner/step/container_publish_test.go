package step

import (
	"context"
	"errors"
	"strings"
	"testing"

	cockroach "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/container"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	publishTestImage = "123455.dkr.ecr.us-east-2.amazonaws.com/platform/core-backend:instance-abc"
	publishTestECR   = "tag invalid: The image tag 'instance-abc' already exists in the 'platform/core-backend' repository and cannot be overwritten because the tag is immutable."
)

// publishErrorText returns the error message plus its attached explanation details and context.
func publishErrorText(err error) string {
	text := err.Error() + " " + strings.Join(cockroach.GetAllDetails(err), " ") + " " + strings.Join(cockroach.GetAllHints(err), " ")
	for _, field := range cockroach.GetSafeDetails(err).SafeDetails {
		text += " " + field
	}
	return text
}

// stubRegistryExists replaces the registry lookup and returns a pointer to the recorded calls.
func stubRegistryExists(t *testing.T, fn func(image string) (bool, error)) *[]string {
	t.Helper()
	original := registryImageExists
	calls := &[]string{}
	registryImageExists = func(_ context.Context, _ *schema.AtmosConfiguration, image string, _ map[string]string) (bool, error) {
		*calls = append(*calls, image)
		return fn(image)
	}
	t.Cleanup(func() { registryImageExists = original })
	return calls
}

func TestValidateBuildPublishFields(t *testing.T) {
	t.Parallel()

	buildx := func(mutate func(*schema.ContainerBuildStep)) *schema.WorkflowStep {
		b := &schema.ContainerBuildStep{Engine: "buildx", Provider: "docker", Tags: []string{publishTestImage}}
		mutate(b)
		return &schema.WorkflowStep{Name: "image", Build: b}
	}

	valid := buildx(func(b *schema.ContainerBuildStep) { b.Push = true; b.Platforms = []string{"linux/amd64"} })
	require.NoError(t, validateBuildAction(valid))

	tests := []struct {
		name string
		step *schema.WorkflowStep

		hint string
		// wantErr is the sentinel the validation error wraps; empty means ErrStepFieldInvalid.
		wantErr error
	}{
		{"push without buildx", buildx(func(b *schema.ContainerBuildStep) { b.Engine = ""; b.Push = true }), "`build.push` requires `engine: buildx`", nil},
		{"platforms without buildx", buildx(func(b *schema.ContainerBuildStep) { b.Engine = ""; b.Platforms = []string{"linux/amd64"} }), "`build.platforms` requires `engine: buildx`", nil},
		{"push with bake", buildx(func(b *schema.ContainerBuildStep) { b.Push = true; b.Bake = &schema.ContainerBuildBakeStep{File: "x"} }), "build.bake.push", nil},
		{"platforms with bake", buildx(func(b *schema.ContainerBuildStep) {
			b.Platforms = []string{"linux/amd64"}
			b.Bake = &schema.ContainerBuildBakeStep{File: "x"}
		}), "build.bake.set", nil},
		{"push without tags", buildx(func(b *schema.ContainerBuildStep) { b.Push = true; b.Tags = nil }), "`build.push` needs at least one tag", errUtils.ErrStepFieldRequired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := validateBuildAction(tt.step)
			require.Error(t, err)
			want := tt.wantErr
			if want == nil {
				want = errUtils.ErrStepFieldInvalid
			}
			require.ErrorIs(t, err, want)
			text := publishErrorText(err)
			assert.Contains(t, text, tt.hint)
			assert.NotContains(t, text, "(got ``)")
			if errors.Is(want, errUtils.ErrStepFieldInvalid) {
				assert.NotErrorIs(t, err, errUtils.ErrStepFieldRequired)
				assert.Contains(t, text, "has an invalid")
			}
		})
	}

	t.Run("podman with push fails naming buildx and docker", func(t *testing.T) {
		t.Parallel()
		err := validateBuildAction(buildx(func(b *schema.ContainerBuildStep) { b.Provider = "podman"; b.Push = true }))
		require.Error(t, err)
		require.ErrorIs(t, err, errUtils.ErrStepFieldInvalid)
		assert.Contains(t, publishErrorText(err), "Buildx")
		assert.Contains(t, publishErrorText(err), "provider: docker")
	})
}

func TestBuildBuildConfigCarriesPushAndPlatforms(t *testing.T) {
	t.Parallel()

	vars := NewVariables()
	vars.SetEnv("ARCH", "arm64")
	step := &schema.WorkflowStep{Name: "image", Build: &schema.ContainerBuildStep{
		Engine: "buildx", Push: true, Tags: []string{publishTestImage},
		Platforms: []string{"linux/amd64", "linux/{{ .env.ARCH }}"},
	}}
	cfg, err := (&ContainerHandler{}).buildBuildConfig(step, vars)
	require.NoError(t, err)
	assert.True(t, cfg.Push)
	assert.Equal(t, []string{"linux/amd64", "linux/arm64"}, cfg.Platforms)
}

func TestBuildFailureResultLostRace(t *testing.T) {
	registryErr := errors.New("docker build failed: exit status 1: #12 pushing layers done\nERROR: failed to build: failed to solve: failed to push " + publishTestImage + ": " + publishTestECR + "\n")
	// Build step output echoes the rejection phrases, but the terminal error is an ordinary failure.
	noisyBuildErr := errors.New("docker build failed: exit status 1: #9 0.3 " + publishTestECR + "\n#9 DONE 0.4s\nERROR: failed to solve: process \"/bin/sh -c ./check.sh\" did not complete successfully: exit code: 2\n")
	// Terminal error is the first output line (BUILDKIT_PROGRESS=quiet), as DockerRuntime.Build formats it.
	firstLineErr := errors.New("docker build failed: exit status 1:\nERROR: failed to build: failed to solve: failed to push " + publishTestImage + ": " + publishTestECR + "\n")
	statusLine := func(url, status string) error {
		return errors.New("docker build failed: exit status 1:\nERROR: failed to solve: failed to push " + publishTestImage + ": unexpected status from PUT request to " + url + ": " + status + "\n")
	}
	manifestURL := "https://registry.example.com/v2/team/app/manifests/v1"
	exists := func(string) (bool, error) { return true, nil }
	tests := []struct {
		name        string
		push        bool
		err         error
		lookup      func(string) (bool, error)
		wantSuccess bool
		wantLookups int
	}{
		{"rejection and all tags exist", true, registryErr, func(string) (bool, error) { return true, nil }, true, 2},
		{"rejection and a tag is missing", true, registryErr, func(i string) (bool, error) { return i == publishTestImage, nil }, false, 2},
		{"rejection and re-check errors", true, registryErr, func(string) (bool, error) { return false, errors.New("denied") }, false, 1},
		{"phrases in step output with all tags existing still fails", true, noisyBuildErr, func(string) (bool, error) { return true, nil }, false, 0},
		{"ordinary failure with existing image", true, errors.New("exit code 2"), func(string) (bool, error) { return true, nil }, false, 0},
		{"terminal error on the first output line and all tags exist", true, firstLineErr, exists, true, 2},
		{"status line without the registry message and all tags exist", true, statusLine(manifestURL, "400 Bad Request"), exists, true, 2},
		{"status line 409 and all tags exist", true, statusLine(manifestURL, "409 Conflict"), exists, true, 2},
		{"status line and a tag is missing", true, statusLine(manifestURL, "400 Bad Request"), func(i string) (bool, error) { return i == publishTestImage, nil }, false, 2},
		{"status line and the re-check errors", true, statusLine(manifestURL, "400 Bad Request"), func(string) (bool, error) { return false, errors.New("denied") }, false, 1},
		{"status line 401 never queries the registry", true, statusLine(manifestURL, "401 Unauthorized"), exists, false, 0},
		{"status line 403 never queries the registry", true, statusLine(manifestURL, "403 Forbidden"), exists, false, 0},
		{"status line 404 never queries the registry", true, statusLine(manifestURL, "404 Not Found"), exists, false, 0},
		{"status line 500 never queries the registry", true, statusLine(manifestURL, "500 Internal Server Error"), exists, false, 0},
		{"status line for a blob upload never queries the registry", true, statusLine("https://registry.example.com/v2/team/app/blobs/uploads/abc?digest=sha256%3A1", "400 Bad Request"), exists, false, 0},
		{"blob upload in a repository named manifests never queries the registry", true, statusLine("https://registry.example.com/v2/manifests/app/blobs/uploads/abc?digest=sha256%3A1", "400 Bad Request"), exists, false, 0},
		{"push disabled never re-checks", false, registryErr, func(string) (bool, error) { return true, nil }, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := stubRegistryExists(t, tt.lookup)
			cfg := &container.BuildConfig{Push: tt.push, Tags: []string{publishTestImage, publishTestImage + "-2"}}

			res, err := buildFailureResult(context.Background(), NewVariables(), cfg, publishTestImage, tt.err)

			require.NotNil(t, res)
			assert.Len(t, *calls, tt.wantLookups)
			assert.Equal(t, publishTestImage, res.Metadata["image"])
			if tt.wantSuccess {
				require.NoError(t, err)
				assert.Equal(t, 0, res.Metadata[exitCodeMetadata])
				assert.Equal(t, true, res.Metadata["already_published"])
				return
			}
			require.ErrorIs(t, err, tt.err)
			assert.Equal(t, 1, res.Metadata[exitCodeMetadata])
			assert.NotContains(t, res.Metadata, "already_published")
		})
	}
}

func TestRunPushImagesLostRace(t *testing.T) {
	const second = "registry.example.com/app:latest"
	rejection := errors.New(publishTestECR)
	tests := []struct {
		name        string
		pushErr     error
		lookup      func(string) (bool, error)
		wantErr     bool
		wantPushes  []string
		wantLookups []string
	}{
		{"rejection and image exists continues", rejection, func(string) (bool, error) { return true, nil }, false, []string{publishTestImage, second}, []string{publishTestImage}},
		{"rejection and image missing fails", rejection, func(string) (bool, error) { return false, nil }, true, []string{publishTestImage}, []string{publishTestImage}},
		{"rejection and re-check errors fails", rejection, func(string) (bool, error) { return false, errors.New("denied") }, true, []string{publishTestImage}, []string{publishTestImage}},
		{"ordinary failure with existing image fails", errors.New("network down"), func(string) (bool, error) { return true, nil }, true, []string{publishTestImage}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := stubRegistryExists(t, tt.lookup)
			runtime := &pushRuntime{
				pushResults: map[string]*container.PushResult{second: {Image: second, Digest: "sha256:2", Output: "ok"}},
				pushErrs:    map[string]error{publishTestImage: tt.pushErr},
			}

			result, err := runPushImages(context.Background(), runtime, &resolvedPushConfig{Image: "app:local"}, []string{publishTestImage, second}, registryRecheck{})

			assert.Equal(t, tt.wantPushes, runtime.pushCalls)
			if len(tt.wantLookups) == 0 {
				assert.Empty(t, *calls)
			} else {
				assert.Equal(t, tt.wantLookups, *calls)
			}
			require.NotNil(t, result)
			if tt.wantErr {
				require.ErrorIs(t, err, tt.pushErr)
				assert.Equal(t, 1, result.Metadata[exitCodeMetadata])
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 0, result.Metadata[exitCodeMetadata])
			assert.Equal(t, second, result.Metadata["image"])
		})
	}
}

func TestInvalidContainerFieldMessage(t *testing.T) {
	t.Parallel()

	step := &schema.WorkflowStep{Name: "image"}
	tests := []struct {
		name     string
		err      error
		sentinel error
		contains []string
		excludes []string
	}{
		{
			name: "invalid with value", err: invalidContainerField(step, "build.engine", "kaniko", "Use `buildx`."),
			sentinel: errUtils.ErrStepFieldInvalid,
			contains: []string{"invalid value for step field", "`image`", "`build.engine`", "(got `kaniko`)", "Use `buildx`."},
			excludes: []string{"required field missing"},
		},
		{
			name: "invalid with empty value omits got", err: invalidContainerField(step, "build.engine", "", "Use `buildx`."),
			sentinel: errUtils.ErrStepFieldInvalid,
			contains: []string{"`build.engine`", "Use `buildx`."},
			excludes: []string{"(got", "required field missing"},
		},
		{
			name: "missing field", err: missingContainerField(step, "build.tags", "Add a tag."),
			sentinel: errUtils.ErrStepFieldRequired,
			contains: []string{"required field missing for step", "`build.tags`", "Add a tag."},
			excludes: []string{"invalid value"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.ErrorIs(t, tt.err, tt.sentinel)
			text := publishErrorText(tt.err)
			for _, want := range tt.contains {
				assert.Contains(t, text, want)
			}
			for _, bad := range tt.excludes {
				assert.NotContains(t, text, bad)
			}
		})
	}
}

func TestDeclaresUnpublishedImages(t *testing.T) {
	t.Parallel()

	images := &schema.Artifacts{Images: []string{publishTestImage}}
	tests := []struct {
		name string
		step *schema.WorkflowStep
		want bool
	}{
		{"images without push warns", &schema.WorkflowStep{Artifacts: images, Build: &schema.ContainerBuildStep{}}, true},
		{"push true does not warn", &schema.WorkflowStep{Artifacts: images, Build: &schema.ContainerBuildStep{Push: true}}, false},
		{"bake push does not warn", &schema.WorkflowStep{Artifacts: images, Build: &schema.ContainerBuildStep{Bake: &schema.ContainerBuildBakeStep{Push: true}}}, false},
		{"bake without push warns", &schema.WorkflowStep{Artifacts: images, Build: &schema.ContainerBuildStep{Bake: &schema.ContainerBuildBakeStep{}}}, true},
		{"no artifacts does not warn", &schema.WorkflowStep{Build: &schema.ContainerBuildStep{}}, false},
		{"artifacts without images does not warn", &schema.WorkflowStep{Artifacts: &schema.Artifacts{Paths: []string{"dist"}}, Build: &schema.ContainerBuildStep{}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, declaresUnpublishedImages(tt.step, tt.step.Build))
		})
	}
}

func TestBuildSpinnerVerbs(t *testing.T) {
	t.Parallel()

	progress, done := buildSpinnerVerbs(true)
	assert.Equal(t, "Building and pushing image", progress)
	assert.Equal(t, "Built and pushed image", done)
	progress, done = buildSpinnerVerbs(false)
	assert.Equal(t, "Building image", progress)
	assert.Equal(t, "Built image", done)
	assert.Equal(t, "Built and pushed image repo/app:1", buildSpinnerMessage("Built and pushed image", "repo/app:1"))
}
