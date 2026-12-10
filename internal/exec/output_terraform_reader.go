package exec

import (
	"context"
	"fmt"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
	terraformcomponent "github.com/cloudposse/atmos/pkg/component/terraform"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/terraform"
)

// terraformOutputReader reads the root module outputs of a Terraform component from its state, the
// way `!terraform.state` does (FR-007). It lives in this package because the state getter and the
// auth handling are here.
type terraformOutputReader struct{}

func init() {
	output.Register(cfg.TerraformComponentType, terraformOutputReader{})
}

// Contract returns the contract of Terraform: the root module outputs, which have no fixed names.
func (terraformOutputReader) Contract() output.Contract {
	return output.Contract{Type: cfg.TerraformComponentType}
}

// Read fetches all outputs of the component from its state.
func (terraformOutputReader) Read(_ context.Context, req *output.Request) (output.Set, error) {
	defer perf.Track(req.AtmosConfig, "exec.terraformOutputReader.Read")()

	authContext, authManager := terraformLookupAuth(req.AtmosConfig, req.StackInfo)

	whole, err := stateGetter.GetState(req.AtmosConfig, req.Function, req.Ref.Stack, req.Ref.Component,
		terraformcomponent.TerraformAllOutputsExpression, false, authContext, authManager,
		terraform.LookupOptionsFromInfo(req.StackInfo)...)
	if err != nil {
		if isRecoverableTerraformError(err) {
			return output.Set{}, fmt.Errorf("%w: %w", errUtils.ErrOutputNotFound, err)
		}
		return output.Set{}, err
	}

	outputs, _ := whole.(map[string]any)
	values := make(map[string]output.Value, len(outputs))
	for key, value := range outputs {
		values[key] = output.Value{Value: value, Kind: output.KeyOther}
	}
	return output.Set{
		Component: req.Ref.Component,
		Stack:     req.Ref.Stack,
		Type:      cfg.TerraformComponentType,
		Values:    values,
		ReadAt:    time.Now(),
	}, nil
}
