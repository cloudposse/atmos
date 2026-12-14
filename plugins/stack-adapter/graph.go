package main

import (
	"fmt"
	"strings"

	"github.com/hashicorp/hcl/v2"

	pb "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
)

type dependencyOrigins map[*pb.ComponentDependency]hcl.Range

// Validate the component graph before state reads or engine invocation.
func validateGraph(units []*pb.DiscoveredComponent, origins dependencyOrigins) error {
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
	var visit func(key, []string, *pb.ComponentDependency) error
	visit = func(k key, trail []string, incoming *pb.ComponentDependency) error {
		// instance validates declared targets. A target omitted after a scoped
		// diagnostic is propagated to dependents by the host.
		if done[k] || byAddress[k] == nil {
			return nil
		}
		if active[k] {
			return fmt.Errorf("%s: %w in %s: %s", origins[incoming], errDependencyCycle, k.stack, strings.Join(append(trail, k.name), " -> "))
		}
		active[k] = true
		for _, edge := range byAddress[k].Dependencies {
			if err := visit(key{edge.Target.Stack, edge.Target.Component}, append(trail, k.name), edge); err != nil {
				return err
			}
		}
		delete(active, k)
		done[k] = true
		return nil
	}
	for _, u := range units {
		if err := visit(key{u.Address.Stack, u.Address.Component}, nil, nil); err != nil {
			return err
		}
	}
	return nil
}
