package manage_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/plugin/install"
	"github.com/cloudposse/atmos/pkg/plugin/manage"
	"github.com/cloudposse/atmos/pkg/ui"
)

type progressOutput struct {
	buf      bytes.Buffer
	rendered chan struct{}
}

func (o *progressOutput) Write(p []byte) (int, error) {
	n, err := o.buf.Write(p)
	if bytes.Contains(p, []byte("512 B/")) {
		select {
		case o.rendered <- struct{}{}:
		default:
		}
	}
	return n, err
}

func TestDownloadProgressDuringAddAndRestore(t *testing.T) {
	t.Setenv("TERM", "xterm")
	t.Setenv("NO_COLOR", "1")
	previous := viper.Get("force-tty")
	viper.Set("force-tty", true)
	t.Cleanup(func() { viper.Set("force-tty", previous) })
	ctx, err := iolib.NewContext()
	require.NoError(t, err)
	ui.InitFormatter(ctx)
	t.Cleanup(ui.Reset)
	out := &progressOutput{rendered: make(chan struct{}, 1)}
	t.Cleanup(iolib.PushUIWriter(out))
	var transfers atomic.Int32
	manager, source, _ := setupRegistry(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || !strings.Contains(r.URL.Path, "/blobs/") {
				next.ServeHTTP(w, r)
				return
			}
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, r)
			for key, values := range rec.Header() {
				w.Header()[key] = values
			}
			data := rec.Body.Bytes()
			if !bytes.Contains(data, []byte("precompiled fixture")) {
				w.WriteHeader(rec.Code)
				_, _ = w.Write(data)
				return
			}
			attempt := transfers.Add(1)
			_, _ = w.Write(data[:512])
			w.(http.Flusher).Flush()
			// The remaining payload cannot arrive until a real renderer tick.
			select {
			case <-out.rendered:
			case <-time.After(5 * time.Second):
				t.Error("no intermediate download frame")
			}
			if attempt < 3 {
				_, _ = w.Write(data[512:])
			}
		})
	})
	require.NoError(t, manager.Add(t.Context(), manage.AddOptions{Alias: "fixture", Source: source, Constraint: "1.0.0"}))
	require.EqualValues(t, 1, transfers.Load())
	first := ansi.Strip(out.buf.String())
	require.NotContains(t, first, "0/1 complete")
	require.Contains(t, first, "Downloading fixture 1.0.0")
	require.Contains(t, first, "Installed fixture 1.0.0")
	config, err := os.ReadFile(filepath.Join(manager.Project, manager.ConfigFile))
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(config, manager.Config))
	manager.Installer.Cache, err = install.NewCache(t.TempDir())
	require.NoError(t, err)
	out.buf.Reset()
	select {
	case <-out.rendered:
	default:
	}
	require.NoError(t, manager.Restore(t.Context(), manage.RestoreOptions{}))
	require.EqualValues(t, 2, transfers.Load())
	text := ansi.Strip(out.buf.String())
	require.Contains(t, text, "Downloading fixture")
	require.Contains(t, text, "512 B/")
	require.Contains(t, text, "Verifying fixture")
	// Truncate the next download after the same intermediate frame.
	manager.Installer.Cache, err = install.NewCache(t.TempDir())
	require.NoError(t, err)
	out.buf.Reset()
	select {
	case <-out.rendered:
	default:
	}
	require.Error(t, manager.Restore(t.Context(), manage.RestoreOptions{}))
	require.Contains(t, out.buf.String(), "512 B/")
	require.NotContains(t, out.buf.String(), "Installing fixture")
}
