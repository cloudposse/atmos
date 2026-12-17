package terraform

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Login reads only the host authorized by the operator's source pin.
func Login(host string) (string, error) {
	defer perf.Track(nil, "terraform.Login")()
	home, err := homedir.Dir()
	if err != nil {
		return "", bootstrap.ErrMigrationLogin
	}
	data, err := os.ReadFile(filepath.Join(home, ".terraform.d", "credentials.tfrc.json"))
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
	if migration.Decode(raw, &result) != nil || result.Revision != q.Selection.Revision {
		return nil, bootstrap.ErrDiscovery
	}
	return &result, nil
}
