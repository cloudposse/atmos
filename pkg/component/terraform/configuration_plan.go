package terraform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/configuration"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// freshPlanName is the file `deploy` writes the plan it generates for verification to.
const freshPlanName = "new.plan"

const configurationPlanSuffix = ".atmos.json"

// configurationPlanVersion is bumped whenever the stored binding changes shape.
const configurationPlanVersion = 5

// subcommandPlan names the Terraform plan command.
const subcommandPlan = "plan"

// planBindingSuffix names the binding of a default saved plan, which Atmos writes as "*.planfile".
const planBindingSuffix = ".planfile" + configurationPlanSuffix

// configurationPlan is the private record stored beside a saved plan. It binds the plan to the
// exact preparation it was made from. Evaluated inputs and backend settings are not stored:
// the plan file already embodies the inputs, and the backend is re-resolved at apply time and
// compared by BackendDigest, so credentials in backend settings never reach this file.
//
// RebuildDigest and LockDigest let a runner that holds only the restored artifacts prove that a
// workdir it re-provisioned from the checkout equals the reviewed one: RebuildDigest covers the
// files restoration regenerates (module source and generated files, not the plan, its record,
// variable files, state, or the lock file), and LockDigest the provider lock file ("" when absent).
type configurationPlan struct {
	Version                                                                               int
	Stack, Component, Identity, EngineDigest, PlanDigest, WorkingDirectory, WorkingDigest string
	// WorkingIdentity binds a relative working_directory override to its checkout-relative location.
	// Older records omit it and remain bound to their original absolute directory.
	WorkingIdentity                          string
	BackendDigest, RebuildDigest, LockDigest string
	// Modules records that the reviewed workdir held downloaded child modules, which RebuildDigest covers.
	// A rebuild downloads them again before verification. Older records omit it.
	Modules  bool `json:",omitempty"`
	Prepared *schema.PreparedComponentConfiguration
	// SensitiveDigest binds the bytes of every sensitive generated file, including files the working
	// directory digest excludes, such as those below a Terragrunt cache.
	SensitiveDigest string
	// StackEnvironmentDigest binds stack overrides when apply reuses filtered plan execution.
	StackEnvironmentDigest string
	// PublicFiles binds each non-sensitive generated file by presence and digest. Bytes are never
	// stored, because a before-hook can write private values into a file the provider marked public.
	PublicFiles map[string]publicFileRecord
}

// ownsConfigurationPlan reports whether a provider manages this component's saved plans.
// Their plan files are reviewed artifacts bound to a record, not ephemeral scratch files.
func ownsConfigurationPlan(info *schema.ConfigAndStacksInfo) bool {
	return schema.ConfigurationOwned(info.ComponentSettingsSection)
}

// usesConfigurationPlan reports whether the invocation applies a saved plan. A downloaded
// StoredPlanFile alone does not: it is a reference that `deploy` compares a fresh plan against, and
// the fresh plan is what gets applied.
func usesConfigurationPlan(info *schema.ConfigAndStacksInfo) bool {
	return info.UseTerraformPlan || info.PlanFile != ""
}

// dropCIPlanLocation forgets the plan path the CI download hook records while it fetches a stored
// plan for `deploy`, both for deploy itself and for the init, plan and show runs that verify the
// stored plan. An apply may have an explicitly supplied PlanFile even when UseTerraformPlan is
// false, so an apply keeps it.
func dropCIPlanLocation(info *schema.ConfigAndStacksInfo) {
	if info.SubCommand != "apply" && info.PlanFile != "" && !info.UseTerraformPlan && info.StoredPlanFile != "" {
		info.PlanFile = ""
	}
}

func planRuntime(config *schema.AtmosConfiguration) (schema.ComponentConfigurationPlanRuntime, error) {
	runtime, ok := config.ComponentConfigurations.(schema.ComponentConfigurationPlanRuntime)
	if !ok {
		return nil, fmt.Errorf("%w: provider cannot bind saved plans", errUtils.ErrPluginUnsupportedExtension)
	}
	return runtime, nil
}

