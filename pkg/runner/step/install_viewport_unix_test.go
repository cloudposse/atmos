//go:build !windows

package step

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/stretchr/testify/require"

	iolib "github.com/cloudposse/atmos/pkg/io"
)

func TestInstallViewportOnTerminal(t *testing.T) {
	if release := os.Getenv("ATMOS_TEST_VIEWPORT_RELEASE"); release != "" {
		iolib.Reset()
		require.NoError(t, iolib.Initialize())
		err := RunInstallViewport("Installing sample (brew)", func(w io.Writer) error {
			w.(interface{ SetInstallRows([]string) }).SetInstallRows([]string{"Installing native@1.2"})
			// Publish one batch so every rendered frame sees either no manager
			// rows or the complete batch. The PTY transcript retains earlier frames.
			var rows strings.Builder
			for i := range 12 {
				fmt.Fprintf(&rows, "manager-line-%02d\n", i)
			}
			if _, err := io.WriteString(w, rows.String()); err != nil {
				return err
			}
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(release); err == nil {
					return nil
				}
				time.Sleep(10 * time.Millisecond)
			}
			return fmt.Errorf("live rows never rendered")
		})
		require.NoError(t, err)
		return
	}
	exe, err := os.Executable()
	require.NoError(t, err)
	release := filepath.Join(t.TempDir(), "release")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestInstallViewportOnTerminal$")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "ATMOS_TEST_VIEWPORT_RELEASE="+release)
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 90})
	require.NoError(t, err)
	defer tty.Close()
	type readResult struct {
		output string
		err    error
	}
	read := make(chan readResult, 1)
	go func() {
		var screen bytes.Buffer
		var chunk [4096]byte
		marked := false
		for {
			n, err := tty.Read(chunk[:])
			screen.Write(chunk[:n])
			if !marked && bytes.Contains(screen.Bytes(), []byte("manager-line-11")) {
				marked = true
				if err := os.WriteFile(release, nil, 0o600); err != nil {
					read <- readResult{"", err}
					return
				}
			}
			if err != nil {
				read <- readResult{output: screen.String()}
				return
			}
		}
	}()
	err = cmd.Wait()
	captured := <-read
	require.NoError(t, err, captured.output)
	require.NoError(t, captured.err)
	require.Contains(t, captured.output, "Installing native@1.2")
	require.Contains(t, captured.output, "Installing sample (brew)")
	for i := 7; i < 12; i++ {
		require.Contains(t, captured.output, fmt.Sprintf("manager-line-%02d", i))
	}
	require.NotContains(t, captured.output, "manager-line-06")
	require.FileExists(t, release)
}
