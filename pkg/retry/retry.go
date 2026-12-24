package retry

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Func represents a function that can be retried.
type Func func() error

// Executor handles the retry logic.
type Executor struct {
	config schema.RetryConfig
	clock  Clock
}

// Clock supplies retry time and waits; tests can advance time without sleeping.
type Clock interface {
	Now() time.Time
	After(time.Duration) <-chan time.Time
}

type wallClock struct{}

func (wallClock) Now() time.Time                         { return time.Now() }
func (wallClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Option configures a retry executor.
type Option func(*Executor)

// WithClock replaces the retry clock. Implementations must support concurrent use.
func WithClock(clock Clock) Option {
	return func(e *Executor) {
		if clock != nil {
			e.clock = clock
		}
	}
}

// New creates a new retry executor with the given config.
//
//nolint:gocritic // Preserve the existing value-based configuration API.
func New(config schema.RetryConfig, opts ...Option) *Executor {
	// An empty policy has the same meaning as an omitted policy. A partially
	// configured policy still supports unlimited attempts when its limit is omitted.
	if emptyConfig(&config) {
		config = DefaultConfig()
	}
	e := &Executor{
		config: config,
		clock:  wallClock{},
	}
	for _, opt := range opts {
		opt(e)
	}
	return e
}

// IsEmpty reports whether a policy sets no field at all, such as an empty `retry: {}` block. An
// empty policy means the same as no policy: a single attempt.
func IsEmpty(config *schema.RetryConfig) bool {
	return config == nil || emptyConfig(config)
}

func emptyConfig(config *schema.RetryConfig) bool {
	return config.MaxAttempts == nil && config.BackoffStrategy == "" &&
		config.InitialDelay == nil && config.MaxDelay == nil && config.RandomJitter == nil &&
		config.Multiplier == nil && config.MaxElapsedTime == nil && len(config.Conditions) == 0
}

// Execute runs the function with retry logic.
func (e *Executor) Execute(ctx context.Context, fn Func) error {
	return e.ExecuteWithPredicate(ctx, fn, func(err error) bool {
		return true
	})
}

// MaxElapsedTimeError is returned when the retry timeout is exceeded.
type MaxElapsedTimeError struct {
	MaxElapsedTime time.Duration
}

func (e MaxElapsedTimeError) Error() string {
	return fmt.Sprintf("retry timeout exceeded after %v", e.MaxElapsedTime)
}

// UnexpectedError is returned when the retry loop ends unexpectedly.
var UnexpectedError = errors.New("unexpected end of retry loop")

// Validation errors.
var (
	ErrMaxAttemptsMustBePositive    = errors.New("max_attempts must be greater than zero")
	ErrMaxElapsedTimeMustBePositive = errors.New("max_elapsed_time must be greater than zero")
	ErrMultiplierMustBePositive     = errors.New("multiplier must be greater than zero")
	ErrMaxDelayMustBePositive       = errors.New("max_delay must be greater than zero")
	ErrInitialDelayCannotBeNegative = errors.New("initial_delay cannot be negative")
	ErrRandomJitterOutOfRange       = errors.New("random_jitter must be between 0.0 and 1.0")
)

// Validate checks that explicitly set values are valid.
// Returns an error if any field is explicitly set to an invalid value (e.g., zero or negative).
// Nil values are valid and mean "disabled" or "unlimited".
func Validate(config *schema.RetryConfig) error {
	if config == nil {
		return nil
	}
	if err := validatePositiveInt(config.MaxAttempts, ErrMaxAttemptsMustBePositive); err != nil {
		return err
	}
	if err := validatePositiveDuration(config.MaxElapsedTime, ErrMaxElapsedTimeMustBePositive); err != nil {
		return err
	}
	if err := validatePositiveFloat(config.Multiplier, ErrMultiplierMustBePositive); err != nil {
		return err
	}
	if err := validatePositiveDuration(config.MaxDelay, ErrMaxDelayMustBePositive); err != nil {
		return err
	}
	if err := validateNonNegativeDuration(config.InitialDelay, ErrInitialDelayCannotBeNegative); err != nil {
		return err
	}
	return validateJitter(config.RandomJitter)
}

func validatePositiveInt(val *int, err error) error {
	if val != nil && *val <= 0 {
		return err
	}
	return nil
}

func validatePositiveDuration(val *time.Duration, err error) error {
	if val != nil && *val <= 0 {
		return err
	}
	return nil
}

func validatePositiveFloat(val *float64, err error) error {
	if val != nil && *val <= 0 {
		return err
	}
	return nil
}

func validateNonNegativeDuration(val *time.Duration, err error) error {
	if val != nil && *val < 0 {
		return err
	}
	return nil
}

func validateJitter(val *float64) error {
	if val != nil && (*val < 0 || *val > 1) {
		return ErrRandomJitterOutOfRange
	}
	return nil
}

// ExecuteWithPredicate runs the function with retry logic, using the predicate to determine
// if an error should trigger a retry.
func (e *Executor) ExecuteWithPredicate(ctx context.Context, fn Func, shouldRetry func(error) bool) error {
	startTime := e.clock.Now()

	// Determine effective max attempts (nil = unlimited, use MaxInt)
	maxAttempts := math.MaxInt
	if e.config.MaxAttempts != nil {
		maxAttempts = *e.config.MaxAttempts
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Check if we've exceeded max elapsed time (only if MaxElapsedTime is set)
		if e.config.MaxElapsedTime != nil && e.clock.Now().Sub(startTime) > *e.config.MaxElapsedTime {
			return MaxElapsedTimeError{MaxElapsedTime: *e.config.MaxElapsedTime}
		}

		// Execute the function
		err := fn()
		if err == nil {
			return nil // Success!
		}

		if !shouldRetry(err) {
			return err
		}

		// If this was the last attempt, return the error
		if attempt == maxAttempts {
			return fmt.Errorf("max attempts (%d) exceeded, last error: %w", maxAttempts, err)
		}

		// Calculate delay for next attempt
		delay, delayErr := e.nextDelay(attempt, startTime, err)
		if delayErr != nil {
			return delayErr
		}

		// Start the timer before announcing backoff so observers can synchronize cancellation.
		wait := e.clock.After(delay)
		log.Debug("Entering retry backoff", "attempt", attempt, "delay", delay)
		select {
		case <-ctx.Done():
			return fmt.Errorf("context cancelled during retry: %w", ctx.Err())
		case <-wait:
			// Continue to next attempt
		}
	}
	return UnexpectedError
}

// nextDelay applies a server cooldown after the configured cap and jitter.
// Refuse to retry early when that minimum cannot fit the remaining budget.
// An ordinary backoff delay is checked too: a wait that would end past
// max_elapsed_time could only be followed by the budget error, so the executor
// returns that error now instead of holding the caller for the wait. Such a
// delay may end exactly at the budget, because ExecuteWithPredicate still
// starts an attempt at that moment; a server cooldown must end before it.
func (e *Executor) nextDelay(attempt int, startTime time.Time, err error) (time.Duration, error) {
	delay := e.calculateDelay(attempt)
	var retryAfter interface{ RetryAfter() time.Duration }
	cooldown := errors.As(err, &retryAfter)
	if cooldown {
		delay = max(delay, retryAfter.RetryAfter())
	}
	if e.config.MaxElapsedTime == nil {
		return delay, nil
	}
	remaining := *e.config.MaxElapsedTime - e.clock.Now().Sub(startTime)
	// A saturated delay is effectively unbounded, so it never fits the budget.
	if delay > remaining || (cooldown && delay == remaining) {
		return 0, errors.Join(MaxElapsedTimeError{MaxElapsedTime: *e.config.MaxElapsedTime}, err)
	}
	return delay, nil
}

const jitterFlipChance = 0.5

// durationFromFloat converts a delay in nanoseconds to a time.Duration,
// saturating at the largest Duration. Converting an out-of-range float to
// an integer is implementation-defined in Go (on amd64 it yields a large
// negative value), so long exponential backoffs must not overflow into a
// negative delay that would retry immediately.
func durationFromFloat(ns float64) time.Duration {
	// A zero initial delay multiplied by an overflowed power is NaN, which
	// also converts to a negative Duration; a zero delay means no backoff.
	if math.IsNaN(ns) {
		return 0
	}
	if ns >= math.MaxInt64 {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(ns)
}

// calculateDelay calculates the delay for the next retry attempt.
func (e *Executor) calculateDelay(attempt int) time.Duration {
	// Get initial delay (nil = 0, no delay)
	var initialDelay time.Duration
	if e.config.InitialDelay != nil {
		initialDelay = *e.config.InitialDelay
	}

	var delay time.Duration

	switch e.config.BackoffStrategy {
	case schema.BackoffConstant:
		delay = initialDelay
	case schema.BackoffLinear:
		delay = durationFromFloat(float64(initialDelay) * float64(attempt))
	case schema.BackoffExponential:
		// Get multiplier (nil = default 2.0)
		multiplier := 2.0
		if e.config.Multiplier != nil {
			multiplier = *e.config.Multiplier
		}
		delay = durationFromFloat(float64(initialDelay) * math.Pow(multiplier, float64(attempt-1)))
	default:
		delay = initialDelay
	}

	// Apply max delay limit (only if MaxDelay is set)
	if e.config.MaxDelay != nil && delay > *e.config.MaxDelay {
		delay = *e.config.MaxDelay
	}

	// Apply random jitter if configured
	var jitterFactor float64
	if e.config.RandomJitter != nil {
		jitterFactor = *e.config.RandomJitter
	}
	if jitterFactor > 0 {
		jitter := time.Duration(rand.Float64() * float64(delay) * jitterFactor)
		if rand.Float64() < jitterFlipChance {
			delay = durationFromFloat(float64(delay) + float64(jitter))
		} else {
			delay -= jitter
		}

		// Ensure delay is not negative
		if delay < 0 {
			delay = 0
		}

		// Jitter is applied after the cap, so adding jitter can push the
		// delay past max_delay. Re-apply the cap so max_delay stays the
		// maximum delay between retries.
		if e.config.MaxDelay != nil && delay > *e.config.MaxDelay {
			delay = *e.config.MaxDelay
		}
	}

	return delay
}

// Do is a convenience function that creates an executor and runs the function.
// If config is nil, a default single-attempt config is used to ensure consistent
// error messages (e.g., "max attempts (1) exceeded, last error: ...").
func Do(ctx context.Context, config *schema.RetryConfig, fn Func) error {
	effectiveConfig := config
	if effectiveConfig == nil {
		// No explicit retry config = single attempt with consistent error messages.
		effectiveConfig = &schema.RetryConfig{
			MaxAttempts: intPtr(1),
		}
	}
	if err := Validate(effectiveConfig); err != nil {
		return err
	}
	executor := New(*effectiveConfig)
	return executor.Execute(ctx, fn)
}

// With7Params is a convenience function for retrying functions with 7 parameters.
func With7Params[T1 any, T2 any, T3 any, T4 any, T5 any, T6 any, T7 any](ctx context.Context,
	config *schema.RetryConfig,
	fn func(T1, T2, T3, T4, T5, T6, T7) error, a T1, b T2, c T3, d T4, e T5, f T6, g T7,
) error {
	err := Do(ctx, config, func() error {
		return fn(a, b, c, d, e, f, g)
	})
	return err
}

// WithPredicate allows you to specify which errors should trigger a retry.
// If config is nil, the function is executed once without retry.
func WithPredicate(ctx context.Context, config *schema.RetryConfig, fn Func, shouldRetry func(error) bool) error {
	if config == nil {
		// No retry config = run once without retry
		return fn()
	}
	if err := Validate(config); err != nil {
		return err
	}
	executor := New(*config)
	return executor.ExecuteWithPredicate(ctx, fn, shouldRetry)
}

// Helper functions for creating pointer values (useful in tests and config).
func intPtr(i int) *int                          { return &i }
func durationPtr(d time.Duration) *time.Duration { return &d }
func float64Ptr(f float64) *float64              { return &f }

// DefaultConfig returns a sensible default configuration for a single attempt.
// Most fields are nil (disabled/unlimited).
func DefaultConfig() schema.RetryConfig {
	return schema.RetryConfig{
		MaxAttempts:     intPtr(1), // Run once by default
		BackoffStrategy: schema.BackoffExponential,
		// All other fields nil = disabled/unlimited
	}
}