func configurationPlanPath(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) string {
	if info.PlanFile != "" {
		if filepath.IsAbs(info.PlanFile) {
			return info.PlanFile
		}
		return filepath.Join(ConstructTerraformComponentWorkingDir(config, info), info.PlanFile)
	}
	return ConstructTerraformComponentPlanfilePath(config, info)
}

// restoreConfigurationPlan verifies the reviewed artifact before returning its original preparation.
// It requires the working directory the plan ran in, byte for byte, including its variable file; a
// runner that holds only the restored artifacts goes through restoreOrRebuildConfigurationPlan instead,
// which re-provisions the directory.
func restoreConfigurationPlan(ctx context.Context, config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (*schema.PreparedComponentConfiguration, error) {
	// The mark on the invocation is sticky, so this call's own result is read from a cleared mark.
	marked, markedVarfile := info.ConfigurationPlanWorkdirExact, info.ConfigurationPlanVarfile
	info.ConfigurationPlanWorkdirExact, info.ConfigurationPlanVarfile = false, nil
	prepared, err := restoreSettledConfigurationPlan(ctx, config, info)
	exact := info.ConfigurationPlanWorkdirExact
	if !exact {
		info.ConfigurationPlanVarfile = markedVarfile
	}
	info.ConfigurationPlanWorkdirExact = marked || exact
	if err != nil {
		return nil, err
	}
	if !exact {
		return nil, fmt.Errorf("%w: reviewed working directory changed", errUtils.ErrPlanVerificationFailed)
	}
	return prepared, nil
}

// restoreSettledConfigurationPlan verifies the reviewed artifact against a working directory that needs
// no rebuild: the one the plan ran in, or a rebuild of it that was already verified.
func restoreSettledConfigurationPlan(ctx context.Context, config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (*schema.PreparedComponentConfiguration, error) {
	prepared, rebuild, err := restoreOrRebuildConfigurationPlan(ctx, config, info)
	if err != nil {
		return nil, err
	}
	if rebuild != nil {
		return nil, fmt.Errorf("%w: reviewed working directory changed", errUtils.ErrPlanVerificationFailed)
	}
	return prepared, nil
}

// restoreOrRebuildConfigurationPlan verifies everything about a reviewed plan that does not depend on
// the working directory: the record's coordinates, the plan bytes, the engine, the provider, options
// and watched sources, and the backend. The directory itself is then either the retained one (its
// digest equals the reviewed digest), or it holds nothing but the restored artifacts and must be
// re-provisioned (a non-nil rebuild), or it is unverifiable and the plan is rejected.
func restoreOrRebuildConfigurationPlan(ctx context.Context, config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (*schema.PreparedComponentConfiguration, *reviewedRebuild, error) {
	if !restoresConfigurationPlan(info) {
		return nil, nil, fmt.Errorf("%w: plugin saved plans require direct apply of the original artifact", errUtils.ErrPluginUnsupportedExtension)
	}
	if _, err := planRuntime(config); err != nil {
		return nil, nil, err
	}
	path := configurationPlanPath(config, info)
	plan, err := loadConfigurationPlan(path, info)
	if err != nil {
		return nil, nil, err
	}
	if err := bindReviewedWorkdirIdentity(config, info, plan); err != nil {
		return nil, nil, err
	}
	if err := rejectExtraArgumentsDataDir(plan.Prepared.Execution); err != nil {
		return nil, nil, err
	}
	if err := verifyReviewedArtifacts(ctx, config, info, plan, path); err != nil {
		return nil, nil, err
	}
	rebuild, err := restoreReviewedWorkdir(info, plan, path, effectiveDataDir(config, info))
	if err != nil {
		return nil, nil, err
	}
	// Terraform runs inside the workdir, so a path relative to the project would not resolve there.
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, err
	}
	info.ConfigurationPlanImplicit = info.ConfigurationPlanImplicit || info.PlanFile == ""
	info.UseTerraformPlan = true
	info.PlanFile = absolute
	return plan.Prepared, rebuild, nil
}

// bindReviewedWorkdirIdentity checks that the working directory is the one the plan ran in and records its
// path. A plan saved without a working identity has nothing to check.
func bindReviewedWorkdirIdentity(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, plan *configurationPlan) error {
	if plan.WorkingIdentity == "" {
		return nil
	}
	workdir := filepath.Clean(ConstructTerraformComponentWorkingDir(config, info))
	if relativeWorkdirIdentity(config, info, workdir) != plan.WorkingIdentity {
		return fmt.Errorf("%w: reviewed working directory changed", errUtils.ErrPlanVerificationFailed)
	}
	plan.WorkingDirectory = workdir
	return nil
}

// restoreReviewedWorkdir settles the reviewed plan's working directory. A retained workdir gets the
// reviewed bytes of its sensitive files back and needs no rebuild; any other workdir must be rebuilt.
func restoreReviewedWorkdir(info *schema.ConfigAndStacksInfo, plan *configurationPlan, path, dataDir string) (*reviewedRebuild, error) {
	retained, err := reviewedWorkdirRetained(info, plan, path, dataDir)
	if err != nil {
		return nil, err
	}
	if !retained {
		return newReviewedRebuild(info, plan, path, dataDir)
	}
	// The retained workdir is verified, so it holds the reviewed bytes of sensitive files. A rebuild
	// instead writes them again from a fresh preparation.
	if err := restoreSensitiveContent(plan.WorkingDirectory, plan.Prepared.Files, plan.SensitiveDigest); err != nil {
		return nil, err
	}
	if err := restorePublicContent(plan.WorkingDirectory, plan.Prepared.Files, plan.PublicFiles); err != nil {
		return nil, err
	}
	return nil, nil
}

// reviewedWorkdirRetained reports whether the working directory still equals the reviewed one, either
// as the workdir the plan ran in or as a verified rebuild of it.
func reviewedWorkdirRetained(info *schema.ConfigAndStacksInfo, plan *configurationPlan, path, dataDir string) (bool, error) {
	varfile := filepath.Join(plan.WorkingDirectory, ConstructTerraformComponentVarfileName(info))
	before, _ := os.ReadFile(varfile)
	retained, err := workdirMatches(plan, path, dataDir)
	// Only the full digest covers the variable file, so only then are its inputs the reviewed ones. The
	// bytes are read on both sides of the comparison: a file that changed while it was digested is not
	// the one the digest describes, so the workdir is then not accepted as exact.
	if err == nil && retained {
		after, _ := os.ReadFile(varfile)
		if bytes.Equal(before, after) {
			info.ConfigurationPlanWorkdirExact, info.ConfigurationPlanVarfile = true, after
		}
	}
	if err != nil || retained {
		return retained, err
	}
	// A rebuild that was verified and then failed in init or apply leaves a workdir that no longer
	// holds only the restored artifacts. It still equals the reviewed rebuild, so a retry may use it.
	return rebuiltWorkdirMatches(info, plan, path, dataDir)
}

// restoresConfigurationPlan reports whether the invocation applies a reviewed artifact. The downloaded
// stored plan that `deploy` verifies against is never applied itself, so it must not be the plan to apply.
func restoresConfigurationPlan(info *schema.ConfigAndStacksInfo) bool {
	return (info.StoredPlanFile == "" || info.StoredPlanFile != info.PlanFile) && (info.SubCommand == "apply" || info.SubCommand == "deploy")
}

// loadConfigurationPlan reads the companion binding and checks it targets this component.
func loadConfigurationPlan(path string, info *schema.ConfigAndStacksInfo) (*configurationPlan, error) {
	if err := requireSavedPlan(path, info); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path + configurationPlanSuffix)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, missingPlanRecordError(path, info)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: plugin plan binding cannot be read: %w", errUtils.ErrPlanVerificationFailed, err)
	}
	return decodeConfigurationPlan(data, info)
}

