package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/profile"
	"github.com/hkaur2525/feelio/internal/realtime"
	"github.com/hkaur2525/feelio/internal/store"
	"github.com/hkaur2525/feelio/internal/testdb"
)

type fakeMinter struct {
	err  error
	spec realtime.SessionSpec
}

func (f *fakeMinter) Mint(_ context.Context, s realtime.SessionSpec) (realtime.Secret, error) {
	f.spec = s
	if f.err != nil {
		return realtime.Secret{}, f.err
	}
	return realtime.Secret{Token: "ek_test", WebRTCURL: "https://rt.example/calls", Model: "gpt-realtime-2.1"}, nil
}
func (f *fakeMinter) Provider() string   { return "openai" }
func (f *fakeMinter) ModelLabel() string { return "openai/gpt-realtime-2.1" }

type fakePrep struct{ err error }

func (f fakePrep) PrepareRealtime(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (RealtimePrep, error) {
	return RealtimePrep{
		Instructions: "PROMPT WITH CHILD PROFILE", OpeningCue: "[say hi]",
		QuietCues: []string{"[q0]", "[q1]"}, UnansweredCue: "[reply]", QuietAfter: 12 * time.Second,
	}, f.err
}

type fakeRTRuntime struct {
	checkpoint []TranscriptTurn
	finish     []TranscriptTurn
	err        error
}

func (f *fakeRTRuntime) CheckpointClientCall(_ context.Context, _, _ uuid.UUID, t []TranscriptTurn) error {
	f.checkpoint = t
	return f.err
}
func (f *fakeRTRuntime) FinishClientCall(_ context.Context, _, _ uuid.UUID, t []TranscriptTurn) (RealtimeFinishResult, error) {
	f.finish = t
	return RealtimeFinishResult{Status: "completed", SummaryStatus: "pending"}, f.err
}

func newRealtimeServer(t *testing.T) (http.Handler, *fakeMinter, *fakeRTRuntime, *store.Queries) {
	t.Helper()
	q := store.New(testdb.New(t))
	min, run := &fakeMinter{}, &fakeRTRuntime{}
	a := New(q, auth.NewTokens(testSecret), slog.New(slog.NewTextHandler(io.Discard, nil)), false).
		WithFamily(q, profile.MustLoad()).WithCalls(q, &fakeRuntime{}, "models/test-live").
		WithRealtime(RealtimeService{Minter: min, Prep: fakePrep{}, Runtime: run, SecretTTL: time.Minute, MaxCall: 20 * time.Minute})
	return a.Routes(nil), min, run, q
}

func TestRealtimeStartIssuesTokenAndRecordsProvider(t *testing.T) {
	h, min, _, q := newRealtimeServer(t)
	owner := signUp(t, h, "rt1@example.com")
	member := createMember(t, h, owner.Token, "Mia")
	body := map[string]string{"member_id": member.ID}

	if rec := do(t, h, "POST", "/calls/realtime", owner.Token, body); rec.Code != http.StatusForbidden {
		t.Fatalf("without consent: %d %s", rec.Code, rec.Body.String())
	}
	do(t, h, "POST", "/me/consent", owner.Token, nil)

	rec := do(t, h, "POST", "/calls/realtime", owner.Token, body)
	if rec.Code != http.StatusCreated || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("start: %d %s cache=%q", rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
	var out struct {
		CallID         string   `json:"call_id"`
		Provider       string   `json:"provider"`
		Token          string   `json:"token"`
		ExpiresIn      int      `json:"expires_in"`
		WebRTCURL      string   `json:"webrtc_url"`
		OpeningCue     string   `json:"opening_cue"`
		MaxCallSeconds int      `json:"max_call_seconds"`
		QuietCues      []string `json:"quiet_cues"`
		UnansweredCue  string   `json:"unanswered_cue"`
		QuietAfter     int      `json:"quiet_after_seconds"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Token != "ek_test" || out.Provider != "openai" || out.WebRTCURL != "https://rt.example/calls" ||
		out.OpeningCue != "[say hi]" || out.ExpiresIn != 60 || out.MaxCallSeconds != 1200 {
		t.Fatalf("response = %+v", out)
	}
	if len(out.QuietCues) != 2 || out.QuietCues[1] != "[q1]" || out.UnansweredCue != "[reply]" || out.QuietAfter != 12 {
		t.Fatalf("quiet cues in response = %+v", out)
	}
	if strings.Contains(rec.Body.String(), "PROMPT WITH CHILD PROFILE") {
		t.Fatal("the system prompt must stay on the server")
	}
	if min.spec.Instructions != "PROMPT WITH CHILD PROFILE" {
		t.Fatalf("minter got %q", min.spec.Instructions)
	}
	c, err := q.GetCallByID(t.Context(), uuid.MustParse(out.CallID))
	if err != nil || c.Status != "in_progress" || c.Model != "openai/gpt-realtime-2.1" {
		t.Fatalf("call row = %+v err=%v", c, err)
	}

	// Resume reuses the row; another user cannot touch it.
	rec = do(t, h, "POST", "/calls/realtime", owner.Token, map[string]string{"member_id": member.ID, "call_id": out.CallID})
	var again struct {
		CallID  string `json:"call_id"`
		Resumed bool   `json:"resumed"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &again)
	if rec.Code != 201 || again.CallID != out.CallID || !again.Resumed {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body.String())
	}
	other := signUp(t, h, "rt1o@example.com")
	do(t, h, "POST", "/me/consent", other.Token, nil)
	if rec := do(t, h, "POST", "/calls/realtime", other.Token, map[string]string{"member_id": member.ID}); rec.Code != 404 {
		t.Errorf("another user's member: %d", rec.Code)
	}
}

func TestRealtimeStartProviderFailureLeaksNothing(t *testing.T) {
	h, min, _, _ := newRealtimeServer(t)
	owner := signUp(t, h, "rt2@example.com")
	do(t, h, "POST", "/me/consent", owner.Token, nil)
	member := createMember(t, h, owner.Token, "Mia")
	min.err = &realtime.UpstreamError{Status: 401, Message: "bad key sk-secret"}

	rec := do(t, h, "POST", "/calls/realtime", owner.Token, map[string]string{"member_id": member.ID})
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "sk-secret") {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
}

func TestRealtimeStartReportsEndedCall(t *testing.T) {
	h, _, _, q := newRealtimeServer(t)
	owner := signUp(t, h, "rt3@example.com")
	do(t, h, "POST", "/me/consent", owner.Token, nil)
	member := createMember(t, h, owner.Token, "Mia")
	var first struct {
		CallID string `json:"call_id"`
	}
	_ = json.Unmarshal(do(t, h, "POST", "/calls/realtime", owner.Token, map[string]string{"member_id": member.ID}).Body.Bytes(), &first)
	if _, err := q.FinishCall(t.Context(), store.FinishCallParams{ID: uuid.MustParse(first.CallID), Status: "completed", SummaryStatus: "pending", Transcript: json.RawMessage("[]")}); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, h, "POST", "/calls/realtime", owner.Token, map[string]string{"member_id": member.ID, "call_id": first.CallID}); rec.Code != http.StatusConflict {
		t.Fatalf("ended call: %d", rec.Code)
	}
}

