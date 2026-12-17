package compliance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	stdio "io"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/aws/security"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/ui"
)

// renderTestStreams is a minimal iolib.Streams implementation backed by buffers.
type renderTestStreams struct {
	stdin  *bytes.Buffer
	stdout *bytes.Buffer
	stderr *bytes.Buffer
}

func (s *renderTestStreams) Input() stdio.Reader     { return s.stdin }
func (s *renderTestStreams) Output() stdio.Writer    { return s.stdout }
func (s *renderTestStreams) Error() stdio.Writer     { return s.stderr }
func (s *renderTestStreams) RawOutput() stdio.Writer { return s.stdout }
func (s *renderTestStreams) RawError() stdio.Writer  { return s.stderr }

// captureComplianceUI routes pkg/ui output to a buffer for the duration of the test.
func captureComplianceUI(t *testing.T) *bytes.Buffer {
	t.Helper()
	stderr := &bytes.Buffer{}
	streams := &renderTestStreams{stdin: &bytes.Buffer{}, stdout: &bytes.Buffer{}, stderr: stderr}
	ioCtx, err := iolib.NewContext(iolib.WithStreams(streams))
	require.NoError(t, err)
	ui.InitFormatter(ioCtx)
	t.Cleanup(ui.ReinitFormatter)
	return stderr
}

// TestRenderComplianceReports_MissingFrameworkWarnsForEveryFormat verifies that a
// framework without compliance data is reported on stderr regardless of the output
// format, while the frameworks that do have data are still rendered.
func TestRenderComplianceReports_MissingFrameworkWarnsForEveryFormat(t *testing.T) {
	for _, format := range []security.OutputFormat{security.FormatJSON, security.FormatSARIF, security.FormatMarkdown} {
		t.Run(string(format), func(t *testing.T) {
			stderr := captureComplianceUI(t)
			ctrl := gomock.NewController(t)
			fetcher := security.NewMockFindingFetcher(ctrl)
			fetcher.EXPECT().FetchComplianceStatus(gomock.Any(), "pci-dss", "prod").Return(nil, nil)
			fetcher.EXPECT().FetchComplianceStatus(gomock.Any(), "cis-aws", "prod").Return(&security.ComplianceReport{
				Framework: "cis-aws", TotalControls: 2, PassingControls: 2,
			}, nil)

			var out bytes.Buffer
			err := renderComplianceReports(context.Background(), fetcher, security.NewReportRenderer(format),
				[]string{"pci-dss", "cis-aws"}, &complianceRenderOptions{
					stack: "prod", format: format, toFile: true, output: &out,
				})
			require.NoError(t, err)

			assert.Contains(t, ansi.Strip(stderr.String()), "No compliance data available for framework: pci-dss")
			assert.NotContains(t, out.String(), "No compliance data available", "the warning must not pollute the report output")
			assert.NotEmpty(t, out.String(), "the framework with data is still rendered")
		})
	}
}

// TestRenderComplianceReports_NoWarningWhenDataPresent is the negative path: no
// warning is emitted when every framework returns data.
func TestRenderComplianceReports_NoWarningWhenDataPresent(t *testing.T) {
	stderr := captureComplianceUI(t)
	ctrl := gomock.NewController(t)
	fetcher := security.NewMockFindingFetcher(ctrl)
	fetcher.EXPECT().FetchComplianceStatus(gomock.Any(), "cis-aws", "").Return(&security.ComplianceReport{
		Framework: "cis-aws",
		FailingDetails: []security.ComplianceControl{
			{ControlID: "CIS.1.1", Title: "Keep me"},
			{ControlID: "CIS.1.2", Title: "Drop me"},
		},
		FailingControls: 2,
	}, nil)

	var out bytes.Buffer
	err := renderComplianceReports(context.Background(), fetcher, security.NewReportRenderer(security.FormatJSON),
		[]string{"cis-aws"}, &complianceRenderOptions{
			format: security.FormatJSON, output: &out, controlFilter: map[string]bool{"CIS.1.1": true},
		})
	require.NoError(t, err)
	assert.NotContains(t, ansi.Strip(stderr.String()), "No compliance data available")

	var rendered security.ComplianceReport
	require.NoError(t, json.Unmarshal(out.Bytes(), &rendered))
	require.Len(t, rendered.FailingDetails, 1)
	assert.Equal(t, "CIS.1.1", rendered.FailingDetails[0].ControlID, "the --controls filter is applied")
}

func TestRenderComplianceReports_FetchErrorIsWrapped(t *testing.T) {
	captureComplianceUI(t)
	ctrl := gomock.NewController(t)
	fetcher := security.NewMockFindingFetcher(ctrl)
	fetcher.EXPECT().FetchComplianceStatus(gomock.Any(), "cis-aws", "").Return(nil, errUtils.ErrAWSSecurityInvalidFormat)

	err := renderComplianceReports(context.Background(), fetcher, security.NewReportRenderer(security.FormatJSON),
		[]string{"cis-aws"}, &complianceRenderOptions{format: security.FormatJSON, output: &bytes.Buffer{}})
	require.ErrorIs(t, err, errUtils.ErrAWSSecurityFetchFailed)
	require.ErrorIs(t, err, errUtils.ErrAWSSecurityInvalidFormat)
}

// TestRenderComplianceReports_MarkdownToTerminal covers Markdown output without --file:
// the report is rendered through the UI layer rather than written to the output writer.
func TestRenderComplianceReports_MarkdownToTerminal(t *testing.T) {
	captureComplianceUI(t)
	ctrl := gomock.NewController(t)
	fetcher := security.NewMockFindingFetcher(ctrl)
	fetcher.EXPECT().FetchComplianceStatus(gomock.Any(), "cis-aws", "").Return(&security.ComplianceReport{
		Framework: "cis-aws", FrameworkTitle: "CIS AWS Foundations", TotalControls: 1, PassingControls: 1,
	}, nil)

	var out bytes.Buffer
	err := renderComplianceReports(context.Background(), fetcher, security.NewReportRenderer(security.FormatMarkdown),
		[]string{"cis-aws"}, &complianceRenderOptions{format: security.FormatMarkdown, output: &out})
	require.NoError(t, err)
	assert.Empty(t, out.String(), "terminal Markdown goes through the UI layer, not the file writer")
}

// errFailingWriter is the error returned by failingWriter.
var errFailingWriter = errors.New("disk full")

// failingWriter is an io.Writer whose writes always fail.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errFailingWriter }

// TestRenderComplianceReports_WriteErrorIsReturned verifies that a failure while
// writing the rendered report to the output destination aborts the run with that error.
func TestRenderComplianceReports_WriteErrorIsReturned(t *testing.T) {
	captureComplianceUI(t)
	ctrl := gomock.NewController(t)
	fetcher := security.NewMockFindingFetcher(ctrl)
	fetcher.EXPECT().FetchComplianceStatus(gomock.Any(), "cis-aws", "").Return(&security.ComplianceReport{
		Framework: "cis-aws", TotalControls: 1, PassingControls: 1,
	}, nil)

	err := renderComplianceReports(context.Background(), fetcher, security.NewReportRenderer(security.FormatJSON),
		[]string{"cis-aws", "pci-dss"}, &complianceRenderOptions{format: security.FormatJSON, output: failingWriter{}})
	require.ErrorIs(t, err, errFailingWriter)
}
