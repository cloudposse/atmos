package packer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
	"github.com/cloudposse/atmos/pkg/schema"
)

type fakeVerifier struct {
	err    error
	called string
}

func (f *fakeVerifier) Verify(_ context.Context, artifact Artifact) error {
	artifactID := artifact.ID
	f.called = artifactID
	return f.err
}

func packerRequest() *output.Request {
	return &output.Request{Ref: output.ComponentRef{Component: "ami", Stack: "prod"}, AtmosConfig: &schema.AtmosConfiguration{}}
}

func writeManifest(t *testing.T, content string) manifestLocator {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manifest.json")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return func(*output.Request) (string, error) { return path, nil }
}

const fullManifest = `{
  "builds": [
    {"artifact_id": "us-east-1:ami-old", "build_time": 1000, "packer_run_uuid": "run-1"},
    {"artifact_id": "us-east-1:ami-new", "build_time": 1700000000, "packer_run_uuid": "run-2",
     "custom_data": {"commit": "abc123", "tags": "stable, v2"}}
  ],
  "last_run_uuid": "run-2"
}`

func TestOutputReader_Read(t *testing.T) {
	set, err := NewOutputReader(writeManifest(t, fullManifest), nil).Read(context.Background(), packerRequest())
	require.NoError(t, err)

	artifact, err := set.Get(OutputKeyArtifactID)
	require.NoError(t, err)
	assert.Equal(t, "us-east-1:ami-new", artifact, "the build of the last run, not the first")
	builtAt, err := set.Get(OutputKeyBuiltAt)
	require.NoError(t, err)
	assert.Equal(t, "2023-11-14T22:13:20Z", builtAt)
	commit, err := set.Get(OutputKeyCommit)
	require.NoError(t, err)
	assert.Equal(t, "abc123", commit)
	tags, err := set.Get(OutputKeyTags)
	require.NoError(t, err)
	assert.Equal(t, []string{"stable", "v2"}, tags)
	assert.Equal(t, []string{"artifact_id", "built_at", "commit", "tags"}, set.Keys())
}

func TestOutputReader_MetadataMayBeEmpty(t *testing.T) {
	locate := writeManifest(t, `{"builds":[{"artifact_id":"ami-1","packer_run_uuid":"r"}],"last_run_uuid":"r"}`)
	set, err := NewOutputReader(locate, nil).Read(context.Background(), packerRequest())
	require.NoError(t, err)

	artifact, err := set.Get(OutputKeyArtifactID)
	require.NoError(t, err)
	assert.Equal(t, "ami-1", artifact)
	for _, key := range []string{OutputKeyBuiltAt, OutputKeyCommit, OutputKeyTags} {
		_, err := set.Get(key)
		require.ErrorIs(t, err, errUtils.ErrOutputMetadataEmpty, key)
	}
}

func TestOutputReader_TagsAsList(t *testing.T) {
	locate := writeManifest(t, `{"builds":[{"artifact_id":"ami-1","custom_data":{"tags":["a","b"]}}]}`)
	set, err := NewOutputReader(locate, nil).Read(context.Background(), packerRequest())
	require.NoError(t, err)
	tags, err := set.Get(OutputKeyTags)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, tags)
}

func TestOutputReader_Failures(t *testing.T) {
	missingFile := func(*output.Request) (string, error) {
		return filepath.Join(t.TempDir(), "absent.json"), nil
	}
	tests := []struct {
		name    string
		locate  manifestLocator
		wantErr error
		wantMsg string
	}{
		{name: "no manifest yet", locate: missingFile, wantErr: errUtils.ErrOutputNotFound, wantMsg: "atmos packer build"},
		{name: "manifest with no build", locate: writeManifest(t, `{"builds":[]}`), wantErr: errUtils.ErrOutputNotFound, wantMsg: "no build"},
		{name: "build with no artifact", locate: writeManifest(t, `{"builds":[{"build_time":1}]}`), wantErr: errUtils.ErrOutputNotFound, wantMsg: "artifact_id"},
		{name: "manifest is not JSON", locate: writeManifest(t, `not json`), wantErr: errUtils.ErrInvalidComponent, wantMsg: "parse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewOutputReader(tt.locate, nil).Read(context.Background(), packerRequest())
			require.ErrorIs(t, err, tt.wantErr)
			assert.Contains(t, err.Error(), tt.wantMsg)
		})
	}
}

func TestOutputReader_Verifier(t *testing.T) {
	t.Run("a verified artifact is returned", func(t *testing.T) {
		verifier := &fakeVerifier{}
		_, err := NewOutputReader(writeManifest(t, fullManifest), verifier).Read(context.Background(), packerRequest())
		require.NoError(t, err)
		assert.Equal(t, "us-east-1:ami-new", verifier.called)
	})
	t.Run("an artifact the cloud no longer has is not found", func(t *testing.T) {
		verifier := &fakeVerifier{err: errUtils.ErrOutputNotFound}
		_, err := NewOutputReader(writeManifest(t, fullManifest), verifier).Read(context.Background(), packerRequest())
		require.ErrorIs(t, err, errUtils.ErrOutputNotFound)
	})
	t.Run("a cloud failure is never reported as no output", func(t *testing.T) {
		verifier := &fakeVerifier{err: errors.New("throttled")}
		_, err := NewOutputReader(writeManifest(t, fullManifest), verifier).Read(context.Background(), packerRequest())
		require.Error(t, err)
		assert.NotErrorIs(t, err, errUtils.ErrOutputNotFound)
	})
}

func TestLocateManifest(t *testing.T) {
	dir := t.TempDir()
	config := &schema.AtmosConfiguration{BasePath: dir}
	config.Components.Packer.BasePath = "components/packer"

	req := packerRequest()
	req.AtmosConfig = config
	req.Section = map[string]any{"component": "aws/bastion"}

	path, err := locateManifest(req)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "components", "packer", "aws", "bastion", "manifest.json"), path)

	req.Section["vars"] = map[string]any{"manifest_file_name": "out.json"}
	path, err = locateManifest(req)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "components", "packer", "aws", "bastion", "out.json"), path)
}

func TestOutputReader_ContractAndRegistration(t *testing.T) {
	contract := NewOutputReader(nil, nil).Contract()
	assert.Equal(t, "packer", contract.Type)
	assert.Equal(t, []string{"artifact_id"}, contract.Identifying)
	assert.Equal(t, []string{"built_at", "commit", "tags"}, contract.Metadata)

	reader, err := output.Default().ReaderFor("packer")
	require.NoError(t, err)
	assert.Equal(t, "packer", reader.Contract().Type)
}
