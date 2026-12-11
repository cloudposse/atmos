package yaml

import (
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// UnmarshalWithSources unmarshals YAML into a Go type, keeping each explicit YAML function tag as
// the pipeline's source transport so a later phase can evaluate it. Atmos uses it to parse
// rendered configuration again. Its results must not be returned from public APIs, which use
// u.UnmarshalYAML.
func UnmarshalWithSources[T any](input string) (T, error) {
	defer perf.Track(nil, "yaml.UnmarshalWithSources")()

	return u.UnmarshalYAMLFromFile[T](&schema.AtmosConfiguration{}, input, "")
}
