package proexec

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/component/output"
	"github.com/cloudposse/atmos/pkg/git"
	io "github.com/cloudposse/atmos/pkg/io"
)

// awsKey is an AWS-shaped access key that the secret masker detects.
const awsKey = "AKIAIOSFODNN7EXAMPLE"

func containerRead() output.Read {
	return output.Read{
		Component: "app-image", Stack: "prod", Type: "container",
		Values: map[string]output.Value{
			"image":  {Value: "registry/app:1.2", Kind: output.KeyIdentifying},
			"digest": {Value: "sha256:abc", Kind: output.KeyIdentifying},
			"commit": {Kind: output.KeyMetadata, Empty: true},
		},
	}
}

func TestOutputsData_Shape(t *testing.T) {
	assert.Nil(t, OutputsData(nil), "a command that read no output adds no extension")

	data := OutputsData([]output.Read{containerRead()})
	require.NotNil(t, data)
	assert.Equal(t, 1, data["version"])

	reads, ok := data["reads"].([]any)
	require.True(t, ok)
	require.Len(t, reads, 1)
	entry, ok := reads[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "app-image", entry["component"])
	assert.Equal(t, "prod", entry["stack"])
	assert.Equal(t, "container", entry["type"])
	assert.Equal(t, map[string]any{"image": "registry/app:1.2", "digest": "sha256:abc"}, entry["values"],
		"an empty metadata key is not uploaded")
	assert.NotContains(t, entry, "error")
}

// A failed read puts the error in the record instead of values (FR-010).
func TestOutputsData_FailedRead(t *testing.T) {
	data := OutputsData([]output.Read{{Component: "app-image", Stack: "prod", Err: "registry unreachable"}})
	entry := data["reads"].([]any)[0].(map[string]any)
	assert.Equal(t, "registry unreachable", entry["error"])
	assert.NotContains(t, entry, "values")
}

// Real samples of values that must never reach Atmos Pro in clear text (SC-006).
func TestOutputsData_Masking(t *testing.T) {
	tests := []struct {
		name string
		read output.Read
		path func(entry map[string]any) any
	}{
		{
			name: "a credential in a container image label",
			read: output.Read{Component: "app-image", Stack: "prod", Values: map[string]output.Value{
				"commit": {Value: awsKey, Kind: output.KeyMetadata},
			}},
			path: func(e map[string]any) any { return e["values"].(map[string]any)["commit"] },
		},
		{
			name: "an output that Terraform marks sensitive",
			read: output.Read{Component: "db", Stack: "prod", Values: map[string]output.Value{
				"password": {Value: "plain-looking-password", Sensitive: true},
			}},
			path: func(e map[string]any) any { return e["values"].(map[string]any)["password"] },
		},
		{
			name: "a credential nested in a map and a list",
			read: output.Read{Component: "chart", Stack: "prod", Values: map[string]output.Value{
				"values": {Value: map[string]any{"env": []any{"A=1", "KEY=" + awsKey}}},
			}},
			path: func(e map[string]any) any {
				return e["values"].(map[string]any)["values"].(map[string]any)["env"].([]any)[1]
			},
		},
		{
			name: "a credential in the error text",
			read: output.Read{Component: "app-image", Stack: "prod", Err: "denied for " + awsKey},
			path: func(e map[string]any) any { return e["error"] },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := OutputsData([]output.Read{tt.read})["reads"].([]any)[0].(map[string]any)
			got := tt.path(entry)
			assert.NotContains(t, toJSON(t, got), awsKey)
			assert.NotContains(t, toJSON(t, got), "plain-looking-password")
		})
	}

	t.Run("a sensitive value uses the common placeholder", func(t *testing.T) {
		read := output.Read{Component: "db", Stack: "prod", Values: map[string]output.Value{"p": {Value: "x", Sensitive: true}}}
		entry := OutputsData([]output.Read{read})["reads"].([]any)[0].(map[string]any)
		assert.Equal(t, io.MaskReplacement, entry["values"].(map[string]any)["p"])
	})

	t.Run("a harmless value is kept", func(t *testing.T) {
		entry := OutputsData([]output.Read{containerRead()})["reads"].([]any)[0].(map[string]any)
		assert.Equal(t, "registry/app:1.2", entry["values"].(map[string]any)["image"])
	})
}

func toJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return string(raw)
}

func TestWithOutputs(t *testing.T) {
	reads := []output.Read{containerRead()}

	t.Run("no reads leaves the data alone", func(t *testing.T) {
		data := map[string]any{"version": 1}
		assert.Equal(t, data, withOutputs(data, nil))
	})
	t.Run("nil data becomes the extension alone", func(t *testing.T) {
		got, ok := withOutputs(nil, reads).(map[string]any)
		require.True(t, ok)
		assert.Contains(t, got, "outputs")
	})
	t.Run("an existing extension is kept and the input is not changed", func(t *testing.T) {
		data := map[string]any{"version": 2, "components": []any{"c"}}
		got := withOutputs(data, reads).(map[string]any)
		assert.Equal(t, 2, got["version"])
		assert.Equal(t, []any{"c"}, got["components"])
		assert.Contains(t, got, "outputs")
		assert.NotContains(t, data, "outputs", "the caller's map is not mutated")
	})
	t.Run("data that is not a map is returned as it is", func(t *testing.T) {
		data := []string{"a"}
		assert.Equal(t, data, withOutputs(data, reads))
	})
}

// The extension reaches the record that is uploaded, masked as a whole.
func TestBuildRecord_CarriesOutputs(t *testing.T) {
	output.ResetReads()
	t.Cleanup(output.ResetReads)
	set := output.Set{Type: "container", Values: map[string]output.Value{
		"image":  {Value: "registry/app:1.2", Kind: output.KeyIdentifying},
		"commit": {Value: awsKey, Kind: output.KeyMetadata},
	}}
	output.RecordRead(output.ComponentRef{Component: "app-image", Stack: "prod"}, &set, nil)

	req, err := buildRecord(&ExecRecordInput{
		Command: "atmos terraform plan",
		Data:    map[string]any{"version": 2, "components": []any{}},
		Metrics: testMetrics(),
	}, &fakeGitRepo{info: &git.RepoInfo{}})
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(req.Data, &decoded))
	assert.EqualValues(t, 2, decoded["version"], "the existing extension is unchanged")
	extension, ok := decoded["outputs"].(map[string]any)
	require.True(t, ok)
	assert.EqualValues(t, 1, extension["version"])
	assert.NotContains(t, string(req.Data), awsKey)
}

// A command that reads no output produces the same record as before (FR-010a).
func TestBuildRecord_NoOutputsLeavesDataUnchanged(t *testing.T) {
	output.ResetReads()
	req, err := buildRecord(&ExecRecordInput{
		Command: "atmos terraform plan",
		Data:    map[string]any{"version": 2},
		Metrics: testMetrics(),
	}, &fakeGitRepo{info: &git.RepoInfo{}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"version":2}`, string(req.Data))
}

// A large outputs payload is never truncated here. The upload path sends oversized data out-of-band (FR-010a).
func TestBuildRecord_LargeOutputsAreNotTruncated(t *testing.T) {
	output.ResetReads()
	t.Cleanup(output.ResetReads)
	big := strings.Repeat("a", 2<<20)
	set := output.Set{Type: "ansible", Values: map[string]output.Value{"blob": {Value: big, Kind: output.KeyOther}}}
	output.RecordRead(output.ComponentRef{Component: "site", Stack: "prod"}, &set, nil)
	output.RecordRead(output.ComponentRef{Component: "gone", Stack: "prod"}, nil, errors.New("not found"))

	req, err := buildRecord(&ExecRecordInput{Command: "atmos describe affected", Metrics: testMetrics()}, &fakeGitRepo{info: &git.RepoInfo{}})
	require.NoError(t, err)
	assert.Greater(t, len(req.Data), 2<<20)
	assert.Contains(t, string(req.Data), big)
}
