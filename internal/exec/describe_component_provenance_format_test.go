package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestCheckDescribeComponentProvenanceFormat(t *testing.T) {
	tests := []struct {
		name    string
		params  DescribeComponentParams
		wantErr bool
	}{
		{name: "explicit provenance with json is rejected", params: DescribeComponentParams{Format: "json", Provenance: true, ProvenanceExplicit: true}, wantErr: true},
		{name: "explicit provenance with yaml is allowed", params: DescribeComponentParams{Format: "yaml", Provenance: true, ProvenanceExplicit: true}},
		{name: "explicit provenance with default format is allowed", params: DescribeComponentParams{Provenance: true, ProvenanceExplicit: true}},
		{name: "explicit --provenance=false with json is allowed", params: DescribeComponentParams{Format: "json", Provenance: false, ProvenanceExplicit: true}},
		{name: "config default with json is allowed", params: DescribeComponentParams{Format: "json", Provenance: true, ProvenanceExplicit: false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkDescribeComponentProvenanceFormat(&tt.params)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errUtils.ErrProvenanceFormatUnsupported)
			assert.Equal(t, 2, errUtils.GetExitCode(err))
		})
	}
}

// TestExecuteDescribeComponentCmd_ProvenanceJSONRejected verifies the command fails before
// loading configuration or describing anything when --provenance is combined with --format json.
func TestExecuteDescribeComponentCmd_ProvenanceJSONRejected(t *testing.T) {
	d := &DescribeComponentExec{
		initCliConfig: func(schema.ConfigAndStacksInfo, bool) (schema.AtmosConfiguration, error) {
			t.Fatal("configuration must not be loaded for an invalid flag combination")
			return schema.AtmosConfiguration{}, nil
		},
		printOrWriteToFile: func(*schema.AtmosConfiguration, string, string, any) error {
			t.Fatal("nothing must be printed for an invalid flag combination")
			return nil
		},
	}

	err := d.ExecuteDescribeComponentCmd(DescribeComponentParams{
		Component:          "vpc",
		Stack:              "dev",
		Format:             "json",
		Provenance:         true,
		ProvenanceExplicit: true,
	})
	require.ErrorIs(t, err, errUtils.ErrProvenanceFormatUnsupported)
}

// TestFilterComputedFields_KeepsNativeHelmReleaseFields verifies the native Helm release
// settings defined in stack manifests are shown by the default (schema) filter.
func TestFilterComputedFields_KeepsNativeHelmReleaseFields(t *testing.T) {
	section := map[string]any{
		"chart":            "local/demo",
		"name":             "prod-release",
		"release":          map[string]any{"timeout": "5m"},
		"version":          "0.1.0",
		"repository":       "https://charts.example.com",
		"namespace":        "demo",
		"create_namespace": true,
		"kube_version":     "1.31.0",
		"api_versions":     []any{"monitoring.coreos.com/v1"},
		"atmos_component":  "demo",
		"workspace":        "default",
	}

	filtered := FilterComputedFields(section)

	for _, key := range []string{"chart", "name", "release", "version", "repository", "namespace", "create_namespace", "kube_version", "api_versions"} {
		assert.Equal(t, section[key], filtered[key], key)
	}
	assert.NotContains(t, filtered, "atmos_component")
	assert.NotContains(t, filtered, "workspace")
}
