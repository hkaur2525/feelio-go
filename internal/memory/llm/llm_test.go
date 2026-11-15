package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hkaur2525/feelio/internal/config"
)

func chatBody(content, finish, refusal string) map[string]any {
	msg := map[string]any{"role": "assistant", "content": content}
	if refusal != "" {
		msg["refusal"] = refusal
		msg["content"] = nil
	}
	return map[string]any{
		"id": "c1", "object": "chat.completion", "created": 1, "model": "gpt-deploy",
		"choices": []map[string]any{{"index": 0, "finish_reason": finish, "message": msg}},
		"usage":   map[string]any{"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18},
	}
}

func TestAzureRequestShapeAndResponse(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("api-key") != "key" || r.Header.Get("Authorization") != "Bearer key" {
			t.Errorf("auth headers wrong")
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(chatBody(`{"ok":true}`, "stop", ""))
	}))
	defer srv.Close()

	a := NewAzureOpenAI("key", "default-deploy", srv.URL+"/openai/v1/")
	resp, err := a.CompleteJSON(context.Background(), JSONRequest{
		Kind: CallKindClaimLayer, System: "sys", User: "usr", MaxTokens: 500,
		Schema:     map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}}, "required": []string{"ok"}, "additionalProperties": false},
		SchemaName: "claims",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != `{"ok":true}` || resp.Usage == nil || resp.Usage.PromptTokens != 11 || resp.Usage.CompletionTokens != 7 {
		t.Errorf("response: %+v", resp)
	}
	if got["model"] != "default-deploy" {
		t.Errorf("model = %v", got["model"])
	}
	if _, has := got["temperature"]; has {
		t.Error("temperature must not be sent")
	}
	rf, _ := got["response_format"].(map[string]any)
	js, _ := rf["json_schema"].(map[string]any)
	if rf["type"] != "json_schema" || js["name"] != "claims" || js["strict"] != true {
		t.Errorf("response_format = %v", rf)
	}
	if got["max_completion_tokens"] != float64(500) {
		t.Errorf("max_completion_tokens = %v", got["max_completion_tokens"])
	}

	// Per-request model override and json_object fallback without a schema.
	_, _ = a.CompleteJSON(context.Background(), JSONRequest{Kind: CallKindGraphProjection, Model: "other", System: "s", User: "u"})
	rf, _ = got["response_format"].(map[string]any)
	if got["model"] != "other" || rf["type"] != "json_object" {
		t.Errorf("override/fallback: model=%v format=%v", got["model"], rf)
	}
}

func TestAzureErrorsAreClassified(t *testing.T) {
	status := atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(int(status.Load()))
		_, _ = w.Write([]byte(`{"error":{"message":"nope","type":"x"}}`))
	}))
	defer srv.Close()
	a := NewAzureOpenAI("key", "m", srv.URL+"/")

	for code, wantRetry := range map[int32]bool{429: true, 503: true, 400: false, 401: false} {
		status.Store(code)
		_, err := a.CompleteJSON(context.Background(), JSONRequest{System: "s", User: "u"})
		var he *HTTPError
		if !errors.As(err, &he) || he.StatusCode != int(code) {
			t.Fatalf("status %d: got %v", code, err)
		}
		if IsRetryable(err) != wantRetry {
			t.Errorf("status %d: retryable = %v, want %v", code, IsRetryable(err), wantRetry)
		}
	}
}

func TestAzureRefusalAndTruncationAreParseErrors(t *testing.T) {
	for name, body := range map[string]map[string]any{
		"refusal":   chatBody("", "stop", "I can't help with that"),
		"truncated": chatBody(`{"a":`, "length", ""),
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body)
		}))
		a := NewAzureOpenAI("key", "m", srv.URL+"/")
		_, err := a.CompleteJSON(context.Background(), JSONRequest{System: "s", User: "u"})
		srv.Close()
		var pe *ParseError
		if !errors.As(err, &pe) || IsRetryable(err) {
			t.Errorf("%s: want non-retryable ParseError, got %v", name, err)
		}
	}
}

