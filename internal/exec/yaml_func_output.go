package exec

import (
	"context"
	"fmt"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/component/output"
	cfg "github.com/cloudposse/atmos/pkg/config"
	fnparser "github.com/cloudposse/atmos/pkg/function/parser"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// outputSourceFunc resolves the component section and the component type of an output source.
// It is a variable so tests can replace the stack loading.
type outputSourceFunc func(atmosConfig *schema.AtmosConfiguration, ref output.ComponentRef, stackInfo *schema.ConfigAndStacksInfo) (map[string]any, string, error)

var (
	// outputRegistry holds the readers of the component types.
	outputRegistry = output.Default()

	// describeOutputSource loads the source component. It does not run YAML functions, so a read
	// never recurses into the source's own functions. It is assigned in init() because describing a
	// component can reach this file again, and a direct initializer would be an initialization cycle.
	describeOutputSource outputSourceFunc

	// commandOutputCache is the cache of the running command. One Atmos process runs one command, so
	// it lives as long as the process. Tests reset it with resetOutputCache.
	commandOutputCache   = output.NewCache()
	commandOutputCacheMu sync.Mutex
)

func init() {
	describeOutputSource = describeSourceComponent
}

// outputCache returns the cache of the running command.
func outputCache() *output.Cache {
	commandOutputCacheMu.Lock()
	defer commandOutputCacheMu.Unlock()

	return commandOutputCache
}

// resetOutputCache starts a new command-scoped cache. Tests call it for isolation.
func resetOutputCache() {
	commandOutputCacheMu.Lock()
	defer commandOutputCacheMu.Unlock()

	commandOutputCache = output.NewCache()
}

// InvalidateComponentOutput drops the cached lookup of a component. Call it after the component
// runs in the same command, so a later reader sees the new value (FR-008b).
func InvalidateComponentOutput(component, stack string) {
	outputCache().Invalidate(output.ComponentRef{Component: component, Stack: stack})
}

func describeSourceComponent(atmosConfig *schema.AtmosConfiguration, ref output.ComponentRef, stackInfo *schema.ConfigAndStacksInfo) (map[string]any, string, error) {
	params := DescribeComponentContextParams{
		AtmosConfig:      atmosConfig,
		Component:        ref.Component,
		Stack:            ref.Stack,
		ProcessTemplates: true,
	}
	if stackInfo != nil {
		if authManager, ok := stackInfo.AuthManager.(auth.AuthManager); ok {
			params.AuthManager = authManager
		}
		params.AuthDisabled = stackInfo.AuthDisabled
	}
	result, err := ExecuteDescribeComponentWithContext(params)
	if err != nil {
		return nil, "", fmt.Errorf("%w: component %q in stack %q: %w", errUtils.ErrOutputComponentNotFound, ref.Component, ref.Stack, err)
	}
	componentType, _ := result.ComponentSection[cfg.ComponentTypeSectionName].(string)
	return result.ComponentSection, componentType, nil
}

// processTagOutputWithContext processes the `!stack.output` YAML function: `!stack.output <component> [<stack>] <key>`.
// It reads one output of a component of any type from the real system (FR-003, FR-007).
func processTagOutputWithContext(
	atmosConfig *schema.AtmosConfiguration,
	input string,
	currentStack string,
	resolutionCtx *ResolutionContext,
	stackInfo *schema.ConfigAndStacksInfo,
) (any, error) {
	defer perf.Track(atmosConfig, "exec.processTagOutputWithContext")()

	log.Debug("Executing Atmos YAML function", "function", input)

	str, err := getStringAfterTag(input, u.AtmosYamlFuncOutput)
	if err != nil {
		return nil, err
	}
	parsed, err := fnparser.ParseTerraform(str)
	if err != nil {
		return nil, err
	}

	ref := output.ComponentRef{Component: parsed.Component, Stack: parsed.Stack}
	if ref.Stack == "" {
		ref.Stack = currentStack
	}
	key := parsed.Expression

	// Detect a cycle: a source that reads the component that reads it.
	if resolutionCtx != nil {
		node := DependencyNode{Component: ref.Component, Stack: ref.Stack, FunctionType: "output", FunctionCall: input}
		if err := resolutionCtx.Push(atmosConfig, node); err != nil {
			return nil, err
		}
		defer resolutionCtx.Pop(atmosConfig)
	}

	set, err := outputCache().Get(context.Background(), ref, func(ctx context.Context) (output.Set, error) {
		loaded, loadErr := readComponentOutputs(ctx, atmosConfig, stackInfo, ref, input)
		// The load runs once for each source in a command, so each lookup is recorded once for Atmos Pro.
		output.RecordRead(ref, &loaded, loadErr)
		return loaded, loadErr
	})
	if err != nil {
		return nil, err
	}
	return set.Get(key)
}

// readComponentOutputs finds the type of the source and asks its reader. It is the cache's load function.
func readComponentOutputs(
	ctx context.Context,
	atmosConfig *schema.AtmosConfiguration,
	stackInfo *schema.ConfigAndStacksInfo,
	ref output.ComponentRef,
	function string,
) (output.Set, error) {
	section, componentType, err := describeOutputSource(atmosConfig, ref, stackInfo)
	if err != nil {
		return output.Set{}, err
	}
	reader, err := outputRegistry.ReaderFor(componentType)
	if err != nil {
		return output.Set{}, err
	}
	set, err := reader.Read(ctx, &output.Request{
		Ref: ref, Function: function, Section: section, AtmosConfig: atmosConfig, StackInfo: stackInfo,
	})
	if err != nil {
		return output.Set{}, err
	}
	set.Type = componentType
	return set, nil
}
