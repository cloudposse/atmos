// A stateless SDK fixture with no Terraform or Atmos host dependency.
package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"fmt"

	"github.com/cloudposse/atmos/sdk/api"
	"github.com/cloudposse/atmos/sdk/plugin"
	v1 "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
)

//go:embed plugin.yaml
var manifest []byte

func main() {
	const service = "migration.discovery"
	d := &v1.DescribeResponse{PluginName: "example/stateless", PluginVersion: "0.1.0", ManifestDigest: fmt.Sprintf("sha256:%x", sha256.Sum256(manifest)), Services: []*v1.ServiceVersionRange{{Service: service, Min: 1, Max: 1}}, Exports: []*v1.Export{{Service: service, Kind: "sites"}}}
	plugin.Main(plugin.Config{Description: d, Build: func(*api.Client) plugin.Services {
		return plugin.Services{Commands: &plugin.MigrationDiscovery{Name: "sites", Discover: discover}}
	}})
}

func discover(_ context.Context, org, token string) (any, error) {
	return map[string]any{"endpoint": "fixture://sites", "complete": true, "pages": 1, "gaps": []string{}, "units": []map[string]string{
		{"kind": "site", "id": "site-z", "name": "support", "parent": org},
		{"kind": "site", "id": "site-a", "name": "docs", "parent": org},
	}}, nil
}
