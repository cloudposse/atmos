package output

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	tfplugin "github.com/cloudposse/atmos/pkg/terraform/plugin"
)

// EnvironmentSetup handles environment variable configuration for terraform execution.
type EnvironmentSetup interface {
	// SetupEnvironment prepares environment variables for terraform execution.
	SetupEnvironment(config *ComponentConfig, authContext *schema.AuthContext) (map[string]string, error)
}

// defaultEnvironmentSetup is the default implementation of EnvironmentSetup.
type defaultEnvironmentSetup struct{}

// prohibitedEnvVars are environment variables that should not be passed to terraform-exec.
var prohibitedEnvVars = []string{
	"TF_CLI_ARGS",
	"TF_INPUT",
	"TF_IN_AUTOMATION",
	"TF_LOG",
	"TF_LOG_CORE",
	"TF_LOG_PATH",
	"TF_LOG_PROVIDER",
	"TF_REATTACH_PROVIDERS",
	"TF_APPEND_USER_AGENT",
	"TF_WORKSPACE",
	"TF_DISABLE_PLUGIN_TLS",
	"TF_SKIP_PROVIDER_VERIFY",
}

// prohibitedEnvVarPrefixes are prefixes for environment variables that should not be passed.
var prohibitedEnvVarPrefixes = []string{
	"TF_VAR_",
	"TF_CLI_ARGS_",
}

// SetupEnvironment prepares environment variables for terraform execution.
// It merges environment variables from:
// 1. Parent process (filtered to exclude terraform-exec prohibited vars)
// 2. Auth context (AWS credentials)
// 3. Component's env section.
func (s *defaultEnvironmentSetup) SetupEnvironment(config *ComponentConfig, authContext *schema.AuthContext) (map[string]string, error) {
	defer perf.Track(nil, "output.defaultEnvironmentSetup.SetupEnvironment")()
	return setupOutputEnvironment(config, authContext, true)
}

// setupOutputEnvironment keeps Terraform runner filtering separate from plugin evaluation.
func setupOutputEnvironment(config *ComponentConfig, authContext *schema.AuthContext, runner bool) (map[string]string, error) {
	environMap := evaluationBaseEnvironment(config.BaseEnvironment)
	if runner {
		environMap = outputBaseEnvironment(config.BaseEnvironment)
	}

	// Add auth-based environment variables if authContext is provided.
	if authContext != nil && authContext.AWS != nil {
		if authContext.AWS.EnvDelivery {
			return nil, fmt.Errorf("%w for identity %q", errUtils.ErrUnsupportedEnvDelivery, authContext.AWS.Profile)
		}
		log.Debug(
			"Adding auth-based environment variables",
			"profile", authContext.AWS.Profile,
			"credentials_file", authContext.AWS.CredentialsFile,
			"config_file", authContext.AWS.ConfigFile,
		)

		environMap = awsCloud.PrepareEnvironment(
			environMap,
			authContext.AWS.Profile,
			authContext.AWS.CredentialsFile,
			authContext.AWS.ConfigFile,
			authContext.AWS.Region,
		)
		// The S3 backend is initialized by `terraform output` as well as by
		// plan/apply. Preserve the identity endpoint so post-execution hooks
		// keep reading emulator-backed state instead of falling back to AWS.
		if authContext.AWS.EndpointURL != "" {
			environMap["AWS_ENDPOINT_URL_S3"] = authContext.AWS.EndpointURL
		}
	}

	if runner {
		mergeOutputComponentEnvironment(environMap, config.Env)
	} else {
		for key, value := range config.Env {
			environMap[key] = fmt.Sprint(value)
		}
	}

	// When components.terraform.init.pass_vars is enabled, export the component's
	// vars as TF_VAR_* so the internal `terraform init` (run while resolving
	// !terraform.output) can satisfy init-time variable dependencies — e.g. a
	// module whose `version`/`source` is bound to var.foo. The main terraform
	// path passes -var-file on init for this; terraform-exec cannot pass a var-file
	// to init, so vars are forwarded through the environment instead. Note that
	// terraform-exec also refuses TF_VAR_* in SetEnv (issue #3231), so the executor
	// hands these entries to the init subprocess only (see withVarsInit) and strips
	// them from the environment given to the terraform-exec runner. See issue #1412.
	if config.PassVars && len(config.Vars) > 0 {
		addTerraformVarsToEnv(environMap, config.Vars)
	}

	log.Debug(
		"Resolved final environment variables",
		"count", len(environMap),
	)
	return environMap, nil
}