// SnapshotPlanRecord preserves the binding of a saved plan before a one-use
// approval is consumed. Normal apply still verifies the engine and workdir.
func SnapshotPlanRecord(source, snapshot string, info *schema.ConfigAndStacksInfo) error {
	defer perf.Track(nil, "terraform.SnapshotPlanRecord")()
	root, err := os.OpenRoot(filepath.Dir(source))
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.Base(source) + configurationPlanSuffix
	stat, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) && !ownsConfigurationPlan(info) {
		return nil
	}
	if err != nil || !stat.Mode().IsRegular() {
		return errUtils.ErrPlanVerificationFailed
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return err
	}
	plan, err := decodeConfigurationPlan(data, info)
	if err != nil {
		return err
	}
	digest, err := fileDigest(snapshot)
	if err != nil {
		return err
	}
	if digest != plan.PlanDigest {
		return errUtils.ErrPlanVerificationFailed
	}
	return writePlanBinding(snapshot+configurationPlanSuffix, data)
}

func decodeConfigurationPlan(data []byte, info *schema.ConfigAndStacksInfo) (*configurationPlan, error) {
	var plan configurationPlan
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&plan); err != nil {
		return nil, errUtils.ErrPlanVerificationFailed
	}
	if plan.Version != configurationPlanVersion || plan.Prepared == nil || plan.Stack != info.Stack || plan.Component != info.ComponentFromArg {
		return nil, errUtils.ErrPlanVerificationFailed
	}
	// The stored record omits inputs; the plan file already carries every value Terraform applies.
	plan.Prepared.Inputs = map[string]any{}
	return &plan, nil
}

