package bootstrap

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// InspectMigrationPackage validates a local package using normal manifest and
// capability resolution. No package code runs and no login is read.
func InspectMigrationPackage(ctx context.Context, cfg *schema.AtmosConfiguration, path string) (MigrationSource, error) {
	defer perf.Track(cfg, "bootstrap.InspectMigrationPackage")()
	if !filepath.IsAbs(path) {
		return MigrationSource{}, ErrMigrationTrust
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != filepath.Clean(path) {
		return MigrationSource{}, ErrMigrationTrust
	}
	probe := *cfg
	probe.Plugins.Packages = map[string]schema.PluginPackage{"guided": {Path: resolved}}
	sources, err := MigrationSources(ctx, &probe)
	if err != nil {
		return MigrationSource{}, err
	}
	if len(sources) != 1 || sources[0].selection.Path != resolved || sources[0].credentialHost == "" {
		return MigrationSource{}, ErrMigrationTrust
	}
	return sources[0], nil
}

// PinMigrationPackage creates a first policy only, with an independently supplied digest.
func (s *MigrationSource) PinMigrationPackage(host, expected string) error {
	defer perf.Track(nil, "bootstrap.MigrationSource.PinMigrationPackage")()
	if host == "" || expected == "" {
		return ErrMigrationTrust
	}
	s.pin = migrationPin{Source: s.Name, Path: s.selection.Path, Host: host, SHA256: expected}
	if s.SelectHost(host) != nil || validateExecutable(s.pin.Path, s.executable) != nil || !s.trusted() {
		return ErrMigrationTrust
	}
	return s.writePolicy()
}

func (s *MigrationSource) writePolicy() error {
	const (
		dirMode  = 0o700
		fileMode = 0o600
	)
	home, err := homedir.Dir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".config", "atmos")
	if err = os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	data, err := json.Marshal(map[string]migrationPin{s.alias: s.pin})
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(dir, "migration.json"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, fileMode)
	if err != nil {
		return ErrMigrationTrust
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return ErrMigrationTrust
	}
	return nil
}

// MigrationTrust identifies the user-selected executable and credential origin.
func (s *MigrationSource) MigrationTrust() (string, string) {
	defer perf.Track(nil, "bootstrap.MigrationSource.MigrationTrust")()
	return s.pin.SHA256, s.credentialHost
}
