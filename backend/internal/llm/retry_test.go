package llm

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestTransientStatusRegexRequiresStatusContext(t *testing.T) {
	cases := []struct {
		msg  string
		want bool
	}{
		{"upstream returned HTTP 503", true},
		{"status code: 429 too many requests", true},
		{"api error 500", true},
		{"gemini api error (502)", true},
		{"HTTP/1.1 529 overloaded", true},
		{"pid 503 exited", false},
		{"port 5000 refused", false},
		{"wrote 4291 bytes", false},
		{"error code 400 bad request", false},
	}
	for _, tc := range cases {
		got := transientStatusRe.MatchString(tc.msg)
		if got != tc.want {
			t.Errorf("transientStatusRe(%q) = %v, want %v", tc.msg, got, tc.want)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if d, ok := parseRetryAfter("2", now); !ok || d != 2*time.Second {
		t.Fatalf("delay-seconds: got (%v,%v)", d, ok)
	}
	if d, ok := parseRetryAfter("999", now); !ok || d != 120*time.Second {
		t.Fatalf("delay cap: got (%v,%v)", d, ok)
	}
	if _, ok := parseRetryAfter("-5", now); ok {
		t.Fatalf("negative seconds should be rejected")
	}
	httpDate := now.Add(30 * time.Second).Format(http.TimeFormat)
	if d, ok := parseRetryAfter(httpDate, now); !ok || d != 30*time.Second {
		t.Fatalf("http-date: got (%v,%v)", d, ok)
	}
	if d, ok := parseRetryAfter(now.Add(-time.Minute).Format(http.TimeFormat), now); !ok || d != 0 {
		t.Fatalf("past http-date should clamp to 0: got (%v,%v)", d, ok)
	}
	if _, ok := parseRetryAfter("not-a-date", now); ok {
		t.Fatalf("garbage value should be ignored")
	}
}

func TestWithRetryAfterAndDelay(t *testing.T) {
	base := errors.New("HTTP 429 rate limit")
	resp := &http.Response{Header: http.Header{"Retry-After": []string{"3"}}}
	err := withRetryAfter(resp, base)
	if err == nil {
		t.Fatal("expected non-nil error")
	}
	if !errors.Is(err, base) {
		t.Fatalf("wrapped error should unwrap to base")
	}
	hint, ok := retryAfterFromError(err)
	if !ok || hint != 3*time.Second {
		t.Fatalf("retryAfterFromError = (%v,%v), want 3s", hint, ok)
	}
	// Retry-After hint must be respected when it exceeds jittered exponential backoff.
	delay := retryDelayFor(1, err)
	if delay < 3*time.Second || delay > 4*time.Second {
		t.Fatalf("retryDelayFor(1, retryAfter=3s) = %v, expected ~3s", delay)
	}
	// Plain transient error without hint uses jittered backoff in a sane range.
	plain := retryDelayFor(2, base)
	if plain < 500*time.Millisecond || plain > 1200*time.Millisecond {
		t.Fatalf("retryDelayFor(2) = %v, expected ~800ms +/-20%%", plain)
	}
}
