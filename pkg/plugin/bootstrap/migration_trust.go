package bootstrap

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

var (
	ErrMigrationTrust = errors.New("migration requires a matching user-trusted source path and SHA-256 pin")
	ErrMigrationLogin = errors.New("no credentials for the trusted source host, log in or use --token-stdin")
)

type migrationPin struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Host   string `json:"host"`
	Source string `json:"source"`
}

// Pins are user policy, never project configuration. A checkout cannot replace
// an existing pin or set the host whose login is granted to a binary.
func migrationConfig(cfg *schema.AtmosConfiguration) (*schema.AtmosConfiguration, map[string]migrationPin, error) {
	home, err := homedir.Dir()
	if err != nil {
		return nil, nil, err
	}
	raw, err := os.ReadFile(filepath.Join(home, ".config", "atmos", "migration.json"))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil, nil
	}
	pins := map[string]migrationPin{}
	if err != nil || migration.Decode(raw, &pins) != nil {
		return nil, nil, ErrMigrationTrust
	}
	return applyPins(cfg, pins)
}

func applyPins(cfg *schema.AtmosConfiguration, pins map[string]migrationPin) (*schema.AtmosConfiguration, map[string]migrationPin, error) {
	copyCfg := *cfg
	copyCfg.Plugins.Packages = maps.Clone(cfg.Plugins.Packages)
	if copyCfg.Plugins.Packages == nil {
		copyCfg.Plugins.Packages = map[string]schema.PluginPackage{}
	}
	for alias, pin := range pins {
		if !filepath.IsAbs(pin.Path) || len(pin.SHA256) != sha256.Size*2 || !migration.ValidID(pin.Source) {
			return nil, nil, ErrMigrationTrust
		}
		if decl, exists := copyCfg.Plugins.Packages[alias]; exists && decl.Path != pin.Path {
			return nil, nil, ErrMigrationTrust
		}
		copyCfg.Plugins.Packages[alias] = schema.PluginPackage{Path: pin.Path}
	}
	return &copyCfg, pins, nil
}

func (s *MigrationSource) trusted() bool {
	if s.pin.Host != s.credentialHost && s.pin.Host != s.selectedHost || s.pin.Source != s.Name || s.pin.Path != s.selection.Path {
		return false
	}
	f, err := os.Open(filepath.Join(s.selection.Path, s.executable))
	if err != nil {
		return false
	}
	defer f.Close()
	sum := sha256.New()
	_, err = io.Copy(sum, f)
	return err == nil && hex.EncodeToString(sum.Sum(nil)) == s.pin.SHA256
}

// ReadGrant returns only the exact configured host's token. No credentials helper,
// project environment or executable is consulted.
func (s *MigrationSource) ReadGrant(stdin io.Reader) (string, error) {
	defer perf.Track(nil, "bootstrap.MigrationSource.ReadGrant")()
	if stdin == nil && s.pin.Host == "" {
		return "", nil
	}
	if !s.trusted() {
		return "", ErrMigrationTrust
	}
	if stdin != nil {
		return stdinGrant(stdin)
	}
	return loginGrant(s.pin.Host)
}

func stdinGrant(stdin io.Reader) (string, error) {
	const limit = 8192
	data, err := io.ReadAll(io.LimitReader(stdin, limit+1))
	token := strings.TrimSpace(string(data))
	if err != nil || len(data) > limit || token == "" || strings.ContainsAny(token, "\r\n\x00") {
		return "", ErrMigrationLogin
	}
	return token, nil
}

func loginGrant(host string) (string, error) {
	home, err := homedir.Dir()
	if err != nil {
		return "", ErrMigrationLogin
	}
	data, err := os.ReadFile(filepath.Join(home, ".terraform.d", "credentials.tfrc.json"))
	var file struct {
		Credentials map[string]struct {
			Token string `json:"token"`
		} `json:"credentials"`
	}
	if err != nil || json.Unmarshal(data, &file) != nil || file.Credentials[host].Token == "" {
		return "", ErrMigrationLogin
	}
	return file.Credentials[host].Token, nil
}

var hostName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*[.][a-z][a-z0-9-]*$`)

// SelectHost requires both operator selection and a matching out-of-project pin.
func (s *MigrationSource) SelectHost(host string) error {
	defer perf.Track(nil, "bootstrap.MigrationSource.SelectHost")()
	if host == "" {
		host = s.credentialHost
	}
	if host != s.pin.Host || host != "" && (!hostName.MatchString(host) || strings.Contains(host, "..")) {
		return ErrMigrationTrust
	}
	s.selectedHost = host
	return nil
}

func (s *MigrationSource) Host() string {
	defer perf.Track(nil, "bootstrap.MigrationSource.Host")()
	return s.pin.Host
}