// requireSavedPlan explains an absent plan file in terms of what the user did, not of file access.
func requireSavedPlan(path string, info *schema.ConfigAndStacksInfo) error {
	if _, err := os.Stat(path); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if info.PlanFile != "" {
		return errUtils.Build(errUtils.ErrSavedPlanNotFound).
			WithExplanationf("The plan file `%s` does not exist.", path).
			WithHintf("Create it with `atmos terraform plan %s -s %s -- -out=%s`.", info.ComponentFromArg, info.Stack, path).
			Err()
	}
	return errUtils.Build(errUtils.ErrSavedPlanNotFound).
		WithExplanationf("Component `%s` in stack `%s` has no saved plan. It was never planned, or its plan was already applied or replaced by a later apply.", info.ComponentFromArg, info.Stack).
		WithHintf("Run `atmos terraform plan %s -s %s` first, then apply with `--from-plan`.", info.ComponentFromArg, info.Stack).
		Err()
}

// missingPlanRecordError reports a plan file that Atmos did not create for this component.
func missingPlanRecordError(path string, info *schema.ConfigAndStacksInfo) error {
	return errUtils.Build(errUtils.ErrSavedPlanNotFound).
		WithExplanationf("The plan file `%s` has no Atmos plan record (`%s%s`). Plugin-managed components apply only plans created by `atmos terraform plan`, because the record proves what was reviewed.", path, filepath.Base(path), configurationPlanSuffix).
		WithHintf("Run `atmos terraform plan %s -s %s -- -out=%s` and apply that file.", info.ComponentFromArg, info.Stack, path).
		Err()
}

// configurationArtifactMatches reports whether the plan file, engine binary, and working directory path are unchanged.
func configurationArtifactMatches(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, plan *configurationPlan, path string) (bool, error) {
	digest, err := fileDigest(path)
	if err != nil {
		return false, err
	}
	engine, err := fileDigest(info.Command)
	if err != nil {
		return false, err
	}
	workdir := filepath.Clean(ConstructTerraformComponentWorkingDir(config, info))
	return digest == plan.PlanDigest && engine == plan.EngineDigest && workdir == plan.WorkingDirectory, nil
}

