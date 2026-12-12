package hooks

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type observedPreview struct {
	name, kind string
	event      HookEvent
}

func TestSetPreviewObserver(t *testing.T) {
	t.Run("observes previewed hooks and restores on cleanup", func(t *testing.T) {
		var got []observedPreview
		restore := SetPreviewObserver(func(name, kind string, event HookEvent) {
			got = append(got, observedPreview{name, kind, event})
		})
		previewHook("a", "command", AfterTerraformApply)
		previewHook("b", "steps", BeforeTerraformApply)
		restore()
		previewHook("c", "command", AfterTerraformApply)

		require.Len(t, got, 2)
		assert.Equal(t, observedPreview{"a", "command", AfterTerraformApply}, got[0])
		assert.Equal(t, observedPreview{"b", "steps", BeforeTerraformApply}, got[1])
	})

	t.Run("restore reinstates the previous observer", func(t *testing.T) {
		var outer, inner int
		restoreOuter := SetPreviewObserver(func(string, string, HookEvent) { outer++ })
		defer restoreOuter()
		restoreInner := SetPreviewObserver(func(string, string, HookEvent) { inner++ })
		previewHook("x", "command", AfterTerraformApply)
		restoreInner()
		previewHook("y", "command", AfterTerraformApply)

		assert.Equal(t, 1, inner)
		assert.Equal(t, 1, outer)
	})

	t.Run("nil observer disables observation", func(t *testing.T) {
		called := false
		restoreOuter := SetPreviewObserver(func(string, string, HookEvent) { called = true })
		defer restoreOuter()
		restoreNil := SetPreviewObserver(nil)
		defer restoreNil()
		previewHook("x", "command", AfterTerraformApply)
		assert.False(t, called)
	})

	t.Run("safe for concurrent use", func(t *testing.T) {
		var mu sync.Mutex
		count := 0
		restore := SetPreviewObserver(func(string, string, HookEvent) {
			mu.Lock()
			defer mu.Unlock()
			count++
		})
		defer restore()
		var wg sync.WaitGroup
		for range 20 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				notifyPreviewObserver("n", "command", AfterTerraformApply)
			}()
		}
		wg.Wait()
		assert.Equal(t, 20, count)
	})
}
