package toolchain

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/cloudposse/atmos/pkg/perf"
)

var errArtifactDownloadStalled = errors.New("artifact download timed out")

type artifactProgressReader struct {
	reader     io.Reader
	downloaded int64
	total      int64
	report     func(downloaded, total int64, complete bool)
}

func (r *artifactProgressReader) Read(p []byte) (int, error) {
	defer perf.Track(nil, "toolchain.artifactProgressReader.Read")()

	n, err := r.reader.Read(p)
	if n > 0 {
		r.downloaded += int64(n)
		if r.report != nil {
			r.report(r.downloaded, r.total, false)
		}
	}
	return n, err
}

// artifactDownloadError surfaces the inactivity cause instead of the generic
// context cancellation returned by the HTTP transport when the watchdog fires.
func artifactDownloadError(ctx context.Context, operation string, err error) error {
	cause := context.Cause(ctx)
	if errors.Is(cause, errArtifactDownloadStalled) {
		return fmt.Errorf("%w: %w", ErrPRArtifactDownloadFailed, cause)
	}
	return fmt.Errorf("%w: %s: %w", ErrPRArtifactDownloadFailed, operation, errors.Join(err, cause))
}
