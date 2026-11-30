package main

import (
	"fmt"
	"strings"

	pb "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
)

// Validate the component graph before state reads or engine invocation.
func validateGraph(units []*pb.DiscoveredComponent) error {
	type key struct{ stack, name string }
	byAddress := map[key]*pb.DiscoveredComponent{}
	for _, u := range units {
		k := key{u.Address.Stack, u.Address.Component}
		if previous := byAddress[k]; previous != nil {
			return fmt.Errorf("duplicate %s/%s from %s and %s", k.stack, k.name, previous.Source, u.Source)
		}
		byAddress[k] = u
	}
	done := map[key]bool{}
	active := map[key]bool{}
	var visit func(key, []string) error
	visit = func(k key, trail []string) error {
		if done[k] {
			return nil
		}
		if active[k] {
			return fmt.Errorf("component dependency cycle in %s: %s", k.stack, strings.Join(append(trail, k.name), " -> "))
		}
		active[k] = true
		for _, edge := range byAddress[k].Dependencies {
			if err := visit(key{edge.Target.Stack, edge.Target.Component}, append(trail, k.name)); err != nil {
				return err
			}
		}
		delete(active, k)
		done[k] = true
		return nil
	}
	for _, u := range units {
		if err := visit(key{u.Address.Stack, u.Address.Component}, nil); err != nil {
			return err
		}
	}
	return nil
}
