package toolchain

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

type (
	InstallDisplay func(label string, run func(io.Writer) error) error
	PackageOptions struct {
		Action         string
		OnlyPackages   bool
		Reinstall      bool
		AsDefault      bool
		MaxConcurrency int
		Display        InstallDisplay
	}
)

// RunPackageRequests handles mixed manifests, returning false when the existing
// native-only command should take over.
func RunPackageRequests(ctx context.Context, args []string, o PackageOptions) (bool, error) {
	defer perf.Track(nil, "toolchain.RunPackageRequests")()
	cfg := GetAtmosConfig()
	specs, err := packageSpecs(args)
	allowNative := !o.OnlyPackages && o.Action == "install"
	if err != nil {
		if allowNative {
			return false, nil
		}
		return true, err
	}
	p := packagePlan{
		cfg: cfg, options: o,
		requests: map[string]string{}, identities: map[string]string{}, namesByIdentity: map[string]string{},
		groups: map[string][]SystemSelection{}, nativeJobByRequest: map[string]string{},
		readyNativeRequests: map[string]bool{},
	}
	for _, spec := range specs {
		if err := p.addSpec(spec, len(args) > 0); err != nil {
			return true, err
		}
	}
	if len(p.requests) == 0 && len(p.pathTools) == 0 && allowNative {
		return false, nil
	}
	if p.invalid != nil {
		return true, p.invalid
	}
	return true, p.execute(ctx, args)
}

const packageStatus = "status"

func packageSpecs(args []string) ([]string, error) {
	if len(args) > 0 {
		return args, nil
	}
	m, err := LoadToolVersions(GetToolVersionsFilePath())
	if err != nil {
		return nil, err
	}
	var specs []string
	for _, key := range slices.Sorted(maps.Keys(m.Tools)) {
		for _, v := range m.Tools[key] {
			specs = append(specs, key+"@"+v)
		}
	}
	return specs, nil
}

type packagePlan struct {
	cfg                                   *schema.AtmosConfiguration
	options                               PackageOptions
	requests, identities, namesByIdentity map[string]string
	groups                                map[string][]SystemSelection
	native                                []string
	nativeJobByRequest                    map[string]string
	readyNativeRequests                   map[string]bool
	completedNative                       map[string]string
	pathTools                             []string
	skipped                               int
	invalid                               error // Defer malformed native specs to the native-only install path.
}

func (p *packagePlan) addSpec(spec string, explicit bool) error {
	name, version, err := ParseToolVersionArg(spec)
	if err != nil {
		if p.options.OnlyPackages || strings.HasPrefix(spec, "system:") {
			return err
		}
		p.invalid = err
		return nil
	}
	// An explicit development artifact bypasses project version discovery. The
	// native installer handles the download and frozen-mode policy.
	if !p.options.OnlyPackages && version == "" && isDevelopmentArtifact(name, version) {
		if err := validateFrozenToolSpec(spec); err != nil {
			return err
		}
		p.native = append(p.native, spec)
		return nil
	}
	return p.addTool(spec, name, version, explicit)
}

func (p *packagePlan) addTool(spec, name, version string, explicit bool) error {
	pathTool, err := ResolvePathRequest(p.cfg, name, version)
	if err != nil {
		return err
	}
	if pathTool != nil {
		if !p.options.OnlyPackages {
			p.pathTools = append(p.pathTools, name)
		} else if explicit {
			return fmt.Errorf("%w: %s is a PATH executable, not a system package", ErrInvalidToolSpec, name)
		}
		return nil
	}
	recipe, err := SystemRecipe(p.cfg, name)
	if err != nil {
		return err
	}
	if recipe != nil {
		return p.addRequest(name, version, systemRecipeID(recipe))
	}
	if !p.options.OnlyPackages {
		p.native = append(p.native, spec)
		return nil
	}
	if explicit {
		return fmt.Errorf("%w: %s is not a system requirement", ErrInvalidToolSpec, name)
	}
	return nil
}

func (p *packagePlan) addRequest(name, version, id string) error {
	version, err := systemRequestVersion(p.cfg, id, version)
	if err != nil {
		return err
	}
	if err := validateSystemPin(version); err != nil {
		return err
	}
	if old, ok := p.requests[name]; ok && old != version {
		return fmt.Errorf("%w: conflicting system pins for %s", ErrInvalidToolSpec, name)
	}
	prior := p.namesByIdentity[id]
	if pin := p.requests[prior]; pin != "" && pin != version {
		return fmt.Errorf("%w: conflicting system declarations %s@%s and %s@%s", ErrInvalidToolSpec, prior, pin, name, version)
	}
	p.identities[name], p.namesByIdentity[id], p.requests[name] = id, name, version
	return nil
}

func (p *packagePlan) execute(ctx context.Context, args []string) error {
	if err := p.checkDeclarations(args); err != nil {
		return err
	}
	if err := p.resolve(ctx); err != nil {
		return err
	}
	if p.options.Action == packageStatus {
		return nil
	}
	for _, name := range p.pathTools {
		ui.Infof("Skipped %s@%s (provided by PATH)", name, VersionSystem)
	}
	p.skipped += len(p.pathTools)
	if err := p.validateBatches(); err != nil {
		return err
	}
	if p.options.Action == "preview" {
		return p.preview()
	}
	jobErr := p.runJobs(ctx)
	if p.cfg != nil && p.cfg.Toolchain.FrozenLockFile {
		return jobErr
	}
	return errors.Join(jobErr, p.record(args, jobErr != nil))
}

