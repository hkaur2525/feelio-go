package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hkaur2525/feelio/internal/httpx"
	"github.com/hkaur2525/feelio/internal/realtime"
)

// Errors a RealtimeRuntime or RealtimePreparer returns.
var ErrCallFinished = errors.New("call already finished")

// Limits on a transcript sent by the browser.
const (
	maxTranscriptTurns   = 2000
	maxTurnChars         = 4000
	roleMember           = "member"
	roleCompanion        = "companion"
	realtimeMintTimeout  = 20 * time.Second
	defaultMaxCallSecond = 30 * 60
)

// TranscriptTurn is one spoken turn as reported by the browser.
type TranscriptTurn struct {
	Role string    `json:"role"` // member | companion
	Text string    `json:"text"`
	TS   time.Time `json:"ts"`
}

// RealtimePrep is what the browser session needs besides the token.
type RealtimePrep struct {
	// Instructions is the full system prompt (persona, safety, profile, memory).
	Instructions string
	// OpeningCue makes the companion speak first (a greeting, or a short
	// "I'm back" when resuming a call that has history).
	OpeningCue string
	// QuietCues re-engage a quiet speaker, in order: the n-th silence cue uses
	// QuietCues[n]. Their count caps cues per silence. Empty disables them.
	QuietCues []string
	// UnansweredCue is sent when the speaker spoke but the companion didn't reply.
	UnansweredCue string
	// QuietAfter is how long the call may stay silent before a cue is sent.
	QuietAfter time.Duration
}

// RealtimeFinishResult is the stored outcome of a finished call.
type RealtimeFinishResult struct {
	Status        string `json:"status"`
	SummaryStatus string `json:"summary_status"`
}

// RealtimeMinter creates ephemeral tokens (satisfied by realtime.Minter).
type RealtimeMinter interface {
	Mint(ctx context.Context, spec realtime.SessionSpec) (realtime.Secret, error)
	Provider() string
	ModelLabel() string
}

// RealtimePreparer builds the per-call prompt (satisfied by *live.RealtimePreparer).
type RealtimePreparer interface {
	PrepareRealtime(ctx context.Context, ownerID, callID, memberID uuid.UUID) (RealtimePrep, error)
}

// RealtimeRuntime stores browser-reported transcripts and runs post-call work
// (satisfied by *live.Manager).
type RealtimeRuntime interface {
	CheckpointClientCall(ctx context.Context, ownerID, callID uuid.UUID, turns []TranscriptTurn) error
	FinishClientCall(ctx context.Context, ownerID, callID uuid.UUID, turns []TranscriptTurn) (RealtimeFinishResult, error)
}

// RealtimeService groups the dependencies of the WebRTC providers.
type RealtimeService struct {
	Minter  RealtimeMinter
	Prep    RealtimePreparer
	Runtime RealtimeRuntime
	// SecretTTL is reported as expires_in when the provider gives no expiry.
	SecretTTL time.Duration
	// MaxCall is the hard cap the browser enforces on one call.
	MaxCall time.Duration
}

// WithRealtime switches calls to a browser WebRTC provider. It must be called
// after WithCalls: it replaces the Gemini ticket start with /calls/realtime and
// reports the provider through GET /features.
func (a *API) WithRealtime(s RealtimeService) *API {
	a.Realtime = &s
	a.LiveProvider = s.Minter.Provider()
	a.LiveModel = s.Minter.ModelLabel()
	return a
}

