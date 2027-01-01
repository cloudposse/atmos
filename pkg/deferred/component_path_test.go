package deferred

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIncludeComponentPathFields(t *testing.T) {
	t.Run("nil means full evaluation", func(t *testing.T) {
		assert.Nil(t, IncludeComponentPathFields(nil))
	})

	t.Run("empty means no evaluation", func(t *testing.T) {
		got := IncludeComponentPathFields([][]string{})
		assert.NotNil(t, got)
		assert.Empty(t, got)
	})

	t.Run("narrowed paths gain the component path fields", func(t *testing.T) {
		input := [][]string{{"vars", "name"}}
		got := IncludeComponentPathFields(input)
		assert.Equal(t, [][]string{
			{"vars", "name"},
			{"component"},
			{"metadata", "component"},
			{"base_path"},
		}, got)
		// The input is not modified.
		assert.Equal(t, [][]string{{"vars", "name"}}, input)
	})

	t.Run("fields already present are not repeated", func(t *testing.T) {
		got := IncludeComponentPathFields([][]string{{"metadata", "component"}, {"vars"}})
		assert.Equal(t, [][]string{
			{"metadata", "component"},
			{"vars"},
			{"component"},
			{"base_path"},
		}, got)
	})

	t.Run("result does not alias the added fields", func(t *testing.T) {
		got := IncludeComponentPathFields([][]string{{"vars"}})
		got[1][0] = "changed"
		again := IncludeComponentPathFields([][]string{{"vars"}})
		assert.Equal(t, []string{"component"}, again[1])
	})
}
