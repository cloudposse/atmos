package main

import (
	"encoding/json"
	"strings"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
)

// A description identifies only the scope to reconcile. Provider names,
// values and private state are intentionally outside this decoder.
func objects(data []byte) ([]protocol.Object, error) {
	var d struct {
		Format    string `json:"format_version"`
		Instances []struct {
			Component string `json:"component_instance_address"`
			Address   string `json:"address"`
		} `json:"resource_instances"`
	}
	if json.Unmarshal(data, &d) != nil || d.Format != "1" || len(d.Instances) == 0 {
		return nil, errScope
	}
	seen := map[protocol.Object]bool{}
	var out []protocol.Object
	for _, item := range d.Instances {
		o := protocol.Object{Component: item.Component, Address: item.Address}
		if seen[o] || strings.TrimSpace(o.Component) == "" || strings.TrimSpace(o.Address) == "" {
			return nil, errScope
		}
		seen[o] = true
		out = append(out, o)
	}
	return out, nil
}
