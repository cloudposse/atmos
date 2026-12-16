package exec

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStarlarkAffectedRevisions(t *testing.T) {
	const entry = `catalog = module.load("../catalog/service.star")
prod = stack.new("prod")
catalog.service(prod,"worker")
catalog.service(prod,"api",replicas=4)
`
	for _, tc := range []struct {
		name, head, defaults string
		want                 []string
		deleted              bool
	}{
		{"modified", entry, "replicas=3", []string{"worker"}, false},
		{"refactored", entry, "replicas=1+1", nil, false},
		{"removed", strings.ReplaceAll(entry, "catalog.service(prod,\"worker\")", ""), "replicas=2", []string{"worker"}, true},
		{"empty", "prod=stack.new('prod')", "replicas=2", []string{"worker", "api"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			runIncidentGit(t, dir, "init", "-b", "main")
			runIncidentGit(t, dir, "remote", "add", "origin", "https://github.com/example/fixture.git")
			writeIncidentFile(t, dir, "atmos.yaml", `base_path: .
stacks:
  base_path: stacks
  included_paths: ["deploy/**/*.atmos.star"]
components:
  terraform:
    base_path: components/terraform
`)
			writeIncidentFile(t, dir, "components/terraform/service/main.tf", "variable \"replicas\" { type = number }")
			writeIncidentFile(t, dir, "stacks/catalog/service.star", `defaults=module.load("./defaults.star")
def service(stack,name,replicas=defaults.replicas):
    return component.new(name,stack=stack,component="service",vars={"replicas":replicas})
`)
			commit := func(src, defaults string) string {
				writeIncidentFile(t, dir, "stacks/deploy/prod.atmos.star", src)
				writeIncidentFile(t, dir, "stacks/catalog/defaults.star", defaults)
				runIncidentGit(t, dir, "add", "-A")
				runIncidentGit(t, dir, "commit", "-qm", "fixture")
				return runIncidentGit(t, dir, "rev-parse", "HEAD")
			}
			base := commit(entry, "replicas=2")
			commit(tc.head, tc.defaults)
			var got []string
			for _, item := range describeAffectedInRepo(t, dir, base) {
				require.Equal(t, "prod", item.Stack)
				require.Equal(t, tc.deleted, item.Deleted)
				got = append(got, item.Component)
			}
			require.ElementsMatch(t, tc.want, got)
		})
	}
}
