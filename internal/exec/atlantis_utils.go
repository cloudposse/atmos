package exec

import (
	"github.com/cloudposse/atmos/pkg/atlantis"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// BuildAtlantisProjectNameFromComponentConfig builds an Atlantis project name from the component config.
func BuildAtlantisProjectNameFromComponentConfig(
	atmosConfig *schema.AtmosConfiguration,
	configAndStacksInfo schema.ConfigAndStacksInfo,
) (string, error) {
	defer perf.Track(atmosConfig, "exec.BuildAtlantisProjectNameFromComponentConfig")()

	return atlantis.ProjectNameFromComponentConfig(atmosConfig, &configAndStacksInfo)
}
