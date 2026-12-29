//go:build !windows

package terraform

import (
	"bufio"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/muesli/termenv"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/cmd/migrate"
	iolib "github.com/cloudposse/atmos/pkg/io"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
	"github.com/cloudposse/atmos/pkg/ui"
)

func TestInteractiveProgressAndPreviews(t *testing.T) {
	master, slave, err := pty.Open()
	require.NoError(t, err)
	defer master.Close()
	defer slave.Close()
	t.Setenv("TERM", "xterm-256color")
	old := viper.Get("force-tty")
	oldProfile := ui.GetColorProfile()
	t.Cleanup(func() { viper.Set("force-tty", old); ui.SetColorProfile(oldProfile) })
	viper.Set("force-tty", true)
	ioCtx, err := iolib.NewContext()
	require.NoError(t, err)
	ui.InitFormatter(ioCtx)
	t.Cleanup(ui.Reset)
	ui.SetColorProfile(termenv.TrueColor)
	w, _ := prompts(t, t.TempDir())
	w.cmd.SetErr(slave)
	require.False(t, migrate.PlainPrompts(w.cmd))
	// A formatted preview can exceed the PTY buffer. Drain it concurrently
	// and mark completion before closing the slave, which can discard output.
	captured := make(chan string, 1)
	go func() {
		var output strings.Builder
		scanner := bufio.NewScanner(master)
		for scanner.Scan() {
			if scanner.Text() == "preview-complete" {
				captured <- output.String()
				return
			}
			output.WriteString(scanner.Text())
		}
		close(captured)
	}()
	for _, level := range []string{migrate.GuidedInfo, migrate.GuidedWarning, migrate.GuidedSuccess} {
		migrate.GuidedNotice(w.cmd, level, "Preview %s", level)
	}
	migrate.GuidedFile(w.cmd, "main.tf", "terraform {}")
	migrate.GuidedFileTree(w.cmd, []string{"app/main.tf", "app/variables.tf"})
	_, err = slave.WriteString("\npreview-complete\n")
	require.NoError(t, err)
	var output string
	select {
	case text, ok := <-captured:
		require.True(t, ok, "terminal closed before preview completed")
		output = text
	case <-time.After(5 * time.Second):
		t.Fatal("terminal did not deliver the preview")
	}
	for _, word := range []string{"info", "warning", "success", "main.tf", "variables.tf"} {
		require.Contains(t, output, word)
	}
}

func TestInteractiveProgressOutcomes(t *testing.T) {
	master, slave, err := pty.Open()
	require.NoError(t, err)
	defer master.Close()
	defer slave.Close()
	t.Setenv("TERM", "xterm-256color")
	old := viper.Get("force-tty")
	t.Cleanup(func() { viper.Set("force-tty", old) })
	viper.Set("force-tty", true)
	w, _ := prompts(t, t.TempDir())
	w.cmd.SetErr(slave)
	run := &migration.Run{}
	plan := &migration.Plan{Targets: []migration.Target{{Key: "app"}}}
	err = runGuidedProgress(w.cmd, run, "Export", func(ctx context.Context, r *migration.Run) error {
		require.NoError(t, ctx.Err())
		r.Progress("ws", "app", "verified")
		return nil
	}, plan)
	require.NoError(t, err)
	require.Equal(t, "verified", run.Status["app"])
	err = runGuidedProgress(w.cmd, run, "Rehearse", func(_ context.Context, r *migration.Run) error {
		r.Progress("ws", "app", "rehearsing")
		return migration.ErrVerify
	}, nil)
	require.ErrorIs(t, err, migration.ErrVerify)
	require.Equal(t, "rehearsing", run.Status["app"])
}
