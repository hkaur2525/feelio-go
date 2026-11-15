package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// HTTPError is a non-2xx provider response. Providers wrap their SDK's API
// error into it so retry policy stays uniform across backends.
type HTTPError struct {
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("provider returned status %d: %s", e.StatusCode, truncate(e.Body, 500))
}

// Retryable reports whether the status indicates a transient condition (408,
// 409, 429 or 5xx) worth retrying.
func (e *HTTPError) Retryable() bool {
	switch e.StatusCode {
	case http.StatusRequestTimeout, http.StatusConflict, http.StatusTooManyRequests:
		return true
	}
	return e.StatusCode >= 500
}

// IsRetryable reports whether err is worth retrying. Classified HTTP errors
// follow Retryable; context cancellation never retries; other errors (network
// failures, timeouts) are treated as transient.
func IsRetryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Retryable()
	}
	var pe *ParseError
	return !errors.As(err, &pe)
}

// ParseError marks a response that arrived but could not be used. Retrying the
// identical request rarely helps, so it is not retryable by default.
type ParseError struct{ Err error }

func (e *ParseError) Error() string { return "parse response: " + e.Err.Error() }
func (e *ParseError) Unwrap() error { return e.Err }

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
