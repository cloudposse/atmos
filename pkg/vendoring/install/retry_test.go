package install

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestEffectiveRetryConfig(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	durPtr := func(v time.Duration) *time.Duration { return &v }
	floatPtr := func(v float64) *float64 { return &v }

	global := &schema.RetryConfig{
		MaxAttempts:     intPtr(5),
		BackoffStrategy: schema.BackoffExponential,
		InitialDelay:    durPtr(2 * time.Second),
		MaxDelay:        durPtr(30 * time.Second),
		RandomJitter:    floatPtr(0.1),
		Multiplier:      floatPtr(2),
		MaxElapsedTime:  durPtr(5 * time.Minute),
		Conditions:      []string{"timeout"},
	}
	configWith := func(retry *schema.RetryConfig) *schema.AtmosConfiguration {
		return &schema.AtmosConfiguration{Vendor: schema.Vendor{Retry: retry}}
	}

	t.Run("neither configured", func(t *testing.T) {
		assert.Nil(t, effectiveRetryConfig(configWith(nil), nil))
		assert.Nil(t, effectiveRetryConfig(nil, nil))
	})

	t.Run("only source configured", func(t *testing.T) {
		source := &schema.RetryConfig{MaxAttempts: intPtr(2)}
		assert.Same(t, source, effectiveRetryConfig(configWith(nil), source))
		assert.Same(t, source, effectiveRetryConfig(nil, source))
	})

	t.Run("only global configured applies to the source", func(t *testing.T) {
		got := effectiveRetryConfig(configWith(global), nil)
		require.NotNil(t, got)
		assert.Equal(t, *global, *got)
		assert.NotSame(t, global, got, "the result must not alias the global configuration")
	})

	t.Run("source fields override global fields", func(t *testing.T) {
		source := &schema.RetryConfig{
			MaxAttempts:     intPtr(1),
			BackoffStrategy: schema.BackoffConstant,
			InitialDelay:    durPtr(time.Second),
			MaxDelay:        durPtr(3 * time.Second),
			RandomJitter:    floatPtr(0),
			Multiplier:      floatPtr(1.5),
			MaxElapsedTime:  durPtr(time.Minute),
			Conditions:      []string{"connection reset"},
		}
		got := effectiveRetryConfig(configWith(global), source)
		require.NotNil(t, got)
		assert.Equal(t, *source, *got)
	})

	t.Run("unset source fields inherit global fields", func(t *testing.T) {
		source := &schema.RetryConfig{MaxAttempts: intPtr(7)}
		got := effectiveRetryConfig(configWith(global), source)
		require.NotNil(t, got)
		assert.Equal(t, 7, *got.MaxAttempts)
		assert.Equal(t, schema.BackoffExponential, got.BackoffStrategy)
		assert.Equal(t, 2*time.Second, *got.InitialDelay)
		assert.Equal(t, 30*time.Second, *got.MaxDelay)
		assert.InDelta(t, 0.1, *got.RandomJitter, 1e-9)
		assert.InDelta(t, 2.0, *got.Multiplier, 1e-9)
		assert.Equal(t, 5*time.Minute, *got.MaxElapsedTime)
		assert.Equal(t, []string{"timeout"}, got.Conditions)
		assert.Equal(t, 5, *global.MaxAttempts, "merging must not mutate the global configuration")
	})
}
