package retry

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

type cooldownError struct{ delay time.Duration }

func (e *cooldownError) Error() string             { return "throttled" }
func (e *cooldownError) RetryAfter() time.Duration { return e.delay }

type cooldownClock struct {
	elapsed time.Duration
	waits   []time.Duration
}

func (c *cooldownClock) Now() time.Time { return time.Unix(0, 0).Add(c.elapsed) }
func (c *cooldownClock) After(d time.Duration) <-chan time.Time {
	c.elapsed += d
	c.waits = append(c.waits, d)
	ch := make(chan time.Time, 1)
	ch <- c.Now()
	return ch
}

func TestRetryAfterSurvivesWrappingCapAndJitter(t *testing.T) {
	clock := &cooldownClock{}
	config := schema.RetryConfig{MaxAttempts: new(2), InitialDelay: new(time.Second), MaxDelay: new(time.Second), RandomJitter: new(1.0)}
	attempts := 0
	err := New(config, WithClock(clock)).Execute(t.Context(), func() error {
		attempts++
		if attempts == 1 {
			return fmt.Errorf("transport: %w", &cooldownError{delay: time.Minute})
		}
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 2, attempts)
	require.Equal(t, []time.Duration{time.Minute}, clock.waits)
}

func TestRetryAfterRespectsRemainingBudgetAndAttempts(t *testing.T) {
	for _, mode := range []string{"budget", "attempts"} {
		t.Run(mode, func(t *testing.T) {
			clock := &cooldownClock{}
			config := schema.RetryConfig{MaxAttempts: new(3), MaxElapsedTime: new(time.Minute)}
			if mode == "attempts" {
				config.MaxAttempts = new(1)
			}
			failure := &cooldownError{delay: 30 * time.Second}
			attempts := 0
			err := New(config, WithClock(clock)).Execute(t.Context(), func() error { attempts++; clock.elapsed += 30 * time.Second; return failure })
			require.ErrorIs(t, err, failure)
			var timeout MaxElapsedTimeError
			require.Equal(t, mode == "budget", errors.As(err, &timeout))
			require.Equal(t, 1, attempts)
			require.Empty(t, clock.waits)
		})
	}
}

// TestBackoffDoesNotWaitPastTheElapsedBudget verifies that an ordinary backoff delay (no server
// cooldown) that cannot fit the remaining max_elapsed_time ends the run at once with the budget
// error and the last failure, instead of holding the caller for a wait no attempt can follow.
func TestBackoffDoesNotWaitPastTheElapsedBudget(t *testing.T) {
	clock := &cooldownClock{}
	config := schema.RetryConfig{
		MaxAttempts:     new(5),
		InitialDelay:    new(time.Minute),
		BackoffStrategy: schema.BackoffConstant,
		MaxElapsedTime:  new(90 * time.Second),
	}
	failure := errors.New("connection reset")
	attempts := 0
	err := New(config, WithClock(clock)).Execute(t.Context(), func() error { attempts++; clock.elapsed += 10 * time.Second; return failure })

	require.ErrorIs(t, err, failure)
	var timeout MaxElapsedTimeError
	require.ErrorAs(t, err, &timeout)
	// The first one-minute wait fits (10s spent, 80s left); the second does not (80s spent, 10s left).
	require.Equal(t, 2, attempts)
	require.Equal(t, []time.Duration{time.Minute}, clock.waits)
}

// TestBackoffEndingExactlyAtTheBudgetStillRuns verifies the boundary of the check above: an
// ordinary delay that ends exactly at max_elapsed_time is waited out, because an attempt may still
// start at that moment.
func TestBackoffEndingExactlyAtTheBudgetStillRuns(t *testing.T) {
	clock := &cooldownClock{}
	config := schema.RetryConfig{
		MaxAttempts:     new(2),
		InitialDelay:    new(time.Minute),
		BackoffStrategy: schema.BackoffConstant,
		MaxElapsedTime:  new(time.Minute),
	}
	attempts := 0
	err := New(config, WithClock(clock)).Execute(t.Context(), func() error {
		attempts++
		if attempts == 1 {
			return errors.New("connection reset")
		}
		return nil
	})

	require.NoError(t, err)
	require.Equal(t, 2, attempts)
	require.Equal(t, []time.Duration{time.Minute}, clock.waits)
}

func TestBackoffLongerThanRemainingBudgetStopsWithoutWaiting(t *testing.T) {
	clock := &cooldownClock{}
	// The second delay (1s * 1e10) saturates time.Duration; without a
	// max_delay it must still be bounded by max_elapsed_time.
	config := schema.RetryConfig{
		BackoffStrategy: schema.BackoffExponential,
		InitialDelay:    new(time.Second),
		Multiplier:      new(1e10),
		RandomJitter:    new(0.0),
		MaxElapsedTime:  new(5 * time.Minute),
	}
	failure := errors.New("unavailable")
	attempts := 0
	err := New(config, WithClock(clock)).Execute(t.Context(), func() error { attempts++; return failure })
	require.ErrorIs(t, err, failure)
	var timeout MaxElapsedTimeError
	require.ErrorAs(t, err, &timeout)
	require.Equal(t, 2, attempts)
	require.Equal(t, []time.Duration{time.Second}, clock.waits)
}