// validateBatches checks every manager batch before any job may change state.
func (p *packagePlan) validateBatches() error {
	for manager, items := range p.groups {
		if _, err := systemBatch(p.cfg, manager, items); err != nil {
			return err
		}
	}
	return nil
}

func (p *packagePlan) resolve(ctx context.Context) error {
	if p.options.Action == packageStatus {
		if err := data.Writeln("REQUIREMENT\tREQUEST\tSELECTED PACKAGE\tINSTALLED VERSION\tSTATE"); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.requests)) {
		s, err := ResolveSystem(ctx, p.cfg, name, p.requests[name], true)
		if err != nil && (p.options.Action != packageStatus || !errors.Is(err, errSystemUnavailable)) {
			return err
		}
		p.requests[name] = s.Request
		if err := p.collect(s); err != nil {
			return err
		}
	}
	return nil
}

func (p *packagePlan) collect(s *SystemSelection) error {
	switch {
	case p.options.Action == packageStatus:
		return s.writePackageStatus()
	case s.Ready && (!p.options.Reinstall || s.Manager != managerAtmos):
		if s.Manager == managerAtmos {
			p.readyNativeRequests[s.Name] = true
		}
		p.skipped++
		ui.Infof("Skipped %s (already installed)", s.Name)
	case s.Manager == managerAtmos:
		job := s.nativeTarget + "@" + s.Pin
		p.nativeJobByRequest[s.Name] = job
		p.native = append(p.native, job)
	default:
		p.groups[s.Manager] = append(p.groups[s.Manager], *s)
	}
	return nil
}

func (s *SystemSelection) writePackageStatus() error {
	provider := "-"
	if s.Manager != "" {
		provider = s.Manager + ":" + s.Package
	}
	installed := s.Installed
	if installed == "" && s.CandidateInstalled != "" {
		installed = s.CandidateInstalled + " (" + s.CandidateManager + ")"
	}
	if installed == "" {
		installed = "-"
	}
	return data.Writeln(fmt.Sprintf("%s\t%s\t%s\t%s\t%s %s", s.Name, s.Request, provider, installed, s.state(), strings.Join(s.Reasons, ", ")))
}

func (p *packagePlan) previewNative(spec string) error {
	name, version, err := ParseToolVersionArg(spec)
	if err != nil {
		return err
	}
	if (version == "" || name == "atmos") && isDevelopmentArtifact(name, version) {
		ui.Infof("Would install development artifact %s with Atmos", spec)
		return nil
	}
	version, err = nativeInstallVersion(name, spec, version)
	if err != nil {
		return err
	}
	_, owner, repo, err := NewInstallerForConfig(p.cfg).BindToolSpec(name, version)
	if err != nil {
		return fmt.Errorf("resolve %s for install preview: %w", spec, err)
	}
	ui.Infof("Would install %s with Atmos (%s/%s)", spec, owner, repo)
	return nil
}

func (p *packagePlan) preview() error {
	for _, spec := range p.native {
		if err := p.previewNative(spec); err != nil {
			return err
		}
	}
	for _, manager := range slices.Sorted(maps.Keys(p.groups)) {
		tx, err := systemBatch(p.cfg, manager, p.groups[manager])
		if err != nil {
			return err
		}
		name, argv := tx.Command()
		if needsElevation(manager) {
			argv = append([]string{"-n", "--", name}, argv...)
			name = "sudo"
		}
		ui.Infof("Would run %s %s", name, strings.Join(argv, " "))
	}
	return nil
}

// Record explicit arguments in declaration order, including successful native
// jobs when a sibling failed. A system declaration keeps its requested pin.
func (p *packagePlan) record(args []string, partial bool) error {
	var errs []error
	for _, spec := range args {
		key, v, _ := ParseToolVersionArg(spec)
		job := spec
		request, system := p.requests[key]
		if system {
			job = p.nativeJobByRequest[key]
		}
		pin, completed := p.completedNative[job]
		if partial && !completed && !p.readyNativeRequests[key] {
			continue
		}
		if system {
			v = request
		} else if completed {
			v = pin
		}
		if v != "" {
			errs = append(errs, updateToolVersionsFile(key, v, p.options.AsDefault))
		}
	}
	return errors.Join(errs...)
}

// Explicit installs may also record the pin. Check the manifest before a
// transaction so a conflicting declaration cannot leave the host changed.
func (p *packagePlan) checkDeclarations(args []string) error {
	if len(args) == 0 || len(p.requests) == 0 || p.options.Action == packageStatus {
		return nil
	}
	cfg := p.cfg
	m, err := LoadToolVersions(GetToolVersionsFilePathForConfig(cfg))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for key, pins := range m.Tools {
		recipe, err := SystemRecipe(cfg, key)
		if err != nil {
			return err
		}
		if recipe == nil {
			continue
		}
		if err := p.checkDeclaredPins(key, pins, systemRecipeID(recipe)); err != nil {
			return err
		}
	}
	return nil
}

func (p *packagePlan) checkDeclaredPins(key string, pins []string, id string) error {
	for name, version := range p.requests {
		if p.identities[name] != id || p.options.AsDefault {
			continue
		}
		if len(pins) != 1 || version != pins[0] {
			return fmt.Errorf("%w: %s already requires %s; use add --default on that declaration", ErrInvalidToolSpec, key, strings.Join(pins, " "))
		}
	}
	return nil
}
