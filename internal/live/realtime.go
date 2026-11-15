package live

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hkaur2525/feelio/internal/api"
	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/profile"
	"github.com/hkaur2525/feelio/internal/store"
)

// Support for browser-run (WebRTC) providers. The media never touches this
// server: the browser reports the transcript, and the same finalise, summary and
// knowledge-graph pipeline as the Gemini path runs on it.

// RealtimePreparer builds the companion's prompt for a browser WebRTC call.
type RealtimePreparer struct {
	Loader  DBLoader
	Profile *profile.Config
}

// PrepareRealtime loads the call's context (profile, memory, stored transcript
// when resuming) and renders the system instruction and the opening cue.
func (p RealtimePreparer) PrepareRealtime(ctx context.Context, ownerID, callID, memberID uuid.UUID) (api.RealtimePrep, error) {
	u, err := p.Loader.Store.GetUserByID(ctx, ownerID)
	if err != nil {
		return api.RealtimePrep{}, err
	}
	info, err := p.Loader.Load(ctx, auth.Ticket{UserID: ownerID, CallID: callID, MemberID: memberID, TokenVersion: u.TokenVersion})
	switch {
	case errors.Is(err, ErrCallNotFound), errors.Is(err, ErrUnauthorized):
		return api.RealtimePrep{}, api.ErrNotFound
	case errors.Is(err, ErrCallEnded):
		return api.RealtimePrep{}, api.ErrCallFinished
	case err != nil:
		return api.RealtimePrep{}, err
	}

	var prior []Turn
	if err := loadTurns(info.Transcript, &prior); err != nil {
		return api.RealtimePrep{}, err
	}
	instructions := BuildSystemInstruction(p.Profile, PromptInput{
		Name: info.MemberName, Age: info.MemberAge, Country: info.Country,
		Profile: info.Profile, Interests: info.Interests, Psychological: info.Psychological, Needs: info.Needs,
		Memory: info.Memory, Prior: prior,
	})
	cue := OpeningCue(info.MemberName)
	if len(prior) > 0 {
		cue = ResumeCue(info.MemberName)
	}
	// The same re-engagement wording and timing as the Gemini session (quiet.go).
	quiet := make([]string, DefaultMaxQuietCues)
	for n := range quiet {
		quiet[n] = QuietCue(info.MemberName, n)
	}
	return api.RealtimePrep{
		Instructions: instructions, OpeningCue: cue,
		QuietCues: quiet, UnansweredCue: UnansweredCue(info.MemberName), QuietAfter: DefaultQuietAfter,
	}, nil
}

func toTurns(in []api.TranscriptTurn) []Turn {
	out := make([]Turn, 0, len(in))
	for _, t := range in {
		out = append(out, Turn{Role: t.Role, Text: t.Text, TS: t.TS})
	}
	return out
}

// CheckpointClientCall stores the transcript a browser reported mid-call. It is
// owner-scoped and refuses finished calls so a late checkpoint cannot undo a finish.
func (m *Manager) CheckpointClientCall(ctx context.Context, ownerID, callID uuid.UUID, turns []api.TranscriptTurn) error {
	call, err := m.Store.GetCall(ctx, store.GetCallParams{ID: callID, OwnerID: ownerID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return api.ErrNotFound
		}
		return err
	}
	if call.Status != "in_progress" {
		return api.ErrCallFinished
	}
	raw, err := json.Marshal(toTurns(turns))
	if err != nil {
		return err
	}
	return m.Store.CheckpointCall(ctx, store.CheckpointCallParams{ID: callID, Transcript: raw})
}

// FinishClientCall ends a browser-run call with its final transcript: it stores
// it, marks the call completed (or abandoned when nothing was said), queues the
// knowledge-graph job and starts the summary. Calling it again for a finished
// call is harmless and returns the stored state.
func (m *Manager) FinishClientCall(ctx context.Context, ownerID, callID uuid.UUID, turns []api.TranscriptTurn) (api.RealtimeFinishResult, error) {
	call, err := m.Store.GetCall(ctx, store.GetCallParams{ID: callID, OwnerID: ownerID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return api.RealtimeFinishResult{}, api.ErrNotFound
		}
		return api.RealtimeFinishResult{}, err
	}
	if call.Status != "in_progress" {
		return api.RealtimeFinishResult{Status: call.Status, SummaryStatus: call.SummaryStatus}, nil
	}

	// A browser that lost its connection may send an empty final transcript; keep
	// the last checkpoint rather than discarding the conversation.
	finalTurns := toTurns(turns)
	if len(finalTurns) == 0 {
		if err := loadTurns(call.Transcript, &finalTurns); err != nil {
			m.Log.Error("unreadable checkpoint transcript", "call_id", callID.String(), "error", err)
		}
	}

	f := Finish{CallID: callID, StartedAt: call.StartedAt, EndedAt: time.Now(), Turns: finalTurns}
	if f.EndedAt.Before(f.StartedAt) {
		f.EndedAt = f.StartedAt
	}
	if mem, err := m.Store.GetFamilyMember(ctx, store.GetFamilyMemberParams{ID: call.FamilyMemberID, OwnerID: ownerID}); err == nil {
		f.MemberName, f.MemberAge = mem.Name, api.AgeOn(mem.DateOfBirth, time.Now().UTC())
	}
	if u, err := m.Store.GetUserByID(ctx, ownerID); err == nil && u.Country != nil {
		f.Country = *u.Country
	}

	res, err := m.Finalize(ctx, f)
	if err != nil {
		if errors.Is(err, errAlreadyFinished) { // lost a race with the sweeper or a retry
			return api.RealtimeFinishResult{Status: statusCompleted, SummaryStatus: summaryPending}, nil
		}
		return api.RealtimeFinishResult{}, err
	}
	if res.Status == statusCompleted {
		m.StartSummary(f)
	}
	return api.RealtimeFinishResult{Status: res.Status, SummaryStatus: res.SummaryStatus}, nil
}
