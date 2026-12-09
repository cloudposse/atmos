package native

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

//go:generate go run go.uber.org/mock/mockgen -destination=mock_context_test.go -package=native context Context

// serverDeadlineReset is what a gRPC client reports when the plugin's gRPC server reaches the
// propagated deadline first: grpc-go closes the stream with RST_STREAM(CANCEL), which the client
// maps to codes.Canceled.
var serverDeadlineReset = status.Error(codes.Canceled, "stream terminated by RST_STREAM with error code: CANCEL")

// callContext is a call context with a fixed deadline. Its first Err returns first and any later
// Err returns later, which models the host's deadline timer firing between two reads. With
// first nil and the deadline passed, it reproduces the moment the plugin's stream has ended
// but the host's own timer has not fired yet.
func callContext(t *testing.T, deadline time.Time, hasDeadline bool, first, later error) context.Context {
	t.Helper()
	ctx := NewMockContext(gomock.NewController(t))
	ctx.EXPECT().Deadline().Return(deadline, hasDeadline).AnyTimes()
	firstRead := ctx.EXPECT().Err().Return(first).Times(1)
	ctx.EXPECT().Err().Return(later).AnyTimes().After(firstRead)
	return ctx
}

func TestDeadlineExceededRecognizesTheServerDeadlineReset(t *testing.T) {
	t.Parallel()
	passed := time.Now().Add(-time.Millisecond)
	ahead := time.Now().Add(time.Hour)
	tests := map[string]struct {
		deadline    time.Time
		hasDeadline bool
		first       error
		later       error
		err         error
		want        bool
	}{
		// The host's deadline has fired: always a timeout, whatever the call returned.
		"host deadline fired": {
			deadline: passed, hasDeadline: true, first: context.DeadlineExceeded, later: context.DeadlineExceeded,
			err: serverDeadlineReset, want: true,
		},
		"server reported DeadlineExceeded first": {
			deadline: ahead, hasDeadline: true, err: status.Error(codes.DeadlineExceeded, "deadline"), want: true,
		},
		// The regression: the server's stream reset arrives before the host's timer fires (#3844 CI).
		"server reset the stream at the deadline": {
			deadline: passed, hasDeadline: true, err: serverDeadlineReset, want: true,
		},
		// The host's timer fires while the failure is being classified: still a timeout.
		"host deadline fires during classification": {
			deadline: passed, hasDeadline: true, first: nil, later: context.DeadlineExceeded,
			err: serverDeadlineReset, want: true,
		},
		// A cancellation before the deadline is not a timeout.
		"stream cancelled before the deadline": {
			deadline: ahead, hasDeadline: true, err: serverDeadlineReset, want: false,
		},
		"caller cancelled the call": {
			deadline: passed, hasDeadline: true, first: context.Canceled, later: context.Canceled,
			err: serverDeadlineReset, want: false,
		},
		"call without a deadline": {
			err: serverDeadlineReset, want: false,
		},
		"other failure after the deadline": {
			deadline: passed, hasDeadline: true, err: status.Error(codes.Internal, "boom"), want: false,
		},
		"plain error after the deadline": {
			deadline: passed, hasDeadline: true, err: errors.New("boom"), want: false,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := callContext(t, test.deadline, test.hasDeadline, test.first, test.later)
			require.Equal(t, test.want, deadlineExceeded(ctx, test.err))
		})
	}
}
