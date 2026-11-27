package queue

import (
	"errors"
	"fmt"
	"time"
)

// ErrMaxAttempts is the cause OnAbandonTx and OnAbandoned get for an item
// abandoned because its last attempt failed. It wraps that attempt's error.
var ErrMaxAttempts = errors.New("queue: max attempts reached")

// abandonCause is the cause OnAbandonTx and OnAbandoned get for an item
// abandoned after its attempt ended with err: err itself when it is permanent,
// ErrLeaseExpired when the lease expired, and otherwise ErrMaxAttempts wrapping
// err without its retry delay.
func abandonCause(err error) error {
	switch {
	case IsPermanent(err):
		return err
	case errors.Is(err, ErrLeaseExpired):
		return ErrLeaseExpired
	}
	if ra, ok := err.(*retryAfterError); ok && ra.inner != nil {
		err = ra.inner
	}
	return fmt.Errorf("%w: %w", ErrMaxAttempts, err)
}

// Wrap the given error in a permanent error.
// Permanent errors are not retried, but abandoned right away.
func Permanent(err error) error {
	return &permanentError{err}
}

// Is the given a permanent error?
func IsPermanent(err error) bool {
	return errors.Is(err, errPermanent)
}

// Implements a permanent error
type permanentError struct {
	inner error
}

// Sentinel error for permanent errors.
var errPermanent = &permanentError{}

// Implement error interface.
func (pe *permanentError) Error() string {
	if pe.inner == nil {
		return "permanent"
	}
	return fmt.Sprintf("permanent: %s", pe.inner.Error())
}

// Unwrap to inner error.
func (pe *permanentError) Unwrap() error {
	if pe == nil {
		return nil
	}
	return pe.inner
}

// Is reports whether any error in pe's chain matches target.
func (pe *permanentError) Is(target error) bool {
	return target == errPermanent
}

// Wrap the given error in a "retry after" error.
// RetryAfter errors are retried using a custom backoff delay.
func RetryAfter(err error, delay time.Duration) error {
	return &retryAfterError{
		inner: err,
		delay: delay,
	}
}

// Is the given a retry-after error?
// If so, returns the true and the delay.
// Otherwise false, 0 is returned.
func IsRetryAfter(err error) (bool, time.Duration) {
	var raErr *retryAfterError
	if errors.As(err, &raErr) {
		return true, raErr.delay
	}
	return false, 0
}

// Implements a retry-after error
type retryAfterError struct {
	inner error
	delay time.Duration
}

// Sentinel error for retry-after errors.
var errRetryAfter = &retryAfterError{}

// Implement error interface.
func (raErr *retryAfterError) Error() string {
	if raErr.inner == nil {
		return fmt.Sprintf("retry-after %s", raErr.delay)
	}
	return fmt.Sprintf("retry-after %s: %s", raErr.delay, raErr.inner.Error())
}

// Unwrap to inner error.
func (raErr *retryAfterError) Unwrap() error {
	if raErr == nil {
		return nil
	}
	return raErr.inner
}

// Is reports whether any error in pe's chain matches target.
func (raErr *retryAfterError) Is(target error) bool {
	return target == errRetryAfter
}
