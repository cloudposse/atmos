package cloudformation

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/ui"
)

// kindAwsStackSet is the provision-target kind for multi-account/multi-region
// StackSet delivery, matching the aws/s3 packaging-target vocabulary.
const kindAwsStackSet = "aws/stackset"

// errWrapFmt is the shared fmt.Errorf format for wrapping an SDK error with
// this file's stackset-failed sentinel.
const errWrapFmt = "%w: %w"

// defaultPermissionModel is used when a stackset target doesn't set permission_model.
const defaultPermissionModel = "SELF_MANAGED"

// stackSetOperationPollInterval/Timeout bound how long `stackset create/update/
// delete/instances` waits for the async StackSet operation they kick off. Vars
// (not consts) so tests can shrink them.
var (
	stackSetOperationPollInterval = 3 * time.Second
	stackSetOperationTimeout      = 30 * time.Minute
)

// stackSetConfig is the resolved `kind: aws/stackset` provision target.
type stackSetConfig struct {
	Name                  string
	Accounts              []string
	Regions               []string
	PermissionModel       string
	AdministrationRoleArn string
	ExecutionRoleName     string
}

// resolveStackSetTarget finds the single `kind: aws/stackset` provision target,
// or the one named by flagTarget when more than one is declared. Unlike
// apply's implicit direct-deploy default, there is no sensible default here —
// a StackSet target must always be declared explicitly.
func resolveStackSetTarget(provisionSection map[string]any, flagTarget string) (*stackSetConfig, error) {
	targets, _ := provisionSection["targets"].(map[string]any)
	stackSetTargets := make(map[string]map[string]any)
	for name, value := range targets {
		block, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if kind, _ := block["kind"].(string); kind == kindAwsStackSet {
			stackSetTargets[name] = block
		}
	}

	if flagTarget != "" {
		block, ok := stackSetTargets[flagTarget]
		if !ok {
			return nil, fmt.Errorf("%w: %q is not a `kind: aws/stackset` provision target", errUtils.ErrInvalidAwsCloudFormationSettings, flagTarget)
		}
		return stackSetConfigFromTarget(flagTarget, block)
	}

	switch len(stackSetTargets) {
	case 0:
		return nil, errUtils.Build(errUtils.ErrInvalidAwsCloudFormationSettings).
			WithExplanation("No `kind: aws/stackset` provision target is declared.").
			WithHint("Add a `provision.targets.<name>: {kind: aws/stackset, accounts: [...], regions: [...]}` entry.").
			Err()
	case 1:
		for name, block := range stackSetTargets {
			return stackSetConfigFromTarget(name, block)
		}
	}
	return nil, errUtils.Build(errUtils.ErrInvalidAwsCloudFormationSettings).
		WithExplanation("Multiple `kind: aws/stackset` provision targets are declared; selection is ambiguous.").
		WithHint("Pass --target <name> to select one.").
		Err()
}

