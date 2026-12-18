package exec

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestAffectedLiteralFileAndDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, test := range []struct {
		kind, path, change string
		want               bool
	}{
		{"file", "env[1].yaml", "env[1].yaml", true},
		{"file", "env[1].yaml", "env1.yaml", false},
		{"folder", "env[1]", "env[1]/nested/main.tf", true},
		{"folder", "env[1]", "env1/nested/main.tf", false},
	} {
		index := &changedFilesIndex{allFiles: []string{filepath.Join(root, test.change)}}
		dep := schema.ComponentDependency{Kind: test.kind, Path: filepath.Join(root, test.path), LiteralPath: true}
		changed, _, _, err := isComponentDependentFolderOrFileChangedIndexed(index, []schema.ComponentDependency{dep})
		require.NoError(t, err)
		require.Equal(t, test.want, changed, "%v", test)
	}
}
