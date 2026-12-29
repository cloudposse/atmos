package terraform

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"

	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/schema"
)

func loginDirectory(platform, appData string) (string, error) {
	if platform == "windows" {
		if !filepath.IsAbs(appData) {
			return "", bootstrap.ErrMigrationLogin
		}
		return filepath.Join(appData, "terraform.d"), nil
	}
	home, err := homedir.Dir()
	return filepath.Join(home, ".terraform.d"), err
}

// Login reads only the host authorized by the operator's source pin.
func Login(host string) (string, error) {
	defer perf.Track(nil, "terraform.Login")()
	dir, err := loginDirectory(runtime.GOOS, environmentValue("APPDATA"))
	if err != nil {
		return "", bootstrap.ErrMigrationLogin
	}
	data, err := os.ReadFile(filepath.Join(dir, "credentials.tfrc.json"))
	var file struct {
		Credentials map[string]struct {
			Token string `json:"token"`
		} `json:"credentials"`
	}
	if err != nil || json.Unmarshal(data, &file) != nil || file.Credentials[host].Token == "" {
		return "", bootstrap.ErrMigrationLogin
	}
	return file.Credentials[host].Token, nil
}

// Evidence checks the selected revision before the adapter can use source data.
func Evidence(ctx context.Context, cfg *schema.AtmosConfiguration, source *bootstrap.MigrationSource, token string, q *protocol.Request) (*protocol.Evidence, error) {
	defer perf.Track(cfg, "terraform.Evidence")()
	raw, err := source.Evidence(ctx, cfg, token, bootstrap.EvidenceRequest{Adapter: Adapter, Organization: q.Organization, Selection: q})
	if err != nil {
		return nil, err
	}
	var result protocol.Evidence
	if migration.DecodeEvidence(raw, &result) != nil || result.Revision != q.Selection.Revision || result.Identity == corroboratedCurrentState {
		return nil, bootstrap.ErrDiscovery
	}
	return &result, nil
}
