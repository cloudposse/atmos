//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -destination=mock_artifact_roundtripper_test.go -package=toolchain_test net/http RoundTripper
//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -destination=mock_artifact_readcloser_test.go -package=toolchain_test io ReadCloser

package toolchain_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain"
)

const developmentBinary = "exact development artifact bytes"

func TestDevelopmentArtifactDownloadConfiguredIdleTimeout(t *testing.T) {
	artifactNames := map[string]string{
		"linux/amd64": "build-artifacts-linux", "darwin/arm64": "build-artifacts-macos",
		"darwin/amd64": "build-artifacts-macos-intel", "windows/amd64": "build-artifacts-windows",
	}
	name, supported := artifactNames[runtime.GOOS+"/"+runtime.GOARCH]
	if !supported {
		t.Skip("no development artifact for this platform")
	}
	binaryName := "atmos"
	if runtime.GOOS == "windows" {
		binaryName += ".exe"
	}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.Create(binaryName)
	require.NoError(t, err)
	_, err = io.WriteString(entry, developmentBinary)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	for _, tt := range []struct {
		name      string
		yaml      string
		env       string
		delays    []time.Duration
		elapsed   time.Duration
		wantStall bool
		wantIdle  string
		sha       bool
	}{
		{name: "omitted permits 40 seconds without body bytes", delays: []time.Duration{time.Second, 40 * time.Second}, elapsed: 41 * time.Second},
		{name: "omitted stalls at five minutes", delays: []time.Duration{6 * time.Minute}, elapsed: 5 * time.Minute, wantStall: true, wantIdle: "5m"},
		{name: "explicit 30 seconds stalls after partial body", yaml: "30s", delays: []time.Duration{time.Second, 40 * time.Second}, elapsed: 31 * time.Second, wantStall: true, wantIdle: "30s"},
		{name: "environment 20 seconds overrides YAML 30 seconds", yaml: "30s", env: "20s", delays: []time.Duration{40 * time.Second}, elapsed: 20 * time.Second, wantStall: true, wantIdle: "20s"},
		{name: "progress renews the environment timeout", yaml: "5s", env: "20s", delays: []time.Duration{15 * time.Second, 15 * time.Second, 15 * time.Second}, elapsed: 45 * time.Second},
		{name: "commit artifact uses the same configured timeout", yaml: "30s", env: "20s", delays: []time.Duration{40 * time.Second}, elapsed: 20 * time.Second, wantStall: true, wantIdle: "20s", sha: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			homedir.Reset()
			t.Cleanup(homedir.Reset)

			root := t.TempDir()
			t.Chdir(root)
			temp := t.TempDir()
			for _, variable := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(variable, temp)
			}
			t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
			t.Setenv("ATMOS_TOOLCHAIN_DOWNLOAD_IDLE_TIMEOUT", tt.env)
			t.Setenv("ATMOS_TOOLCHAIN_GITHUB_URL", "https://github.com")
			t.Setenv("ATMOS_TOOLCHAIN_GITHUB_API_URL", "https://api.github.com")
			t.Setenv("ATMOS_GITHUB_CLI", "")
			t.Setenv("ATMOS_GITHUB_TOKEN", "")
			t.Setenv("ATMOS_PRO_GITHUB_TOKEN", "")
			t.Setenv("GITHUB_TOKEN", "")
			yaml := "base_path: .\ntoolchain:\n  install_path: .tools\n"
			if tt.yaml != "" {
				yaml += "  download_idle_timeout: " + tt.yaml + "\n"
			}
			require.NoError(t, os.WriteFile(filepath.Join(root, "atmos.yaml"), []byte(yaml), 0o600))
			cfg, err := config.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
			require.NoError(t, err)
			previous := toolchain.GetAtmosConfig()
			toolchain.SetAtmosConfig(&cfg)
			t.Cleanup(func() { toolchain.SetAtmosConfig(previous) })

			ctrl := gomock.NewController(t)
			fixture := &developmentArtifactFixture{artifactName: name, data: archive.Bytes(), delays: tt.delays, ctrl: ctrl}
			transport := NewMockRoundTripper(ctrl)
			transport.EXPECT().RoundTrip(gomock.Any()).DoAndReturn(fixture.response).AnyTimes()
			original := http.DefaultTransport
			http.DefaultTransport = transport
			t.Cleanup(func() { http.DefaultTransport = original })
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				var path string
				var err error
				if tt.sha {
					path, err = toolchain.InstallFromSHA("abcdef0123456789abcdef0123456789abcdef01", false)
				} else {
					path, err = toolchain.InstallFromPR(123, false)
				}
				elapsed := time.Since(start)
				t.Logf("elapsed %s with project value %q and environment value %q", elapsed, tt.yaml, tt.env)
				require.Equal(t, tt.elapsed, elapsed)
				if tt.wantStall {
					require.ErrorContains(t, err, "no download progress for "+tt.wantIdle)
					require.Empty(t, path)
				} else {
					require.NoError(t, err)
					content, err := os.ReadFile(path)
					require.NoError(t, err)
					require.Equal(t, developmentBinary, string(content))
				}
				require.True(t, fixture.closed, "the HTTP body must close")
				entries, err := os.ReadDir(temp)
				require.NoError(t, err)
				require.Empty(t, entries, "failed and completed installs remove the temporary ZIP")
			})
		})
	}
}

type developmentArtifactFixture struct {
	artifactName string
	data         []byte
	delays       []time.Duration
	closed       bool
	ctrl         *gomock.Controller
}

func (tr *developmentArtifactFixture) response(req *http.Request) (*http.Response, error) {
	var json string
	switch req.URL.Path {
	case "/repos/cloudposse/atmos/pulls/123":
		json = `{"head":{"sha":"abcdef0123456789abcdef0123456789abcdef01"}}`
	case "/repos/cloudposse/atmos/actions/runs":
		json = `{"total_count":1,"workflow_runs":[{"id":456,"name":"Tests","run_started_at":"2026-01-01T00:00:00Z"}]}`
	case "/repos/cloudposse/atmos/actions/runs/456/artifacts":
		json = fmt.Sprintf(`{"total_count":1,"artifacts":[{"id":789,"name":%q,"size_in_bytes":%d,"archive_download_url":"https://api.github.com/artifact.zip"}]}`, tr.artifactName, len(tr.data))
	case "/artifact.zip":
		reader := &delayedArtifactReader{ctx: req.Context(), data: tr.data, delays: tr.delays}
		body := NewMockReadCloser(tr.ctrl)
		body.EXPECT().Read(gomock.Any()).DoAndReturn(reader.read).AnyTimes()
		body.EXPECT().Close().DoAndReturn(func() error {
			tr.closed = true
			return nil
		})
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header), Request: req, ContentLength: int64(len(tr.data)),
			Body: body,
		}, nil
	default:
		return nil, fmt.Errorf("unexpected HTTP request %s", req.URL)
	}
	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Request: req, Body: io.NopCloser(strings.NewReader(json)),
	}, nil
}

type delayedArtifactReader struct {
	ctx    context.Context
	data   []byte
	delays []time.Duration
}

func (b *delayedArtifactReader) read(p []byte) (int, error) {
	if len(b.data) == 0 {
		return 0, io.EOF
	}
	select {
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	case <-time.After(b.delays[0]):
	}
	n := copy(p, b.data[:len(b.data)/len(b.delays)])
	b.data = b.data[n:]
	b.delays = b.delays[1:]
	return n, nil
}
