package terraform

//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=$GOFILE -destination=mock_query_test.go -package=$GOPACKAGE

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	authdeferred "github.com/cloudposse/atmos/pkg/auth/deferred"
	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/process"
	scheduleradapters "github.com/cloudposse/atmos/pkg/scheduler/adapters"
	"github.com/cloudposse/atmos/pkg/schema"
)

// AuthManagerQueryFactory creates an AuthManager for ExecuteTerraformQuery's multi-component
// execution path. This interface allows dependency injection and testing without performing
// real authentication.
type AuthManagerQueryFactory interface {
	Create(identity string, authConfig *schema.AuthConfig, flagSelectValue string, atmosConfig *schema.AtmosConfiguration) (auth.AuthManager, error)
}

// defaultAuthManagerQueryFactory implements AuthManagerQueryFactory using pkg/auth.
type defaultAuthManagerQueryFactory struct{}

func (defaultAuthManagerQueryFactory) Create(identity string, authConfig *schema.AuthConfig, flagSelectValue string, atmosConfig *schema.AtmosConfiguration) (auth.AuthManager, error) {
	defer perf.Track(atmosConfig, "exec.defaultAuthManagerQueryFactory.Create")()

	mergedAuthConfig := auth.CopyGlobalAuthConfig(authConfig)
	return auth.CreateAndAuthenticateManagerWithAtmosConfig(identity, mergedAuthConfig, flagSelectValue, atmosConfig)
}

// authManagerFactory creates an AuthManager from the given parameters.
// Package-level variable to allow test injection.
var authManagerFactory AuthManagerQueryFactory = defaultAuthManagerQueryFactory{}

// ExecuteTerraformQuery executes `atmos terraform <command> --query <yq-expression --stack <stack>`.
func (e *Executor) ExecuteTerraformQuery(info *schema.ConfigAndStacksInfo) error {
	defer perf.Track(nil, "exec.ExecuteTerraformQuery")()
	return e.ExecuteTerraformQueryWithContext(context.Background(), info)
}

// ExecuteTerraformQueryWithContext executes graph-backed multi-component Terraform work.
func (e *Executor) ExecuteTerraformQueryWithContext(ctx context.Context, info *schema.ConfigAndStacksInfo) error {
	defer perf.Track(nil, "exec.ExecuteTerraformQueryWithContext")()
	atmosConfig, err := cfg.InitCliConfigWithContext(ctx, *info, true)
	if err != nil {
		return err
	}

	// Create auth manager for YAML function processing during stack description.
	// Without this, YAML functions like !terraform.state fail when using --all
	// because they cannot access authenticated credentials (e.g., AWS SSO).
	// Fixes: https://github.com/cloudposse/atmos/issues/2081
	authManager, err := createQueryAuthManager(info, &atmosConfig)
	if err != nil {
		return err
	}

	// Inject auth resolver into identity-aware stores so they can lazily resolve
	// credentials on first access. This bridges the store system with the auth system.
	if authManager != nil {
		e.injectTerraformStoreAuthResolver(&atmosConfig, info, authManager)
	}

	stacks, err := e.describeTerraformStacksForExecution(&atmosConfig, info, authManager, info.Components)
	if err != nil {
		return err
	}

	return scheduleradapters.ExecuteTerraform(ctx, scheduleradapters.TerraformOptions{
		AtmosConfig: &atmosConfig,
		Info:        info,
		Stacks:      stacks,
		Executor:    e.executeTerraformQueryComponent,
	})
}

// createQueryAuthManager creates an AuthManager for multi-component execution paths.
// This is needed so that YAML functions (e.g., !terraform.state) can use authenticated
// credentials when ExecuteDescribeStacks processes stack configurations.
// Returns nil AuthManager (no error) if authentication is not configured.
//
// With auth disabled (--identity=false / ATMOS_IDENTITY=false) it records the disabled policy
// on atmosConfig, as `terraform shell` does, so the describe pass skips each component's auth
// section and the scheduled components run with auth disabled. Without it, the describe pass
// rejects a component default identity that is absent from the global auth config.
func createQueryAuthManager(info *schema.ConfigAndStacksInfo, atmosConfig *schema.AtmosConfiguration) (auth.AuthManager, error) {
	defer perf.Track(atmosConfig, "exec.createQueryAuthManager")()

	if info.AuthDisabled || cfg.NormalizeIdentityValue(info.Identity) == cfg.IdentityFlagDisabledValue {
		authdeferred.ConfigureAuth(atmosConfig, cfg.IdentityFlagDisabledValue)
		info.AuthDisabled = true
		log.Debug("Authentication disabled, skipping auth manager for multi-component execution")
		return nil, nil
	}

	authManager, err := authManagerFactory.Create(
		info.Identity, &atmosConfig.Auth, cfg.IdentityFlagSelectValue, atmosConfig,
	)
	if err != nil {
		if errors.Is(err, errUtils.ErrUserAborted) {
			errUtils.Exit(errUtils.ExitCodeSIGINT)
		}
		return nil, fmt.Errorf("create query auth manager: %w", err)
	}

	// Store AuthManager in info so downstream operations can reuse it.
	if authManager != nil {
		info.AuthManager = authManager
		log.Debug("Created AuthManager for multi-component execution")
	}

	return authManager, nil
}

// executeTerraformQueryComponent runs one scheduled Terraform component and captures optional output.
// Per-node lifecycle hooks (user + CI, before and after) are handled one layer up by
// TerraformDispatcher.Dispatch via info.NodeHooks — this function stays hook-unaware.
//
//nolint:gocritic // Match the shared scheduler callback signature.
func (e *Executor) executeTerraformQueryComponent(execution scheduleradapters.TerraformExecution) (scheduleradapters.TerraformExecutionResult, error) {
	info := execution.Info
	opts := []component.ExecutionOption{component.WithProcessContext(execution.Context)}
	if execution.Stdout != nil || execution.Stderr != nil {
		opts = append(opts, component.WithProcessStreams(process.Streams{
			Stdin:  os.Stdin,
			Stdout: execution.Stdout,
			Stderr: execution.Stderr,
		}))
	}

	var stdoutBuf, stderrBuf bytes.Buffer
	if execution.CaptureOutput {
		opts = append(opts, component.WithStdoutCapture(&stdoutBuf), component.WithStderrCapture(&stderrBuf))
	}

	execErr := e.services.ExecuteTerraform(info, opts...)
	return scheduleradapters.TerraformExecutionResult{
		Stdout: stdoutBuf.String(),
		Stderr: stderrBuf.String(),
	}, execErr
}
