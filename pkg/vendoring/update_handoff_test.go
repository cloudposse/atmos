package vendoring

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestCheckPlannedSources(t *testing.T) {
	declared := schema.AtmosVendorSource{
		Component: "vpc", Source: "github.com/cloudposse/terraform-aws-vpc", Version: "1.0.0",
		Targets: schema.AtmosVendorTargets{{Path: "vpc"}}, TargetBasePath: "components/terraform",
	}
	planned := func(change func(*schema.AtmosVendorSource)) []schema.AtmosVendorSource {
		source := declared
		source.Version = "1.1.0"
		change(&source)
		return []schema.AtmosVendorSource{source}
	}
	tests := []struct {
		name    string
		planned []schema.AtmosVendorSource
		wantErr bool
	}{
		{name: "the written version", planned: planned(func(*schema.AtmosVendorSource) {})},
		{name: "unrelated edit", planned: planned(func(s *schema.AtmosVendorSource) { s.Tags = []string{"network"} })},
		{name: "another source", planned: planned(func(s *schema.AtmosVendorSource) { s.Source = "github.com/acme/vpc" }), wantErr: true},
		{name: "another version", planned: planned(func(s *schema.AtmosVendorSource) { s.Version = "1.0.0" }), wantErr: true},
		{name: "another target", planned: planned(func(s *schema.AtmosVendorSource) { s.Targets = schema.AtmosVendorTargets{{Path: "eks"}} }), wantErr: true},
		{name: "another base path", planned: planned(func(s *schema.AtmosVendorSource) { s.TargetBasePath = "" }), wantErr: true},
		{name: "targets removed", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := &SourceUpdateResult{File: "vendor.yaml", Component: "vpc", Status: StatusUpdated, LatestVersion: "1.1.0", Declared: &declared}
			err := result.CheckPlannedSources(tt.planned)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errUtils.ErrVendorSourceChanged)
			assert.ErrorContains(t, err, "vpc")
		})
	}

	upToDate := &SourceUpdateResult{Component: "vpc", Status: StatusUpToDate, LatestVersion: "0.9.0", Declared: &declared}
	require.NoError(t, upToDate.CheckPlannedSources([]schema.AtmosVendorSource{declared}), "an unchanged source keeps its declared version")
	require.NoError(t, (&SourceUpdateResult{Component: "vpc"}).CheckPlannedSources(nil), "a component.yaml source has nothing to compare")
}

// TestUpdateRecordsDeclaredSource records what a later pull must plan, without the base path when
// the edition ignores it, and keeps it out of the JSON report.
func TestUpdateRecordsDeclaredSource(t *testing.T) {
	for edition, wantBasePath := range map[string]string{"": "components/terraform", "2026-12-01": ""} {
		file := writeFile(t, t.TempDir(), "vendor.yaml", targetBasePathManifest)
		report, err := Update(&schema.AtmosConfiguration{Edition: edition}, &UpdateParams{VendorFiles: []string{file}, DryRun: true, Lister: newFakeLister()})
		require.NoError(t, err)
		result := resultFor(report, "vpc")
		require.NotNil(t, result)
		require.NotNil(t, result.Declared)
		assert.Equal(t, wantBasePath, result.Declared.TargetBasePath)
		assert.Equal(t, "2.0.0", result.Declared.Version)
		encoded, err := json.Marshal(result)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), `"Declared"`)
	}
}