func TestRealtimeModeRoutes(t *testing.T) {
	// Realtime mode has no ticket start; Gemini mode has no realtime start.
	h, _, _, _ := newRealtimeServer(t)
	owner := signUp(t, h, "rt4@example.com")
	if rec := do(t, h, "POST", "/calls/", owner.Token, map[string]string{"member_id": uuid.NewString()}); rec.Code == http.StatusCreated {
		t.Errorf("gemini start must not exist in realtime mode: %d", rec.Code)
	}
	var f FeaturesDTO
	rec := do(t, h, "GET", "/features", owner.Token, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &f)
	if f.LiveProvider != "openai" {
		t.Errorf("features = %s", rec.Body.String())
	}
	// A separate (Gemini-mode) server: no realtime start. Created last because
	// each test database setup resets the shared test database.
	g, _, _, _ := newCallsServer(t)
	u := signUp(t, g, "rt4g@example.com")
	if rec := do(t, g, "POST", "/calls/realtime", u.Token, map[string]string{"member_id": uuid.NewString()}); rec.Code == http.StatusCreated {
		t.Errorf("realtime start must not exist in gemini mode: %d", rec.Code)
	}
}

func TestRealtimeTranscriptValidationAndMapping(t *testing.T) {
	h, _, run, _ := newRealtimeServer(t)
	owner := signUp(t, h, "rt5@example.com")
	id := uuid.NewString()
	future := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)

	// Sanitising: blank turns dropped, text trimmed, future timestamps clamped.
	rec := do(t, h, "PUT", "/calls/"+id+"/transcript", owner.Token, map[string]any{"turns": []map[string]string{
		{"role": "member", "text": "  hello  ", "ts": future},
		{"role": "companion", "text": "   "},
		{"role": "companion", "text": "hi there"},
	}})
	if rec.Code != http.StatusNoContent || len(run.checkpoint) != 2 || run.checkpoint[0].Text != "hello" {
		t.Fatalf("checkpoint: %d %s %+v", rec.Code, rec.Body.String(), run.checkpoint)
	}
	if run.checkpoint[0].TS.After(time.Now().Add(time.Minute)) {
		t.Errorf("future timestamp not clamped: %v", run.checkpoint[0].TS)
	}

	bad := map[string]any{
		"bad role":   map[string]any{"turns": []map[string]string{{"role": "system", "text": "x"}}},
		"unknown":    map[string]any{"turns": []any{}, "extra": 1},
		"too many":   map[string]any{"turns": make([]map[string]string, maxTranscriptTurns+1)},
		"not object": []int{1},
	}
	wantCode := map[string]int{"bad role": 422, "unknown": 400, "too many": 413, "not object": 400}
	for name, b := range bad {
		if rec := do(t, h, "POST", "/calls/"+id+"/finish", owner.Token, b); rec.Code != wantCode[name] {
			t.Errorf("%s: got %d %s", name, rec.Code, rec.Body.String())
		}
	}

	rec = do(t, h, "POST", "/calls/"+id+"/finish", owner.Token, map[string]any{"turns": []map[string]string{{"role": "member", "text": "bye"}}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"summary_status":"pending"`) {
		t.Fatalf("finish: %d %s", rec.Code, rec.Body.String())
	}

	run.err = ErrNotFound
	if rec := do(t, h, "POST", "/calls/"+id+"/finish", owner.Token, map[string]any{"turns": []any{}}); rec.Code != 404 {
		t.Errorf("not found: %d", rec.Code)
	}
	run.err = ErrCallFinished
	if rec := do(t, h, "PUT", "/calls/"+id+"/transcript", owner.Token, map[string]any{"turns": []any{}}); rec.Code != http.StatusConflict {
		t.Errorf("finished checkpoint: %d", rec.Code)
	}
	run.err = errors.New("boom")
	if rec := do(t, h, "POST", "/calls/"+id+"/finish", owner.Token, map[string]any{"turns": []any{}}); rec.Code != 500 || strings.Contains(rec.Body.String(), "boom") {
		t.Errorf("internal error: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, "POST", "/calls/not-a-uuid/finish", owner.Token, map[string]any{"turns": []any{}}); rec.Code != 404 {
		t.Errorf("bad id: %d", rec.Code)
	}
	if rec := do(t, h, "POST", "/calls/"+id+"/finish", "", map[string]any{"turns": []any{}}); rec.Code != 401 {
		t.Errorf("unauthenticated: %d", rec.Code)
	}
}
