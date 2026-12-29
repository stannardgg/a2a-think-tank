package llm

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"
)

const (
	// llmMaxTransientRetries is the number of retries after the initial attempt for
	// transient upstream failures (429 / 5xx / 529 / connection resets).
	llmMaxTransientRetries = 3
	llmRetryBaseDelay      = 400 * time.Millisecond
	llmRetryMaxDelay       = 4 * time.Second
)

var transientStatusRe = regexp.MustCompile(`(?i)(?:^|[^0-9])(?:429|500|502|503|504|529)(?:[^0-9]|$)`)

var transientErrorMarkers = []string{
	"rate limit",
	"rate_limit",
	"too many requests",
	"overloaded",
	"temporarily unavailable",
	"service unavailable",
	"bad gateway",
	"gateway timeout",
	"connection reset",
	"connection refused",
	"broken pipe",
	"unexpected eof",
	"i/o timeout",
	"tls handshake timeout",
	"client.timeout",
	"timeout awaiting",
	"context deadline exceeded while reading",
}

// isTransientLLMError reports whether an upstream LLM/A2A error is likely transient and safe to
// retry. Context cancellation and client-side deadline expiry are never retried.
func isTransientLLMError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		// Distinguish caller-imposed deadlines from upstream timeouts: a request that already
		// exceeded the caller's ctx cannot be retried usefully.
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	if transientStatusRe.MatchString(msg) {
		return true
	}
	for _, marker := range transientErrorMarkers {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func llmRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := llmRetryBaseDelay
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= llmRetryMaxDelay {
			delay = llmRetryMaxDelay
			break
		}
	}
	return delay
}

// sleepWithContext waits for d or until ctx is done. Returns false if ctx ended first.
func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// retryTransient runs fn up to 1+llmMaxTransientRetries times with exponential backoff when
// fn returns a transient error.
func retryTransient(ctx context.Context, fn func() error) error {
	var lastErr error
	for attempt := 0; attempt <= llmMaxTransientRetries; attempt++ {
		if attempt > 0 {
			if !sleepWithContext(ctx, llmRetryDelay(attempt)) {
				if lastErr != nil {
					return lastErr
				}
				return ctx.Err()
			}
		}
		err := fn()
		if err == nil {
			return nil
		}
		if !isTransientLLMError(err) {
			return err
		}
		lastErr = err
	}
	return lastErr
}
