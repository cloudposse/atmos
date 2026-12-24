package step

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestInstallViewportRowsAndCleanup(t *testing.T) {
	_, _, cleanup := setupOutputModeCapture(t)
	defer cleanup()
	require.ErrorIs(t, RunInstallViewport("quiet", func(w io.Writer) error { require.Nil(t, w); return context.Canceled }), context.Canceled)
	viper.Set("force-tty", true)
	t.Cleanup(func() { viper.Set("force-tty", false) })
	require.ErrorIs(t, RunInstallViewport("host", func(w io.Writer) error {
		view := w.(*viewportTail)
		view.SetInstallRows([]string{"Downloading native"})
		_, err := io.WriteString(w, strings.Repeat("x", viewportTailBytes+1))
		require.NoError(t, err)
		require.Len(t, view.snapshot(), viewportTailBytes)
		model := &outputViewportModel{tail: view, width: 80, height: 10, maxHeight: 6, spinner: spinner.New()}
		require.Contains(t, model.View(), "Downloading native")
		return context.Canceled
	}), context.Canceled)
}
