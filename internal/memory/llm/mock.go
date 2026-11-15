package llm

import (
	"context"
	"errors"
	"sync"
)

// Mock is a scriptable JSONCompleter for tests and local development. It needs
// no network or credentials. ResponseFunc produces the response for each
// request, so tests can return valid JSON, malformed text or an error. Calls
// records every request.
type Mock struct {
	// ResponseFunc returns the response text (or an error) for a request. When
	// nil, CompleteJSON fails with ErrMockUnscripted.
	ResponseFunc func(req JSONRequest) (string, error)

	mu    sync.Mutex
	calls []JSONRequest
}

// ErrMockUnscripted is returned when a Mock has no ResponseFunc.
var ErrMockUnscripted = errors.New("llm mock: no ResponseFunc set")

// NewMock returns a Mock with the given response function (which may be nil).
func NewMock(fn func(req JSONRequest) (string, error)) *Mock { return &Mock{ResponseFunc: fn} }

func (m *Mock) Name() string { return "mock" }

// CompleteJSON records the request and returns the scripted response.
func (m *Mock) CompleteJSON(ctx context.Context, req JSONRequest) (JSONResponse, error) {
	if err := ctx.Err(); err != nil {
		return JSONResponse{}, err
	}
	m.mu.Lock()
	m.calls = append(m.calls, req)
	fn := m.ResponseFunc
	m.mu.Unlock()
	if fn == nil {
		return JSONResponse{}, ErrMockUnscripted
	}
	text, err := fn(req)
	if err != nil {
		return JSONResponse{}, err
	}
	return JSONResponse{Text: text, Model: "mock"}, nil
}

// Calls returns a copy of the requests received so far.
func (m *Mock) Calls() []JSONRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]JSONRequest(nil), m.calls...)
}

var _ JSONCompleter = (*Mock)(nil)