func evaluationBaseEnvironment(base []string) map[string]string {
	if base == nil {
		base = os.Environ()
	}
	environment := make(map[string]string, len(base))
	for _, entry := range base {
		if key, value, ok := strings.Cut(entry, "="); ok {
			environment[key] = value
		}
	}
	return environment
}

// configurePluginCache applies the shared provider-cache policy to an internal
// terraform-output subprocess. A component-specific override wins; otherwise
// it preserves the command path's OS environment then atmos.yaml global-env
// precedence. Resolved component env normally includes the global env, so the
// override helper distinguishes an inherited value from a component override.
func configurePluginCache(atmosConfig *schema.AtmosConfiguration, config *ComponentConfig, environMap map[string]string) tfplugin.Cache {
	override, overrideSet := pluginCacheOverride(atmosConfig, config)
	cache := tfplugin.Resolve(atmosConfig, override, overrideSet)

	if cache.Automatic {
		for key, value := range cache.Environment {
			environMap[key] = value
		}
		return cache
	}

	// An explicit global setting may not be present in config.Env when this
	// package is called directly, so always make the resolved override visible
	// to the child process.
	if overrideSet && cache.Directory != "" {
		environMap[tfplugin.CacheDirEnv] = cache.Directory
	}
	return cache
}

func pluginCacheOverride(atmosConfig *schema.AtmosConfiguration, config *ComponentConfig) (string, bool) {
	if config != nil && config.Env != nil {
		if value, ok := config.Env[tfplugin.CacheDirEnv]; ok {
			configured := fmt.Sprintf("%v", value)
			if atmosConfig == nil || atmosConfig.Env[tfplugin.CacheDirEnv] != configured {
				return configured, true
			}
		}
	}
	if value, ok := os.LookupEnv(tfplugin.CacheDirEnv); ok {
		return value, true
	}
	if atmosConfig != nil {
		value, ok := atmosConfig.Env[tfplugin.CacheDirEnv]
		return value, ok
	}
	return "", false
}

// addTerraformVarsToEnv writes each component var into environMap as a TF_VAR_*
// entry. String values are passed through verbatim; all other types (bool,
// number, list, map) are JSON-encoded, which Terraform/OpenTofu accept for the
// corresponding variable types. Existing TF_VAR_* entries are not overwritten so
// that an explicit env-section override always wins.
func addTerraformVarsToEnv(environMap map[string]string, vars map[string]any) {
	for name, value := range vars {
		key := "TF_VAR_" + name
		if _, exists := environMap[key]; exists {
			continue
		}
		environMap[key] = encodeTerraformVarValue(value)
	}
}

// encodeTerraformVarValue renders a single var value for a TF_VAR_* environment
// variable. Strings are used as-is; everything else is JSON-encoded, falling back
// to fmt formatting if JSON marshaling fails.
func encodeTerraformVarValue(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	return string(encoded)
}

// outputBaseEnvironment preserves an explicit empty environment and filters runner-owned settings.
func outputBaseEnvironment(base []string) map[string]string {
	if base == nil {
		return envpkg.EnvironToMapFiltered(prohibitedEnvVars, prohibitedEnvVarPrefixes)
	}
	environment := make(map[string]string)
	for _, entry := range base {
		if key, value, ok := strings.Cut(entry, "="); ok {
			environment[key] = value
		}
	}
	for _, key := range prohibitedEnvVars {
		delete(environment, key)
	}
	for key := range environment {
		for _, prefix := range prohibitedEnvVarPrefixes {
			if strings.HasPrefix(key, prefix) {
				delete(environment, key)
			}
		}
	}
	return environment
}

// mergeOutputComponentEnvironment preserves component overrides while excluding CLI arguments.
func mergeOutputComponentEnvironment(environMap map[string]string, environment map[string]any) {
	// Add/override environment variables from the component's env section.
	if len(environment) > 0 {
		log.Debug(
			"Adding environment variables from component",
			"source", "env section",
			"count", len(environment),
		)
		for k, v := range environment {
			// Terraform-exec owns CLI arguments for its internal output command.
			if k == "TF_CLI_ARGS" || strings.HasPrefix(k, "TF_CLI_ARGS_") {
				continue
			}
			environMap[k] = fmt.Sprintf("%v", v)
		}
	}
}
