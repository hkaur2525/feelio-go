package llm

import (
	"context"
	"fmt"
	"time"
)

// WithRetry wraps c so retryable failures are retried up to maxRetries times
// with exponential backoff (base 500 ms, doubling, capped at 8 s). Each attempt
// is bounded by timeout when it is positive. This is the single retry authority:
// providers disable their SDK's own retries.
func WithRetry(c JSONCompleter, maxRetries int, timeout time.Duration) JSONCompleter {
	return &retrying{inner: c, max: max(0, maxRetries), timeout: timeout, base: 500 * time.Millisecond}
}

type retrying struct {
	inner   JSONCompleter
	max     int
	timeout time.Duration
	base    time.Duration
}

func (r *retrying) Name() string { return r.inner.Name() }

func (r *retrying) CompleteJSON(ctx context.Context, req JSONRequest) (JSONResponse, error) {
	var lastErr error
	delay := r.base
	for attempt := 0; attempt <= r.max; attempt++ {
		attemptCtx, cancel := ctx, context.CancelFunc(func() {})
		if r.timeout > 0 {
			attemptCtx, cancel = context.WithTimeout(ctx, r.timeout)
		}
		resp, err := r.inner.CompleteJSON(attemptCtx, req)
		cancel()
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if ctx.Err() != nil || !IsRetryable(err) || attempt == r.max {
			break
		}
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return JSONResponse{}, ctx.Err()
		}
		delay = min(delay*2, 8*time.Second)
	}
	return JSONResponse{}, fmt.Errorf("%s: %w", r.inner.Name(), lastErr)
}
