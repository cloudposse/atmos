package merge

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMergeContext_SourceFiles(t *testing.T) {
	t.Run("nil context has no source files", func(t *testing.T) {
		var mc *MergeContext
		assert.False(t, mc.HasSourceFile("/stacks/root.yaml"))
	})

	t.Run("source files accumulate along the import chain", func(t *testing.T) {
		root := (*MergeContext)(nil).WithSourceFile("root.yaml", "/stacks/root.yaml")
		child := root.WithSourceFile("catalog/a.yaml", "/stacks/catalog/a.yaml")

		assert.Equal(t, []string{"root.yaml", "catalog/a.yaml"}, child.ImportChain)
		assert.Equal(t, []string{"/stacks/root.yaml", "/stacks/catalog/a.yaml"}, child.SourceFiles)
		assert.True(t, child.HasSourceFile("/stacks/root.yaml"))
		assert.True(t, child.HasSourceFile("/stacks/catalog/a.yaml"))
		assert.False(t, child.HasSourceFile("/stacks/catalog/b.yaml"))
		// The parent does not see the file entered by its child.
		assert.False(t, root.HasSourceFile("/stacks/catalog/a.yaml"))
	})

	t.Run("sibling contexts do not share source files", func(t *testing.T) {
		root := NewMergeContext().WithSourceFile("root.yaml", "/stacks/root.yaml")
		left := root.WithSourceFile("left.yaml", "/stacks/left.yaml")
		right := root.WithSourceFile("right.yaml", "/stacks/right.yaml")

		assert.Equal(t, []string{"/stacks/root.yaml", "/stacks/left.yaml"}, left.SourceFiles)
		assert.Equal(t, []string{"/stacks/root.yaml", "/stacks/right.yaml"}, right.SourceFiles)
		assert.False(t, left.HasSourceFile("/stacks/right.yaml"))
	})

	t.Run("WithFile and Clone keep source files", func(t *testing.T) {
		root := NewMergeContext().WithSourceFile("root.yaml", "/stacks/root.yaml")

		assert.True(t, root.WithFile("display-only.yaml").HasSourceFile("/stacks/root.yaml"))
		cloned := root.Clone()
		assert.True(t, cloned.HasSourceFile("/stacks/root.yaml"))
		cloned.SourceFiles[0] = "/changed.yaml"
		assert.Equal(t, "/stacks/root.yaml", root.SourceFiles[0])
	})
}
