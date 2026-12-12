package downloadidle

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errStalled = errors.New("download stalled")

func TestWatchdogReaderRenewsOnlyForPositiveReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, watchdog := New(context.Background(), time.Second, errStalled)
		defer watchdog.Stop()
		reader := watchdog.Reader(readSteps{strings.NewReader("abc")})

		var data [1]byte
		for range 3 {
			time.Sleep(750 * time.Millisecond)
			n, err := reader.Read(data[:])
			require.NoError(t, err)
			require.Equal(t, 1, n)
			synctest.Wait()
			require.NoError(t, ctx.Err())
		}
		time.Sleep(750 * time.Millisecond)
		n, err := reader.Read(data[:])
		require.NoError(t, err)
		require.Zero(t, n)
		started := time.Now()
		<-ctx.Done()
		require.ErrorIs(t, context.Cause(ctx), errStalled)
		require.Equal(t, 250*time.Millisecond, time.Since(started))
	})
}

type readSteps struct{ io.Reader }

func (r readSteps) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if errors.Is(err, io.EOF) {
		return 0, nil
	}
	return n, err
}

func TestWatchdog_StaleCallbackAndStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, watchdog := New(context.Background(), time.Second, errStalled)
		defer watchdog.Stop()
		time.Sleep(750 * time.Millisecond)
		watchdog.Progress()
		// Simulate a previously queued callback running after a progress reset.
		watchdog.expire()
		time.Sleep(750 * time.Millisecond)
		require.NoError(t, ctx.Err())
		watchdog.Stop()
		time.Sleep(2 * time.Second)
		assert.ErrorIs(t, context.Cause(ctx), context.Canceled)
		assert.NotErrorIs(t, context.Cause(ctx), errStalled)
	})
}
