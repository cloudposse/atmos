package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/known/structpb"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/migration/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/plugin/bridge"
	"github.com/cloudposse/atmos/pkg/plugin/config"
	"github.com/cloudposse/atmos/pkg/plugin/extension"
	"github.com/cloudposse/atmos/pkg/plugin/install"
	"github.com/cloudposse/atmos/pkg/plugin/lock"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
	"github.com/cloudposse/atmos/pkg/plugin/runtime/native"
	"github.com/cloudposse/atmos/pkg/schema"
)

var ErrDiscovery = errors.New("migration discovery failed, check source access and plugin compatibility")

type MigrationSource struct {
	migration.Source
	pin            migrationPin
	alias          string
	selection      config.Selection
	description    *pluginv1.DescribeResponse
	credentialHost string
	selectedHost   string
	executable     string
}

// MigrationSources inspects installed manifests without restoring or starting packages.
func MigrationSources(ctx context.Context, atmos *schema.AtmosConfiguration) ([]MigrationSource, error) {
	defer perf.Track(atmos, "bootstrap.MigrationSources")()
	atmos, pins, err := migrationConfig(atmos)
	if err != nil {
		return nil, err
	}
	state, err := readSelections(ctx, atmos)
	if err != nil {
		return nil, err
	}
	file, err := lock.Load(ProjectDirectory(atmos))
	if err != nil {
		return nil, err
	}
	registry, err := Descriptors()
	if err != nil {
		return nil, err
	}
	sources := []MigrationSource{}
	for _, alias := range enabledPackageAliases(atmos) {
		decl := atmos.Plugins.Packages[alias]
		exports, _, err := componentPackageExports(alias, &decl, state, file)
		if err != nil {
			return nil, err
		}
		if !hasMigration(exports) {
			continue
		}
		entry, err := migrationSelection(atmos, alias, state, file)
		if err != nil {
			return nil, err
		}
		items, err := migrationExports(alias, &entry, registry)
		if err != nil {
			return nil, err
		}
		pinSources(items, pins[alias])
		sources = append(sources, items...)
	}
	slices.SortFunc(sources, func(a, b MigrationSource) int { return strings.Compare(a.Name, b.Name) })
	return uniqueSources(sources)
}

func pinSources(items []MigrationSource, pin migrationPin) {
	for n := range items {
		items[n].pin = pin
	}
}

func uniqueSources(sources []MigrationSource) ([]MigrationSource, error) {
	for n := 1; n < len(sources); n++ {
		if sources[n].Name == sources[n-1].Name {
			return nil, errUtils.ErrDuplicatePluginExtension
		}
	}
	return sources, nil
}

func hasMigration(exports map[ComponentReference]bool) bool {
	for ref := range exports {
		if ref.Capability == protocol.Capability {
			return true
		}
	}
	return false
}

func (s *MigrationSource) admit(ctx context.Context, atmos *schema.AtmosConfiguration) error {
	atmos, pins, err := migrationConfig(atmos)
	if err != nil {
		return err
	}
	if pins[s.alias] != s.pin {
		return ErrMigrationTrust
	}
	state, err := readSelections(ctx, atmos)
	if err != nil {
		return err
	}
	selected := selectAliases(atmos, state, []string{s.alias})
	if s.selection.Local {
		if err := admitLocal(ctx, selected, state); err != nil {
			return err
		}
		announceLocal(selected, state)
		return nil
	}
	file, err := lock.Load(ProjectDirectory(atmos))
	if err != nil {
		return err
	}
	cache, err := install.NewCache(atmos.Plugins.CacheDir)
	if err != nil {
		return err
	}
	return admitInstalled(ctx, activeDeclarations(selected, state), file, cache)
}

// Discover uses the bounded Commands stream as transport for a separately negotiated service.
// No command export, host HTTP service, credential store or interactive grant is provided.
func (s *MigrationSource) Discover(ctx context.Context, atmos *schema.AtmosConfiguration, org, token string) (*migration.Inventory, error) {
	defer perf.Track(atmos, "bootstrap.MigrationSource.Discover")()
	raw, err := s.invoke(ctx, atmos, org, token, nil)
	if err != nil {
		return nil, err
	}
	i := &migration.Inventory{Schema: protocol.Version, Source: s.Source, Organization: org}
	if migration.Decode(raw, &i.Report) != nil || i.Normalize() != nil {
		return nil, ErrDiscovery
	}
	return i, nil
}

type inventoryBuffer struct {
	bytes.Buffer
	limit int
}

func (b *inventoryBuffer) Write(p []byte) (int, error) {
	defer perf.Track(nil, "bootstrap.inventoryBuffer.Write")()
	if b.Len()+len(p) > b.limit {
		return 0, migration.ErrInvalid
	}
	return b.Buffer.Write(p)
}

func migrationSelection(atmos *schema.AtmosConfiguration, alias string, state *config.Selections, file *lock.File) (config.Selection, error) {
	decl := atmos.Plugins.Packages[alias]
	entry, local := state.Packages[alias]
	if !local {
		cache, err := install.NewCache(atmos.Plugins.CacheDir)
		if err != nil {
			return config.Selection{}, err
		}
		entry, err = lockedSelection(alias, &decl, file, cache)
		if err != nil {
			return config.Selection{}, err
		}
	}
	return entry, nil
}