func TestAzureRequiresModel(t *testing.T) {
	if _, err := NewAzureOpenAI("k", "", "http://x/").CompleteJSON(context.Background(), JSONRequest{System: "s", User: "u"}); err == nil {
		t.Fatal("expected error when no model is configured")
	}
}

func TestRetryRetriesTransientThenSucceeds(t *testing.T) {
	var n int
	m := NewMock(func(JSONRequest) (string, error) {
		n++
		if n < 3 {
			return "", &HTTPError{StatusCode: 503}
		}
		return "{}", nil
	})
	r := WithRetry(m, 2, 0).(*retrying)
	r.base = time.Millisecond
	if _, err := r.CompleteJSON(context.Background(), JSONRequest{}); err != nil || n != 3 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestRetryStopsOnPermanentErrorAndExhaustion(t *testing.T) {
	var n int
	m := NewMock(func(JSONRequest) (string, error) { n++; return "", &HTTPError{StatusCode: 400} })
	r := WithRetry(m, 3, 0).(*retrying)
	r.base = time.Millisecond
	if _, err := r.CompleteJSON(context.Background(), JSONRequest{}); err == nil || n != 1 {
		t.Fatalf("permanent: n=%d err=%v", n, err)
	}

	n = 0
	m.ResponseFunc = func(JSONRequest) (string, error) { n++; return "", &HTTPError{StatusCode: 500} }
	if _, err := r.CompleteJSON(context.Background(), JSONRequest{}); err == nil || n != 4 {
		t.Fatalf("exhaustion: n=%d err=%v", n, err)
	}
	var he *HTTPError
	if _, err := r.CompleteJSON(context.Background(), JSONRequest{}); !errors.As(err, &he) {
		t.Fatalf("underlying error must stay reachable: %v", err)
	}
}

func TestRetryHonoursContextCancel(t *testing.T) {
	m := NewMock(func(JSONRequest) (string, error) { return "", &HTTPError{StatusCode: 500} })
	r := WithRetry(m, 5, 0).(*retrying)
	r.base = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	start := time.Now()
	if _, err := r.CompleteJSON(ctx, JSONRequest{}); err == nil || time.Since(start) > time.Second {
		t.Fatalf("expected prompt cancellation, got %v after %v", err, time.Since(start))
	}
}

func TestMockRecordsCallsAndUnscripted(t *testing.T) {
	m := NewMock(nil)
	if _, err := m.CompleteJSON(context.Background(), JSONRequest{Kind: CallKindClaimLayer}); !errors.Is(err, ErrMockUnscripted) {
		t.Fatalf("got %v", err)
	}
	m.ResponseFunc = func(req JSONRequest) (string, error) { return string(req.Kind), nil }
	resp, _ := m.CompleteJSON(context.Background(), JSONRequest{Kind: CallKindGraphProjection})
	if resp.Text != "graph_projection" || len(m.Calls()) != 2 {
		t.Errorf("resp=%+v calls=%d", resp, len(m.Calls()))
	}
}

func TestFactory(t *testing.T) {
	if c, err := New(config.LLMConfig{Provider: "mock"}); err != nil || c.Name() != "mock" {
		t.Errorf("mock: %v %v", c, err)
	}
	if c, err := New(config.LLMConfig{Provider: "azure_openai", Model: "m", APIKey: "k", BaseURL: "https://x/openai/v1/", MaxRetries: 1}); err != nil || c.Name() != "azure_openai" {
		t.Errorf("azure: %v %v", c, err)
	}
	for _, p := range []string{"openai", "anthropic", "bedrock", "gemini"} {
		if _, err := New(config.LLMConfig{Provider: p}); err == nil || !strings.Contains(err.Error(), "not implemented") {
			t.Errorf("%s: %v", p, err)
		}
	}
	if _, err := New(config.LLMConfig{Provider: "bogus"}); err == nil {
		t.Error("expected unknown provider error")
	}
}
