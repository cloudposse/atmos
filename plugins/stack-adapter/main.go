package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"

	"gopkg.in/yaml.v3"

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
	for _, service := range []string{"component.discovery", "component.preparation", "component.state"} {
		version := uint32(1)
		if service == "component.preparation" {
			version = 2
		}
		result.Services = append(result.Services, &pluginv1.ServiceVersionRange{Service: service, Min: version, Max: version})
		for _, kind := range []string{"tfcomponent", "tfdeploy"} {
			result.Exports = append(result.Exports, &pluginv1.Export{Service: service, Kind: kind})
		}
	}
	return result
}

func main() {
	plugin.Main(plugin.Config{Description: description(), Build: func(*api.Client) plugin.Services {
		return plugin.Services{Discovery: &provider{}, Preparation: &provider{}, State: &provider{}}
	}})
}