// stackSetConfigFromTarget extracts a stackSetConfig from a resolved provision target block.
func stackSetConfigFromTarget(name string, block map[string]any) (*stackSetConfig, error) {
	cfg := &stackSetConfig{Name: name, PermissionModel: defaultPermissionModel}
	if v, ok := block["permission_model"].(string); ok && v != "" {
		cfg.PermissionModel = v
	}
	if v, ok := block["administration_role_arn"].(string); ok {
		cfg.AdministrationRoleArn = v
	}
	if v, ok := block["execution_role_name"].(string); ok {
		cfg.ExecutionRoleName = v
	}
	var err error
	cfg.Accounts, err = stackSetTargetStrings(name, "accounts", block["accounts"], stackSetAccountPattern)
	if err != nil {
		return nil, err
	}
	cfg.Regions, err = stackSetTargetStrings(name, "regions", block["regions"], stackSetRegionPattern)
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

var (
	stackSetAccountPattern = regexp.MustCompile(`^[0-9]{12}$`)
	stackSetRegionPattern  = regexp.MustCompile(`^[a-z]{2}(-[a-z0-9]+)+-[0-9]+$`)
)

// stackSetTargetStrings rejects malformed target lists instead of dropping values
// and accidentally creating an empty StackSet. Omitted targeting is intentional.
func stackSetTargetStrings(target, field string, raw any, pattern *regexp.Regexp) ([]string, error) {
	invalid := func() error {
		return fmt.Errorf("%w: provision.targets.%s.%s must contain quoted %s strings (for example accounts: [\"012345678901\"], regions: [\"us-east-2\"])", errUtils.ErrInvalidAwsCloudFormationSettings, target, field, field)
	}
	var items []any
	switch value := raw.(type) {
	case nil:
		return nil, nil
	case string:
		items = []any{value}
	case []any:
		items = value
	case []string:
		for _, item := range value {
			items = append(items, item)
		}
	default:
		return nil, invalid()
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		value, ok := item.(string)
		if !ok || !pattern.MatchString(value) {
			return nil, invalid()
		}
		result = append(result, value)
	}
	return result, nil
}

// runStackSetCreate creates the StackSet, then creates stack instances in the
// configured accounts/regions when any are declared.
func runStackSetCreate(ctx context.Context, client CloudFormationClient, spec *stackSpec, ssCfg *stackSetConfig, summary map[string]any) (map[string]any, error) {
	// Validate instance targeting before creating the StackSet to avoid leaving
	// an empty StackSet behind when the instance request cannot be supported.
	if len(ssCfg.Accounts) > 0 && len(ssCfg.Regions) > 0 {
		if err := validateStackSetInstancePermissionModel(cfntypes.PermissionModels(ssCfg.PermissionModel)); err != nil {
			return summary, err
		}
	}
	_, err := client.CreateStackSet(ctx, &cloudformation.CreateStackSetInput{
		StackSetName:          awsString(spec.StackName),
		TemplateBody:          stackSetTemplateBody(spec),
		TemplateURL:           nilIfEmpty(spec.TemplateURL),
		Parameters:            spec.Parameters,
		Capabilities:          spec.Capabilities,
		Tags:                  spec.Tags,
		PermissionModel:       cfntypes.PermissionModels(ssCfg.PermissionModel),
		AdministrationRoleARN: nilIfEmpty(ssCfg.AdministrationRoleArn),
		ExecutionRoleName:     nilIfEmpty(ssCfg.ExecutionRoleName),
	})
	if err != nil {
		return summary, fmt.Errorf(errWrapFmt, errUtils.ErrAwsCloudFormationStackSetFailed, err)
	}
	_ = data.Writeln(fmt.Sprintf("%s: stackset created", spec.StackName))
	summary["stackset_name"] = spec.StackName

	if len(ssCfg.Accounts) == 0 || len(ssCfg.Regions) == 0 {
		return summary, nil
	}
	return runStackSetInstancesCreate(ctx, client, spec.StackName, ssCfg, summary)
}

// runStackSetInstancesCreate creates stack instances for a StackSet in the
// configured accounts/regions and waits for the operation to finish.
func runStackSetInstancesCreate(ctx context.Context, client CloudFormationClient, stackSetName string, ssCfg *stackSetConfig, summary map[string]any) (map[string]any, error) {
	out, err := client.CreateStackInstances(ctx, &cloudformation.CreateStackInstancesInput{
		StackSetName: awsString(stackSetName),
		Accounts:     ssCfg.Accounts,
		Regions:      ssCfg.Regions,
	})
	if err != nil {
		return summary, fmt.Errorf(errWrapFmt, errUtils.ErrAwsCloudFormationStackSetFailed, err)
	}
	status, err := pollStackSetOperation(ctx, client, stackSetName, stringValue(out.OperationId))
	summary["operation_status"] = string(status)
	if err != nil {
		return summary, err
	}
	_ = data.Writeln(fmt.Sprintf("%s: %d instance(s) across %d region(s): %s", stackSetName, len(ssCfg.Accounts)*len(ssCfg.Regions), len(ssCfg.Regions), status))
	return summary, nil
}

// runStackSetUpdate updates the StackSet's template/parameters/capabilities and
// waits for the update operation to propagate to every existing stack instance.
func runStackSetUpdate(ctx context.Context, client CloudFormationClient, spec *stackSpec, ssCfg *stackSetConfig, summary map[string]any) (map[string]any, error) {
	out, err := client.UpdateStackSet(ctx, &cloudformation.UpdateStackSetInput{
		StackSetName:          awsString(spec.StackName),
		TemplateBody:          stackSetTemplateBody(spec),
		TemplateURL:           nilIfEmpty(spec.TemplateURL),
		Parameters:            spec.Parameters,
		Capabilities:          spec.Capabilities,
		Tags:                  spec.Tags,
		PermissionModel:       cfntypes.PermissionModels(ssCfg.PermissionModel),
		AdministrationRoleARN: nilIfEmpty(ssCfg.AdministrationRoleArn),
		ExecutionRoleName:     nilIfEmpty(ssCfg.ExecutionRoleName),
	})
	if err != nil {
		return summary, fmt.Errorf(errWrapFmt, errUtils.ErrAwsCloudFormationStackSetFailed, err)
	}
	status, err := pollStackSetOperation(ctx, client, spec.StackName, stringValue(out.OperationId))
	summary["operation_status"] = string(status)
	if err != nil {
		return summary, err
	}
	_ = data.Writeln(fmt.Sprintf("%s: stackset updated (%s)", spec.StackName, status))
	return summary, nil
}

// runStackSetDelete deletes every stack instance (required before a StackSet
// itself can be deleted), then deletes the StackSet.
func runStackSetDelete(ctx context.Context, client CloudFormationClient, stackSetName string, summary map[string]any) (map[string]any, error) {
	// Deletion does not require a local target; use the existing StackSet's model.
	out, err := client.DescribeStackSet(ctx, &cloudformation.DescribeStackSetInput{StackSetName: awsString(stackSetName)})
	if err != nil {
		if isStackSetNotFoundError(err) {
			return reportStackSetAlreadyDeleted(stackSetName, summary), nil
		}
		return summary, fmt.Errorf(errWrapFmt, errUtils.ErrAwsCloudFormationStackSetFailed, err)
	}
	if out.StackSet == nil {
		return summary, fmt.Errorf("%w: DescribeStackSet returned no StackSet for %s", errUtils.ErrAwsCloudFormationStackSetFailed, stackSetName)
	}
	instances, err := listStackSetInstances(ctx, client, stackSetName)
	if err != nil {
		return summary, err
	}
	if len(instances) > 0 {
		if err := validateStackSetInstancePermissionModel(out.StackSet.PermissionModel); err != nil {
			return summary, err
		}
		if err := deleteStackSetInstancesByRegion(ctx, client, stackSetName, instances); err != nil {
			return summary, err
		}
	}

	if _, err := client.DeleteStackSet(ctx, &cloudformation.DeleteStackSetInput{StackSetName: awsString(stackSetName)}); err != nil {
		if isStackSetNotFoundError(err) {
			return reportStackSetAlreadyDeleted(stackSetName, summary), nil
		}
		return summary, fmt.Errorf(errWrapFmt, errUtils.ErrAwsCloudFormationStackSetFailed, err)
	}
	_ = data.Writeln(fmt.Sprintf("%s: stackset deleted", stackSetName))
	summary["stackset_name"] = stackSetName
	return summary, nil
}

// isStackSetNotFoundError reports whether err is CloudFormation's "StackSet does
// not exist" response, which makes deleting it an idempotent no-op.
func isStackSetNotFoundError(err error) bool {
	var notFound *cfntypes.StackSetNotFoundException
	return errors.As(err, &notFound)
}

// reportStackSetAlreadyDeleted is the successful outcome of deleting a StackSet
// that does not exist, matching how stack delete treats a missing stack.
func reportStackSetAlreadyDeleted(stackSetName string, summary map[string]any) map[string]any {
	summary["already_deleted"] = true
	ui.Info(fmt.Sprintf("%s does not exist; nothing to delete", stackSetName))
	return summary
}

// validateStackSetInstancePermissionModel prevents unsupported service-managed
// instance requests. Empty StackSets do not need an instance operation.
func validateStackSetInstancePermissionModel(model cfntypes.PermissionModels) error {
	if model == cfntypes.PermissionModelsServiceManaged {
		return fmt.Errorf("%w: SERVICE_MANAGED StackSet instance targeting is not supported; manage its instances with AWS CloudFormation", errUtils.ErrInvalidAwsCloudFormationSettings)
	}
	return nil
}

// runStackSetInstances lists a StackSet's stack instances.
func runStackSetInstances(ctx context.Context, client CloudFormationClient, stackSetName string, summary map[string]any) (map[string]any, error) {
	instances, err := listStackSetInstances(ctx, client, stackSetName)
	if err != nil {
		return summary, err
	}
	summary["instances"] = instances
	if len(instances) == 0 {
		_ = data.Writeln(fmt.Sprintf("%s: no stack instances", stackSetName))
		return summary, nil
	}
	for i := range instances {
		inst := &instances[i]
		_ = data.Writeln(fmt.Sprintf("  %-14s %-14s %-10s %s", stringValue(inst.Account), stringValue(inst.Region), inst.Status, stringValue(inst.StackId)))
	}
	return summary, nil
}

// listStackSetInstances fetches every stack instance for a StackSet, paginating through NextToken.
func listStackSetInstances(ctx context.Context, client CloudFormationClient, stackSetName string) ([]cfntypes.StackInstanceSummary, error) {
	defer perf.Track(nil, "cloudformation.listStackSetInstances")()

	var instances []cfntypes.StackInstanceSummary
	var nextToken *string
	for {
		out, err := client.ListStackInstances(ctx, &cloudformation.ListStackInstancesInput{
			StackSetName: awsString(stackSetName),
			NextToken:    nextToken,
		})
		if err != nil {
			return nil, fmt.Errorf(errWrapFmt, errUtils.ErrAwsCloudFormationStackSetFailed, err)
		}
		instances = append(instances, out.Summaries...)
		if stringValue(out.NextToken) == "" {
			return instances, nil
		}
		nextToken = out.NextToken
	}
}

// deleteStackSetInstancesByRegion groups instances by region and issues one
// DeleteStackInstances request per region — each scoped to only the accounts
// that actually have an instance in that region — polling each region's
// operation to completion before starting the next. Passing the full,
// independent account and region lists to a single DeleteStackInstances call
// instead evaluates their Cartesian product: for a sparse StackSet (e.g.
// account A only in us-east-1, account B only in us-west-2), that product
// includes account/region pairs with no actual instance, and CloudFormation
// rejects the whole request with StackInstanceNotFoundException before
// DeleteStackSet is ever reached.
func deleteStackSetInstancesByRegion(ctx context.Context, client CloudFormationClient, stackSetName string, instances []cfntypes.StackInstanceSummary) error {
	accountsByRegion := instanceAccountsByRegion(instances)
	regions := make([]string, 0, len(accountsByRegion))
	for region := range accountsByRegion {
		regions = append(regions, region)
	}
	sort.Strings(regions) // deterministic call order across otherwise-identical runs.

	for _, region := range regions {
		out, err := client.DeleteStackInstances(ctx, &cloudformation.DeleteStackInstancesInput{
			StackSetName: awsString(stackSetName),
			Accounts:     accountsByRegion[region],
			Regions:      []string{region},
			RetainStacks: awsBool(false),
		})
		if err != nil {
			return fmt.Errorf(errWrapFmt, errUtils.ErrAwsCloudFormationStackSetFailed, err)
		}
		if _, err := pollStackSetOperation(ctx, client, stackSetName, stringValue(out.OperationId)); err != nil {
			return err
		}
	}
	return nil
}

// instanceAccountsByRegion groups stack instances by region, returning each
// region's unique accounts as a sorted slice.
func instanceAccountsByRegion(instances []cfntypes.StackInstanceSummary) map[string][]string {
	accountSetByRegion := map[string]map[string]bool{}
	for i := range instances {
		region := stringValue(instances[i].Region)
		if accountSetByRegion[region] == nil {
			accountSetByRegion[region] = map[string]bool{}
		}
		accountSetByRegion[region][stringValue(instances[i].Account)] = true
	}

	result := make(map[string][]string, len(accountSetByRegion))
	for region, accountSet := range accountSetByRegion {
		accounts := make([]string, 0, len(accountSet))
		for account := range accountSet {
			accounts = append(accounts, account)
		}
		sort.Strings(accounts)
		result[region] = accounts
	}
	return result
}

// pollStackSetOperation polls DescribeStackSetOperation until the operation
// reaches a terminal status (SUCCEEDED/FAILED/STOPPED).
func pollStackSetOperation(ctx context.Context, client CloudFormationClient, stackSetName, operationID string) (cfntypes.StackSetOperationStatus, error) {
	ctx, cancel := withDefaultTimeout(ctx, stackSetOperationTimeout)
	defer cancel()
	for {
		out, err := client.DescribeStackSetOperation(ctx, &cloudformation.DescribeStackSetOperationInput{
			StackSetName: awsString(stackSetName),
			OperationId:  awsString(operationID),
		})
		if err != nil {
			return "", fmt.Errorf(errWrapFmt, errUtils.ErrAwsCloudFormationStackSetFailed, err)
		}
		if out.StackSetOperation == nil {
			return "", fmt.Errorf("%w: DescribeStackSetOperation returned no operation for %s", errUtils.ErrAwsCloudFormationStackSetFailed, operationID)
		}

		status := out.StackSetOperation.Status
		switch status {
		case cfntypes.StackSetOperationStatusSucceeded:
			return status, nil
		case cfntypes.StackSetOperationStatusFailed, cfntypes.StackSetOperationStatusStopped:
			return status, fmt.Errorf("%w: stackset operation %s ended in status %s", errUtils.ErrAwsCloudFormationStackSetFailed, operationID, status)
		}

		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return status, fmt.Errorf("%w: timed out waiting for stackset operation: %w", errUtils.ErrAwsCloudFormationStackSetFailed, ctx.Err())
			}
			return status, ctx.Err()
		case <-time.After(stackSetOperationPollInterval):
		}
	}
}

// nilIfEmpty returns nil for an empty string, or a pointer to s otherwise —
// several StackSet SDK fields distinguish "not set" from "set to empty".
func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
