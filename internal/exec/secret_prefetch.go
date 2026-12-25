package exec

import (
	"context"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/policy/admission"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/secrets"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// secretPrefetchFilter returns the `!secret` expression that processCustomTagsWithContext would
// evaluate for a whole string value, or false when it would leave the value alone or the policy
// gate denies it. It follows the same steps in the same order (explicit-tag literals, the skip
// list, origin attribution, then admission), so a prefetch never reads a secret that evaluation
// would not. A `!secret` embedded in surrounding text is left out: it is resolved on its own.
func secretPrefetchFilter(strict bool, skip []string) secrets.PrefetchFilter {
	return func(value string) (string, bool) {
		input := value
		if source, tagged := yamlsource.Decode(value); tagged {
			if source.Tag != u.AtmosYamlFuncSecret {
				return "", false
			}
			guard.RememberValue(source.Expression(), guard.ValueOrigin(value))
			input = source.Expression()
		} else if strict {
			return "", false
		}
		if !matchesPrefix(input, u.AtmosYamlFuncSecret, skip) {
			return "", false
		}
		return input, admission.FunctionValue(context.Background(), u.AtmosYamlFuncSecret, input) == nil
	}
}
