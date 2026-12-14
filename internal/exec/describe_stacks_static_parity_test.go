package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestStaticStackNameMatchesRuntimeDelimiters(t *testing.T) {
	for _, tc := range []struct {
		name, edition, source, want string
		delims                      []string
	}{
		{name: "default braces", source: "{{ .vars.stage }}", want: "dev"},
		{name: "current customs", source: "[[ .vars.stage ]]", want: "dev", delims: []string{"[[", "]]"}},
		{name: "transition pin", edition: "2026-12-13", source: "[[ .vars.stage ]]", want: "dev", delims: []string{"[[", "]]"}},
		{name: "current braces are literal", source: "{{ .vars.unknown }}-[[ .vars.stage ]]", want: "{{ .vars.unknown }}-dev", delims: []string{"[[", "]]"}},
		{name: "old pin uses braces", edition: "2026-12-12", source: "{{ .vars.stage }}-[[ .vars.unknown ]]", want: "dev-[[ .vars.unknown ]]", delims: []string{"[[", "]]"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "physical.yaml")
			require.NoError(t, os.WriteFile(path, []byte("vars: {stage: dev}\ncomponents:\n  terraform:\n    app: {}\n"), 0o600))
			config := &schema.AtmosConfiguration{Edition: tc.edition, BasePath: dir, StacksBaseAbsolutePath: dir, StackConfigFilesAbsolutePaths: []string{path}}
			config.Stacks.NameTemplate = tc.source
			config.Templates.Settings.Delimiters = tc.delims
			for _, static := range []bool{false, true} {
				stacks, err := ExecuteDescribeStacksWithOptions(config, "", nil, []string{"terraform"}, nil,
					false, false, false, false, nil, nil, true, DescribeStacksErrorOptions{StaticOnly: static})
				require.NoError(t, err, "static=%t", static)
				require.Contains(t, stacks, tc.want, "static=%t", static)
			}
		})
	}
}