func (s *MigrationSource) start(ctx context.Context, atmos *schema.AtmosConfiguration) (*native.Handle, error) {
	entry := s.selection
	exe := s.executable
	if err := validateExecutable(entry.Path, exe); err != nil {
		return nil, err
	}
	timeout, err := config.PackageTimeout(atmos.Plugins.Packages[s.alias])
	if err != nil {
		return nil, err
	}
	return native.Start(ctx, filepath.Join(entry.Path, exe), native.WithDirectory(entry.Path), native.WithDescription(s.description), native.WithCallTimeout(timeout))
}

func migrationExports(alias string, entry *config.Selection, registry *extension.Registry) ([]MigrationSource, error) {
	var sources []MigrationSource
	def, err := loadLocalManifest(alias, entry)
	if err != nil {
		return nil, err
	}
	bindings, err := registry.Validate(entry.Path, def.Spec.Capabilities)
	if err != nil {
		return nil, err
	}
	desc, err := DescribePackage(entry.Path, def, bindings)
	if err != nil {
		return nil, err
	}
	for _, b := range bindings {
		if b.Capability != protocol.Capability {
			continue
		}
		adapter, _ := b.Metadata["adapter"].(string)
		host, _ := b.Metadata["credential_host"].(string)
		sources = append(sources, MigrationSource{
			credentialHost: host,
			Source:         migration.Source{Adapter: adapter, Name: b.Name, Package: def.Metadata.Name, Version: def.Metadata.Version},
			alias:          alias, selection: *entry, description: desc, executable: selectedExecutable(entry, def),
		})
	}
	return sources, nil
}

// Discovery v1 takes a scope and an explicit RPC grant. A manifest cannot request
// additional credentials, paths or commands through this capability.
func validateMigration(binding extension.Binding) error {
	expected := 1
	if value, exists := binding.Metadata["adapter"]; exists {
		name, ok := value.(string)
		if !ok || !migration.ValidID(name) {
			return errUtils.ErrPluginInvalidConfig
		}
		expected++
	}
	if v, ok := binding.Metadata["credential_host"]; ok {
		host, ok := v.(string)
		if !ok || !migration.ValidID(host) || strings.ContainsAny(host, ":_") {
			return errUtils.ErrPluginInvalidConfig
		}
		expected++
	}
	if len(binding.Metadata) != expected || !migration.ValidID(binding.Name) {
		return errUtils.ErrPluginInvalidConfig
	}
	return extension.ValidateCommand(binding)
}

func (s *MigrationSource) invoke(ctx context.Context, atmos *schema.AtmosConfiguration, org, token string, request any) ([]byte, error) {
	if !s.trusted() {
		return nil, ErrMigrationTrust
	}
	if !migration.ValidID(org) {
		return nil, migration.ErrInvalid
	}
	if err := s.admit(ctx, atmos); err != nil {
		return nil, err
	}
	handle, err := s.start(ctx, atmos)
	if err != nil {
		return nil, ErrDiscovery
	}
	defer handle.Close()
	out := inventoryBuffer{limit: protocol.MaxSize}
	if request != nil {
		out.limit = protocol.MaxEvidenceSize
	}
	err = handle.Invoke(ctx, bridge.Invocation{Namespace: s.Package + ":" + protocol.Capability}, func(ctx context.Context, inv *pluginv1.Invocation) error {
		req, err := s.commandRequest(inv, org, token, request)
		if err != nil {
			return err
		}
		return handle.Command(ctx, req, &out, io.Discard)
	})
	if err != nil || token != "" && bytes.Contains(out.Bytes(), []byte(token)) {
		return nil, ErrDiscovery
	}
	return out.Bytes(), nil
}

func (s *MigrationSource) commandRequest(inv *pluginv1.Invocation, org, token string, request any) (*pluginv1.CommandRequest, error) {
	req := &pluginv1.CommandRequest{
		Invocation: inv,
		Name:       s.Name,
		Arguments:  []string{org},
		Settings:   &structpb.Struct{Fields: map[string]*structpb.Value{"read_token": structpb.NewStringValue(token), "credential_host": structpb.NewStringValue(s.pin.Host)}},
	}
	if request != nil {
		raw, err := json.Marshal(request)
		if err != nil {
			return nil, err
		}
		req.Settings.Fields["selection"] = structpb.NewStringValue(string(raw))
	}
	return req, nil
}

// EvidenceRequest binds an adapter-specific payload to its discovery scope.
type EvidenceRequest struct {
	Adapter, Organization string
	Selection             any
}

// Evidence transports an adapter request over the pinned source channel.
// Only the matching host adapter interprets the request and returned evidence.
func (s *MigrationSource) Evidence(ctx context.Context, atmos *schema.AtmosConfiguration, token string, request EvidenceRequest) ([]byte, error) {
	defer perf.Track(atmos, "bootstrap.MigrationSource.Evidence")()
	if request.Adapter == "" || request.Adapter != s.Adapter || request.Selection == nil || !migration.ValidID(request.Organization) {
		return nil, ErrDiscovery
	}
	return s.invoke(ctx, atmos, request.Organization, token, request.Selection)
}
