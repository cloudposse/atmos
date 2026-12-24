//go:build mage

package githubapi

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReserveContext(t *testing.T) {
	cases := []struct {
		name    string
		timeout time.Duration
		want    time.Duration // Time left for the returned context.
	}{
		{name: "keeps back the reserve", timeout: time.Hour, want: 59 * time.Minute},
		{name: "keeps back at most a quarter of a short deadline", timeout: 2 * time.Minute, want: 90 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent, cancelParent := context.WithTimeout(context.Background(), tc.timeout)
			defer cancelParent()
			ctx, cancel := ReserveContext(parent, time.Minute)
			defer cancel()
			deadline, ok := ctx.Deadline()
			require.True(t, ok)
			require.InDelta(t, tc.want.Seconds(), time.Until(deadline).Seconds(), 5)
		})
	}
	t.Run("no deadline gets no reserve", func(t *testing.T) {
		ctx, cancel := ReserveContext(context.Background(), time.Minute)
		_, ok := ctx.Deadline()
		require.False(t, ok)
		cancel()
		require.ErrorIs(t, ctx.Err(), context.Canceled)
	})
	t.Run("expired parent stays expired", func(t *testing.T) {
		parent, cancelParent := context.WithTimeout(context.Background(), -time.Second)
		defer cancelParent()
		ctx, cancel := ReserveContext(parent, time.Minute)
		defer cancel()
		require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
	})
}
