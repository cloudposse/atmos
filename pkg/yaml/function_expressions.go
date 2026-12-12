package yaml

import (
	"github.com/cloudposse/atmos/pkg/perf"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// ConvertToYAMLWithFunctionExpressions converts data to YAML that leaves Atmos, such as command
// output and files that Atmos writes, with every unevaluated YAML function written as Atmos YAML.
// A function that is a whole value becomes its explicit tag, and a function inside larger text,
// which cannot be a tag, becomes its "!tag argument" expression instead of the internal source
// transport. Atmos must not parse the result again to evaluate functions: internal passes that do
// use u.ConvertToYAML, which keeps the transport.
func ConvertToYAMLWithFunctionExpressions(data any, opts ...u.YAMLOptions) (string, error) {
	defer perf.Track(nil, "yaml.ConvertToYAMLWithFunctionExpressions")()

	var options u.YAMLOptions
	if len(opts) > 0 {
		options = opts[0]
	}
	options.PreserveFunctionSources = false
	options.EmbeddedFunctionExpressions = true
	return u.ConvertToYAML(data, options)
}