// verifyReviewedArtifacts checks everything about a reviewed plan that does not depend on the working
// directory: provider identity and watched sources, plan bytes, engine, and backend.
func verifyReviewedArtifacts(ctx context.Context, config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, plan *configurationPlan, path string) error {
	if err := verifyPlanStackEnvironment(info, plan); err != nil {
		return err
	}
	runtime, err := planRuntime(config)
	if err != nil {
		return err
	}
	identity, err := runtime.PlanIdentity(ctx, info, plan.Prepared.Sources)
	if err != nil {
		return err
	}
	artifactMatches, err := configurationArtifactMatches(config, info, plan, path)
	if err != nil {
		return err
	}
	if identity != plan.Identity || !artifactMatches {
		return fmt.Errorf("%w: plugin, source, engine, workdir, or reviewed artifact changed; create a new plan", errUtils.ErrPlanVerificationFailed)
	}
	return verifyConfigurationPlanState(ctx, config, info, plan)
}

// workdirMatches reports whether the retained working directory still holds exactly the reviewed
// bytes. A directory that no longer exists simply does not match.
func workdirMatches(plan *configurationPlan, path, dataDir string) (bool, error) {
	workingDigest, err := configurationWorkdirDigest(plan.WorkingDirectory, path, dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return workingDigest == plan.WorkingDigest, nil
}

// recordConfigurationPlan stores a private companion beside the completed plan. It binds the
// configuration Terraform read, which the plan snapshot captured before any after hook ran.
func recordConfigurationPlan(ctx context.Context, config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, execCtx *componentExecContext, args []string) error {
	path := recordedPlanPath(info, execCtx, args)
	if path == "" {
		return nil
	}
	snapshot, err := execCtx.reviewedSnapshot(ctx, config, info, path)
	if err != nil {
		return err
	}
	plan, err := newConfigurationPlan(config, info, execCtx, snapshot, path)
	if err != nil {
		return err
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	return writePlanBinding(path+configurationPlanSuffix, data)
}

// recordedPlanPath returns the plan file to bind, or empty when this invocation produces none.
func recordedPlanPath(info *schema.ConfigAndStacksInfo, execCtx *componentExecContext, args []string) string {
	if !bindsPlan(info, execCtx) {
		return ""
	}
	return plannedOutputPath(execCtx.componentPath, args)
}

// bindsPlan reports whether this invocation produces a plan that is bound to its configuration.
func bindsPlan(info *schema.ConfigAndStacksInfo, execCtx *componentExecContext) bool {
	return execCtx.preparedConfiguration != nil && !info.DryRun && info.SubCommand == subcommandPlan
}

// newConfigurationPlan binds the snapshot to the digests of the plan, engine, and working directory.
func newConfigurationPlan(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, execCtx *componentExecContext, snapshot *planSnapshot, path string) (*configurationPlan, error) {
	if snapshot.planDigest == "" {
		return nil, fmt.Errorf("%w: plan was not observed as written by this run", errUtils.ErrPlanVerificationFailed)
	}
	planDigest, err := fileDigest(path)
	if err != nil {
		return nil, err
	}
	if snapshot.planDigest != planDigest {
		return nil, fmt.Errorf("%w: plan file changed after Terraform wrote it", errUtils.ErrPlanVerificationFailed)
	}
	engineDigest, err := fileDigest(info.Command)
	if err != nil {
		return nil, err
	}
	// The engine that produced the plan is the one observed around the subprocess, not the one present now.
	if snapshot.engineDigest != "" {
		if snapshot.engineDigest != engineDigest {
			return nil, fmt.Errorf("%w: engine changed after Terraform ran", errUtils.ErrPlanVerificationFailed)
		}
		engineDigest = snapshot.engineDigest
	}
	backendDigest, err := backendIdentityDigest(execCtx.preparedConfiguration.Backend)
	if err != nil {
		return nil, err
	}
	stored, public, err := reviewedPlanConfiguration(execCtx.preparedConfiguration, snapshot.publicFiles)
	if err != nil {
		return nil, err
	}
	environmentDigest, err := planStackEnvironmentDigest(info, stored)
	if err != nil {
		return nil, err
	}
	return &configurationPlan{StackEnvironmentDigest: environmentDigest, WorkingDigest: snapshot.workingDigest, Version: configurationPlanVersion, Stack: info.Stack, Component: info.ComponentFromArg, Identity: snapshot.identity, EngineDigest: engineDigest, PlanDigest: planDigest, WorkingDirectory: filepath.Clean(execCtx.workingDir), WorkingIdentity: relativeWorkdirIdentity(config, info, execCtx.workingDir), BackendDigest: backendDigest, RebuildDigest: snapshot.rebuildDigest, LockDigest: snapshot.lockDigest, Modules: snapshot.modules, SensitiveDigest: snapshot.sensitiveDigest, PublicFiles: public, Prepared: stored}, nil
}

// reviewedPlanConfiguration omits inputs and every generated file's bytes, and returns the digests of public files.
func reviewedPlanConfiguration(prepared *schema.PreparedComponentConfiguration, publicFiles string) (*schema.PreparedComponentConfiguration, map[string]publicFileRecord, error) {
	// Inputs and backend values stay out of the record; see configurationPlan. Generated files keep
	// only their place: apply reads their bytes back from the retained workdir, whose digests prove
	// they are the reviewed ones. Public bytes are dropped too, since a hook may have replaced them.
	stored := *prepared
	stored.Inputs, stored.Backend = nil, nil
	stored.Files = withoutContent(stored.Files)
	observed := map[string]publicFileRecord{}
	if publicFiles == "" {
		return &stored, observed, nil
	}
	if err := json.Unmarshal([]byte(publicFiles), &observed); err != nil {
		return nil, nil, err
	}
	for i := range stored.Files {
		if record, ok := observed[stored.Files[i].Path]; ok && !stored.Files[i].Sensitive && !record.Present {
			stored.Files[i].IfExists = "remove"
		}
	}
	return &stored, observed, nil
}

// relativeWorkdirIdentity is set only when an explicit relative override actually resolves
// beneath the checkout root. Absolute and legacy workdirs retain exact-path verification.
func relativeWorkdirIdentity(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, workdir string) string {
	if config == nil || info == nil {
		return ""
	}
	override := workingDirectoryOverride(info)
	if override == "" || filepath.IsAbs(override) {
		return ""
	}
	base, err := filepath.Abs(config.BasePath)
	if err != nil {
		return ""
	}
	actual, err := filepath.Abs(workdir)
	if err != nil {
		return ""
	}
	relative, err := filepath.Rel(base, actual)
	if err != nil || !matchesRelativeWorkdir(relative, override, sourceSubdir(info)) {
		return ""
	}
	return "relative:" + filepath.ToSlash(relative)
}

// sourceSubdir returns the explicit source subdirectory of the component, which plans run inside.
func sourceSubdir(info *schema.ConfigAndStacksInfo) string {
	metadata, _ := info.ComponentSection["metadata"].(map[string]any)
	subdir, _ := metadata["source_subdir"].(string)
	return subdir
}

func matchesRelativeWorkdir(relative, override, subdir string) bool {
	if relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return false
	}
	clean := filepath.Clean(override)
	// A plan with an explicit source subdirectory runs in the module directory below the override.
	return relative == clean || (subdir != "" && relative == filepath.Join(clean, filepath.FromSlash(subdir)))
}

func workingDirectoryOverride(info *schema.ConfigAndStacksInfo) string {
	for _, section := range []string{"metadata", "settings"} {
		values, _ := info.ComponentSection[section].(map[string]any)
		if value, ok := values["working_directory"].(string); ok && value != "" {
			return value
		}
	}
	return ""
}

// backendIdentityDigest hashes the canonical JSON form of backend settings, which only ever need equality.
func backendIdentityDigest(backend map[string]any) (string, error) {
	// Backend values may cross JSON/protobuf boundaries as different Go number
	// types. Hash their exact normalized values so equivalent backends match.
	normalized, err := normalizedBackend(backend)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

func fileDigest(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", planIOError(err)
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", planIOError(err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writePlanBinding(path string, data []byte) error {
	file, temporary, err := configuration.CreateSensitiveTemp(filepath.Dir(path))
	if err != nil {
		return planIOError(err)
	}
	defer os.Remove(temporary)
	if _, err := file.Write(data); err != nil {
		file.Close()
		return planIOError(err)
	}
	if err := file.Close(); err != nil {
		return planIOError(err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return planIOError(err)
	}
	return nil
}

// planIOError wraps a saved-plan filesystem failure while keeping the underlying cause.
func planIOError(err error) error {
	return fmt.Errorf("%w: %w", errUtils.ErrPlanVerificationFailed, err)
}

// verifyConfigurationPlanState rejects a changed backend without reading dependency outputs.
func verifyConfigurationPlanState(ctx context.Context, config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, plan *configurationPlan) error {
	runtime, ok := config.ComponentConfigurations.(schema.ComponentConfigurationStateRuntime)
	if !ok {
		return errUtils.ErrPluginUnsupportedExtension
	}
	state, err := runtime.ResolveState(ctx, info)
	if err != nil {
		return err
	}
	if state == nil || state.BackendType != plan.Prepared.BackendType || state.Workspace != plan.Prepared.Workspace {
		return fmt.Errorf("%w: reviewed backend identity changed", errUtils.ErrPlanVerificationFailed)
	}
	digest, err := backendIdentityDigest(state.Backend)
	if err != nil || digest != plan.BackendDigest {
		return fmt.Errorf("%w: reviewed backend identity changed", errUtils.ErrPlanVerificationFailed)
	}
	// The verified current backend stands in for the one the record deliberately does not store.
	plan.Prepared.Backend = state.Backend
	return nil
}

// stateChangingSubcommands make an earlier saved plan stale once they succeed.
var stateChangingSubcommands = map[string]struct{}{"apply": {}, "deploy": {}, "destroy": {}}

// finishConfigurationPlan removes a saved plan and its record after a successful command made it
// unusable: the plan was applied, or a direct apply changed the state it was made against. Any
// other command leaves the reviewed plan alone, so plan, output, apply --from-plan keeps working.
// An explicit plan path is the user's file, so only its Atmos record is removed.
func finishConfigurationPlan(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) {
	if !ownsConfigurationPlan(info) || info.DryRun {
		return
	}
	// A CI exit-code mapping can report a failed apply as success. The subprocess's own status
	// decides, so a plan whose apply failed (for example on a state lock) can be applied again.
	if info.ExecMetadataRawExitCode != 0 {
		return
	}
	if _, changes := stateChangingSubcommands[info.SubCommand]; !changes {
		return
	}
	canonical := ConstructTerraformComponentPlanfilePath(config, info)
	// A plan file the user named is theirs even when it is the canonical path, so it is kept.
	if info.PlanFile == "" || info.ConfigurationPlanImplicit || filepath.Clean(configurationPlanPath(config, info)) != filepath.Clean(canonical) {
		removeTerraformFile(canonical, "Failed to remove consumed plan file")
	}
	removeTerraformFile(canonical+configurationPlanSuffix, "Failed to remove consumed plan record")
	if info.PlanFile != "" {
		removeTerraformFile(configurationPlanPath(config, info)+configurationPlanSuffix, "Failed to remove consumed plan record")
	}
}

// equalBackendConfiguration compares JSON backend values without losing numeric precision.
func equalBackendConfiguration(left, right map[string]any) bool {
	a, errA := normalizedBackend(left)
	b, errB := normalizedBackend(right)
	return errA == nil && errB == nil && reflect.DeepEqual(a, b)
}

func normalizedBackend(value map[string]any) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return nil, err
	}
	return normalizeBackendNumbers(decoded), nil
}

func normalizeBackendNumbers(value any) any {
	switch typed := value.(type) {
	case json.Number:
		number, ok := new(big.Rat).SetString(string(typed))
		if ok {
			return number
		}
	case map[string]any:
		for key, child := range typed {
			typed[key] = normalizeBackendNumbers(child)
		}
	case []any:
		for index, child := range typed {
			typed[index] = normalizeBackendNumbers(child)
		}
	}
	return value
}
