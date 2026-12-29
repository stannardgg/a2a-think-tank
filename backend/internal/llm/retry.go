package llm

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"net/http"
	"regexp"
	"strconv"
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

// transientStatusRe matches HTTP status codes only in an explicit status context (e.g.
// "HTTP 503", "status code: 429", "api error (HTTP 502)"), preventing unrelated numbers in
// error text (PIDs, ports, byte counts) from triggering retries.
var transientStatusRe = regexp.MustCompile(`(?i)(?:http(?:/\d(?:\.\d)?)?(?:\s+status)?|status(?:\s+code)?|error\s+code|api\s+error|gemini api error)\s*[:=]?\s*\(?\[?(?:429|500|502|503|504|529)\b`)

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

// retryAfterError carries a server-provided Retry-After delay alongside the underlying error.
type retryAfterError struct {
	err   error
	after time.Duration
}

func (e *retryAfterError) Error() string { return e.err.Error() }
func (e *retryAfterError) Unwrap() error { return e.err }

// withRetryAfter wraps err with the delay advertised by an HTTP Retry-After header (if any).
func withRetryAfter(resp *http.Response, err error) error {
	if resp == nil || err == nil {
		return err
	}
	if d, ok := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()); ok {
		return &retryAfterError{err: err, after: d}
	}
	return err
}

// parseRetryAfter understands both delay-seconds and HTTP-date forms of Retry-After.
func parseRetryAfter(value string, now time.Time) (time.Duration, bool) {
	v := strings.TrimSpace(value)
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0, false
		}
		if secs > 120 {
			secs = 120
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		d := t.Sub(now)
		if d < 0 {
			d = 0
		}
		if d > 120*time.Second {
			d = 120 * time.Second
		}
		return d, true
	}
	return 0, false
}

func retryAfterFromError(err error) (time.Duration, bool) {
	var ra *retryAfterError
	if errors.As(err, &ra) && ra.after > 0 {
		return ra.after, true
	}
	return 0, false
}

// jitteredBackoff applies +/-20% random jitter to a base backoff so parallel callers do not retry in lockstep.
func jitteredBackoff(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	factor := 0.8 + rand.Float64()*0.4
	return time.Duration(float64(d) * factor)
}

// retryDelayFor computes the wait before the given retry attempt, honoring Retry-After hints.
func retryDelayFor(attempt int, lastErr error) time.Duration {
	delay := jitteredBackoff(llmRetryDelay(attempt))
	if hint, ok := retryAfterFromError(lastErr); ok && hint > delay {
		delay = hint
	}
	return delay
}

// retryTransient runs fn up to 1+llmMaxTransientRetries times with exponential backoff (+jitter)
// when fn returns a transient error. A Retry-After hint extends the wait when it exceeds the backoff.
func retryTransient(ctx context.Context, fn func() error) error {
	var lastErr error
	for attempt := 0; attempt <= llmMaxTransientRetries; attempt++ {
		if attempt > 0 {
			if !sleepWithContext(ctx, retryDelayFor(attempt, lastErr)) {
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
