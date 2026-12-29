package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"

	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	"github.com/cloudposse/atmos/sdk/api"
	"github.com/cloudposse/atmos/sdk/plugin"
	pluginv1 "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
)

//go:embed plugin.yaml
var manifestData []byte

func description() *pluginv1.DescribeResponse {
	var manifest struct {
		Metadata struct {
			Name    string `yaml:"name"`
			Version string `yaml:"version"`
		} `yaml:"metadata"`
	}
	if err := yaml.Unmarshal(manifestData, &manifest); err != nil {
		panic("invalid embedded manifest")
	}
	digest := sha256.Sum256(manifestData)
	result := &pluginv1.DescribeResponse{PluginName: manifest.Metadata.Name, PluginVersion: manifest.Metadata.Version, ManifestDigest: "sha256:" + hex.EncodeToString(digest[:])}
	result.Services = []*pluginv1.ServiceVersionRange{{Service: protocol.Capability, Min: 1, Max: 1}}
	result.Exports = []*pluginv1.Export{{Service: protocol.Capability, Kind: "hcp"}}
	return result
}

var errScope = errors.New("organization and read token required")

func main() { serve("") }

func sourceEndpoint(ctx context.Context, fixed string) string {
	if fixed != "" {
		return fixed
	}
	host := plugin.MigrationHost(ctx)
	if !validPath.MatchString(host) {
		return ""
	}
	return "https://" + host
}

func serve(endpoint string) {
	plugin.Main(plugin.Config{Description: description(), Build: func(*api.Client) plugin.Services {
		return plugin.Services{Commands: &plugin.MigrationDiscovery{Name: "hcp", Evidence: func(ctx context.Context, org, token string, raw json.RawMessage) (any, error) {
			return evidence(sourceEndpoint(ctx, endpoint))(ctx, org, token, raw)
		}, Discover: func(ctx context.Context, org, token string) (any, error) {
			if !validPath.MatchString(org) || token == "" {
				return nil, errScope
			}
			report := discover(ctx, sourceEndpoint(ctx, endpoint), token, org)
			return report, ctx.Err()
		}}}
	}})
}
