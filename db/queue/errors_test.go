package queue

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// TestPermanent verifies the permanent error wrapper and its unwrap behaviour.
func TestPermanent(t *testing.T) {
	t.Run("Error method with inner error", func(t *testing.T) {
		originalErr := errors.New("original error")
		permErr := Permanent(originalErr)
		assert.Equal(t, "permanent: original error", permErr.Error())
	})

	t.Run("Error method with nil inner error", func(t *testing.T) {
		// This is not how Permanent() is intended to be used, but we can test the struct directly.
		permErr := &permanentError{inner: nil}
		assert.Equal(t, "permanent", permErr.Error())
	})

	t.Run("wraps an error", func(t *testing.T) {
		originalErr := errors.New("test error")
		permErr := Permanent(originalErr)
		assert.ErrorIs(t, permErr, originalErr, "Permanent error should wrap the original error")
	})
}

// TestIsPermanent verifies permanent error detection.
func TestIsPermanent(t *testing.T) {
	t.Run("with permanent error", func(t *testing.T) {
		originalErr := errors.New("some error")
		permErr := Permanent(originalErr)
		assert.True(t, IsPermanent(permErr))
	})

	t.Run("with wrapped permanent error", func(t *testing.T) {
		originalErr := errors.New("some error")
		permErr := Permanent(originalErr)
		wrappedErr := fmt.Errorf("wrapped: %w", permErr)
		assert.True(t, IsPermanent(wrappedErr))
	})

	t.Run("with non-permanent error", func(t *testing.T) {
		err := errors.New("a regular error")
		assert.False(t, IsPermanent(err))
	})

	t.Run("with nil error", func(t *testing.T) {
		assert.False(t, IsPermanent(nil))
	})
}

// TestRetryAfter verifies the retry-after wrapper and its delay.
func TestRetryAfter(t *testing.T) {
	t.Run("Error method with inner error", func(t *testing.T) {
		originalErr := errors.New("original error")
		delay := 5 * time.Minute
		retryErr := RetryAfter(originalErr, delay)
		assert.Equal(t, "retry-after 5m0s: original error", retryErr.Error())
	})

	t.Run("Error method with nil inner error", func(t *testing.T) {
		delay := 10 * time.Second
		retryErr := RetryAfter(nil, delay)
		assert.Equal(t, "retry-after 10s", retryErr.Error())
	})

	t.Run("wraps an error", func(t *testing.T) {
		originalErr := errors.New("test error")
		delay := 1 * time.Hour
		retryErr := RetryAfter(originalErr, delay)
		assert.ErrorIs(t, retryErr, originalErr, "RetryAfter error should wrap the original error")
	})
}

// TestIsRetryAfter verifies retry-after error detection.
func TestIsRetryAfter(t *testing.T) {
	t.Run("with retry-after error", func(t *testing.T) {
		originalErr := errors.New("some error")
		delay := 15 * time.Second
		retryErr := RetryAfter(originalErr, delay)

		isRetry, retryDelay := IsRetryAfter(retryErr)
		assert.True(t, isRetry)
		assert.Equal(t, delay, retryDelay)
	})

	t.Run("with wrapped retry-after error", func(t *testing.T) {
		originalErr := errors.New("some error")
		delay := 30 * time.Minute
		retryErr := RetryAfter(originalErr, delay)
		wrappedErr := fmt.Errorf("wrapped: %w", retryErr)

		isRetry, retryDelay := IsRetryAfter(wrappedErr)
		assert.True(t, isRetry)
		assert.Equal(t, delay, retryDelay)
	})

	t.Run("with wrapped and double retry-after error", func(t *testing.T) {
		originalErr := errors.New("some error")
		delay1 := 30 * time.Minute
		delay2 := 45 * time.Minute
		retryErr1 := RetryAfter(originalErr, delay1)
		wrappedErr := fmt.Errorf("wrapped: %w", retryErr1)
		retryErr2 := RetryAfter(wrappedErr, delay2)

		isRetry, retryDelay := IsRetryAfter(retryErr2)
		assert.True(t, isRetry)
		assert.Equal(t, delay2, retryDelay)
	})

	t.Run("with non-retry-after error", func(t *testing.T) {
		err := errors.New("a regular error")
		isRetry, retryDelay := IsRetryAfter(err)
		assert.False(t, isRetry)
		assert.Equal(t, time.Duration(0), retryDelay)
	})

	t.Run("with nil error", func(t *testing.T) {
		isRetry, retryDelay := IsRetryAfter(nil)
		assert.False(t, isRetry)
		assert.Equal(t, time.Duration(0), retryDelay)
	})
}
