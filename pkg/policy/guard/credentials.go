package guard

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/perf"
)

// CredentialsInput describes credentials Atmos prepares for the invoking command.
type CredentialsInput struct {
	CommandPath []string                        `json:"command_path"`
	Delivery    string                          `json:"delivery"`
	Component   string                          `json:"component,omitempty"`
	Stack       string                          `json:"stack,omitempty"`
	Identity    string                          `json:"identity,omitempty"`
	AWS         *AWSCredentialsInput            `json:"aws,omitempty"`
	Target      *types.VerifiedCredentialTarget `json:"target,omitempty"`
}

// AWSCredentialsInput describes a verified AWS IAM Identity Center target.
type AWSCredentialsInput struct {
	AccountID     string `json:"account_id"`
	PermissionSet string `json:"permission_set"`
}

const (
	CredentialIdentityDelivery    = "identity"
	CredentialEnvironmentDelivery = "environment"
)

type commandPathKey struct{}

// WithCommandPath carries the canonical invoking command to a credential handoff.
func WithCommandPath(ctx context.Context, path []string) context.Context {
	defer perf.Track(nil, "guard.WithCommandPath")()

	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, commandPathKey{}, path)
}

// commandPath returns the canonical invoking command, if explicitly set on ctx.
func commandPath(ctx context.Context) []string {
	if ctx == nil {
		return nil
	}
	path, _ := ctx.Value(commandPathKey{}).([]string)
	return path
}

// Credentials checks a credential handoff before the caller can use the result.
func Credentials(ctx context.Context, input *CredentialsInput) error {
	defer perf.Track(nil, "guard.Credentials")()

	input.CommandPath = commandPath(ctx)
	if input.CommandPath == nil {
		input.CommandPath = []string{}
	}
	if err := evaluate(ctx, "credentials", input); err != nil {
		return &credentialPolicyError{err}
	}
	return nil
}

// UnmanagedEnvironment checks a handoff that explicitly bypasses Atmos authentication.
func UnmanagedEnvironment(ctx context.Context) error {
	defer perf.Track(nil, "guard.UnmanagedEnvironment")()

	enabled, err := Enabled("credentials")
	if err != nil || !enabled {
		return err
	}
	return Credentials(ctx, &CredentialsInput{Delivery: CredentialEnvironmentDelivery})
}

type credentialPolicyError struct{ error }

func (e *credentialPolicyError) Unwrap() error {
	defer perf.Track(nil, "guard.credentialPolicyError.Unwrap")()
	return e.error
}

// IsCredentialPolicyFailure distinguishes a rejected handoff from a cache miss.
func IsCredentialPolicyFailure(err error) bool {
	defer perf.Track(nil, "guard.IsCredentialPolicyFailure")()

	var policyErr *credentialPolicyError
	return errors.As(err, &policyErr)
}

type credentialLaunchCheckKey struct{}

// WithCredentialLaunchCheck carries the admission check for a launcher that
// assembles its final environment after Atmos Auth has prepared it.
func WithCredentialLaunchCheck(ctx context.Context, check func(context.Context, []string) error) context.Context {
	defer perf.Track(nil, "guard.WithCredentialLaunchCheck")()
	return context.WithValue(ctx, credentialLaunchCheckKey{}, check)
}

// LaunchWithCredentials authorizes the effective environment and invokes launch
// only on success. Nil inherits a snapshot of the process environment; a
// non-nil slice is the complete environment. Launch must use the supplied
// snapshot without adding or restoring any environment values.
func LaunchWithCredentials(ctx context.Context, env []string, launch func([]string) error) error {
	defer perf.Track(nil, "guard.LaunchWithCredentials")()

	snapshot := slices.Clone(env)
	if env == nil {
		snapshot = os.Environ()
	}
	if err := checkCredentialLaunch(ctx, slices.Clone(snapshot)); err != nil {
		return err
	}
	return launch(snapshot)
}

func checkCredentialLaunch(ctx context.Context, env []string) error {
	if ctx != nil {
		if check, ok := ctx.Value(credentialLaunchCheckKey{}).(func(context.Context, []string) error); ok && check != nil {
			return check(ctx, env)
		}
	}
	return UnmanagedEnvironment(ctx)
}
