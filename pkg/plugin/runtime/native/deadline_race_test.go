package native

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// callContextAt is a call context with a fixed deadline and error. It reproduces the moment the
// plugin's stream has ended but the host's own deadline timer has not fired yet: the deadline has
// passed while Err is still nil.
type callContextAt struct {
	context.Context
	deadline    time.Time
	hasDeadline bool
	err         error
}

func (c callContextAt) Deadline() (time.Time, bool) { return c.deadline, c.hasDeadline }

func (c callContextAt) Err() error { return c.err }

// serverDeadlineReset is what a gRPC client reports when the plugin's gRPC server reaches the
// propagated deadline first: grpc-go closes the stream with RST_STREAM(CANCEL), which the client
// maps to codes.Canceled.
var serverDeadlineReset = status.Error(codes.Canceled, "stream terminated by RST_STREAM with error code: CANCEL")

func TestDeadlineExceededRecognizesTheServerDeadlineReset(t *testing.T) {
	t.Parallel()
	passed := time.Now().Add(-time.Millisecond)
	ahead := time.Now().Add(time.Hour)
	tests := map[string]struct {
		ctx  callContextAt
		err  error
		want bool
	}{
		// The host's deadline has fired: always a timeout, whatever the call returned.
		"host deadline fired": {
			ctx: callContextAt{deadline: passed, hasDeadline: true, err: context.DeadlineExceeded}, err: serverDeadlineReset, want: true,
		},
		"server reported DeadlineExceeded first": {
			ctx: callContextAt{deadline: ahead, hasDeadline: true}, err: status.Error(codes.DeadlineExceeded, "deadline"), want: true,
		},
		// The regression: the server's stream reset arrives before the host's timer fires (#3844 CI).
		"server reset the stream at the deadline": {
			ctx: callContextAt{deadline: passed, hasDeadline: true}, err: serverDeadlineReset, want: true,
		},
		// A cancellation before the deadline is not a timeout.
		"stream cancelled before the deadline": {
			ctx: callContextAt{deadline: ahead, hasDeadline: true}, err: serverDeadlineReset, want: false,
		},
		"caller cancelled the call": {
			ctx: callContextAt{deadline: passed, hasDeadline: true, err: context.Canceled}, err: serverDeadlineReset, want: false,
		},
		"call without a deadline": {
			ctx: callContextAt{}, err: serverDeadlineReset, want: false,
		},
		"other failure after the deadline": {
			ctx: callContextAt{deadline: passed, hasDeadline: true}, err: status.Error(codes.Internal, "boom"), want: false,
		},
		"plain error after the deadline": {
			ctx: callContextAt{deadline: passed, hasDeadline: true}, err: errors.New("boom"), want: false,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test.ctx.Context = context.Background()
			require.Equal(t, test.want, deadlineExceeded(test.ctx, test.err))
		})
	}
}