// startRealtimeCall creates (or resumes) a call and returns an ephemeral token plus
// the WebRTC URL, so the browser can connect straight to the provider.
func (a *API) startRealtimeCall(w http.ResponseWriter, r *http.Request) {
	rt := a.Realtime
	sc, ok := a.beginCall(w, r)
	if !ok {
		return
	}
	prep, err := rt.Prep.PrepareRealtime(r.Context(), sc.User.ID, sc.CallID, sc.MemberID)
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
		return
	case errors.Is(err, ErrCallFinished):
		httpx.Error(w, http.StatusConflict, "call_ended", "That call has already ended.")
		return
	case err != nil:
		a.internalError(w, r, "prepare realtime call", err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), realtimeMintTimeout)
	defer cancel()
	secret, err := rt.Minter.Mint(ctx, realtime.SessionSpec{Instructions: prep.Instructions})
	if err != nil {
		// The error text never contains the key, the token or the prompt.
		a.Log.Error("mint realtime token", "provider", rt.Minter.Provider(), "call_id", sc.CallID.String(),
			"error", err, "request_id", httpx.RequestID(r.Context()))
		httpx.Error(w, http.StatusBadGateway, "provider_unavailable", "We couldn't start the call right now. Please try again.")
		return
	}

	expires := int(rt.SecretTTL.Seconds())
	if !secret.ExpiresAt.IsZero() {
		expires = max(1, int(time.Until(secret.ExpiresAt).Seconds()))
	}
	maxCall := int(rt.MaxCall.Seconds())
	if maxCall <= 0 {
		maxCall = defaultMaxCallSecond
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusCreated, map[string]any{
		"call_id":     sc.CallID.String(),
		"provider":    rt.Minter.Provider(),
		"token":       secret.Token,
		"expires_in":  expires,
		"webrtc_url":  secret.WebRTCURL,
		"model":       secret.Model,
		"opening_cue": prep.OpeningCue,
		// Re-engagement cues, run by the browser (the provider only speaks when asked).
		"quiet_cues":          nonNil(prep.QuietCues),
		"unanswered_cue":      prep.UnansweredCue,
		"quiet_after_seconds": int(prep.QuietAfter.Seconds()),
		"max_call_seconds":    maxCall,
		"resumed":             sc.Resumed,
	})
}

// nonNil keeps an empty list as [] in JSON rather than null.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

type transcriptBody struct {
	Turns []TranscriptTurn `json:"turns"`
}

// readTranscript decodes and sanitises a browser transcript. The browser is
// untrusted: roles are checked, text is trimmed and capped, timestamps are
// clamped, and empty turns are dropped.
func readTranscript(w http.ResponseWriter, r *http.Request) ([]TranscriptTurn, bool) {
	var in transcriptBody
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "Invalid request body.")
		return nil, false
	}
	if len(in.Turns) > maxTranscriptTurns {
		httpx.Error(w, http.StatusRequestEntityTooLarge, "too_large", "That conversation is too long to save.")
		return nil, false
	}
	now := time.Now().UTC()
	out := make([]TranscriptTurn, 0, len(in.Turns))
	for _, t := range in.Turns {
		if t.Role != roleMember && t.Role != roleCompanion {
			httpx.FieldError(w, map[string]string{"turns": "Each turn needs a role of member or companion."})
			return nil, false
		}
		text := strings.TrimSpace(strings.ToValidUTF8(t.Text, ""))
		if text == "" {
			continue
		}
		if utf8.RuneCountInString(text) > maxTurnChars {
			text = string([]rune(text)[:maxTurnChars])
		}
		if t.TS.IsZero() || t.TS.After(now) {
			t.TS = now
		}
		out = append(out, TranscriptTurn{Role: t.Role, Text: text, TS: t.TS.UTC()})
	}
	return out, true
}

func (a *API) realtimeCallID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
		return uuid.Nil, false
	}
	return id, true
}

// checkpointRealtimeCall stores the transcript so far. It lets the stale-call
// sweeper finish the call from this point if the browser disappears.
func (a *API) checkpointRealtimeCall(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	id, ok := a.realtimeCallID(w, r)
	if !ok {
		return
	}
	turns, ok := readTranscript(w, r)
	if !ok {
		return
	}
	err := a.Realtime.Runtime.CheckpointClientCall(r.Context(), u.ID, id, turns)
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
	case errors.Is(err, ErrCallFinished):
		httpx.Error(w, http.StatusConflict, "call_ended", "That call has already ended.")
	case err != nil:
		a.internalError(w, r, "checkpoint realtime call", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// finishRealtimeCall ends the call with the browser's final transcript, then the
// server summarises it and queues knowledge-graph extraction. It is idempotent.
func (a *API) finishRealtimeCall(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	id, ok := a.realtimeCallID(w, r)
	if !ok {
		return
	}
	turns, ok := readTranscript(w, r)
	if !ok {
		return
	}
	res, err := a.Realtime.Runtime.FinishClientCall(r.Context(), u.ID, id, turns)
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, pgx.ErrNoRows):
		httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
	case err != nil:
		a.internalError(w, r, "finish realtime call", err)
	default:
		httpx.JSON(w, http.StatusOK, res)
	}
}
