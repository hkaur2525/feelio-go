package live

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/hkaur2525/feelio/internal/api"
	"github.com/hkaur2525/feelio/internal/profile"
	"github.com/hkaur2525/feelio/internal/store"
)

func clientTurns(texts ...string) []api.TranscriptTurn {
	var out []api.TranscriptTurn
	for i, t := range texts {
		role := RoleCompanion
		if i%2 == 1 {
			role = RoleMember
		}
		out = append(out, api.TranscriptTurn{Role: role, Text: t, TS: time.Now()})
	}
	return out
}

// A browser-run call: checkpoints, then a final transcript, goes through the
// same finalise + summary pipeline, and a repeat finish is harmless.
func TestRealtimeCallCheckpointFinishAndSummary(t *testing.T) {
	h := newHarness(t, nil)
	h.mgr.Client = nil // WebRTC modes have no server-side model client
	ctx := context.Background()
	call := h.newCall()

	if err := h.mgr.CheckpointClientCall(ctx, h.user.ID, call.ID, clientTurns("Hi Mia!", "Hello")); err != nil {
		t.Fatal(err)
	}
	if got := transcriptOf(t, h.call(call.ID)); len(got) != 2 || got[1].Text != "Hello" {
		t.Fatalf("checkpoint stored %+v", got)
	}

	res, err := h.mgr.FinishClientCall(ctx, h.user.ID, call.ID, clientTurns("Hi Mia!", "I had a rough day", "I'm sorry to hear that."))
	if err != nil || res.Status != "completed" || res.SummaryStatus != "pending" {
		t.Fatalf("finish = %+v err=%v", res, err)
	}
	got := h.waitSummary(call.ID, "ready")
	if got.Status != "completed" || got.EndedAt == nil || got.DurationSeconds == nil || len(transcriptOf(t, got)) != 3 {
		t.Fatalf("call row = %+v", got)
	}
	if in := h.sum.input(); in.MemberName != "Mia" || in.Age != 9 || in.Country != "US" || len(in.Transcript) != 3 {
		t.Fatalf("summariser input = %+v", in)
	}

	// Idempotent: a retry (or a late unload request) returns the stored state and changes nothing.
	again, err := h.mgr.FinishClientCall(ctx, h.user.ID, call.ID, clientTurns("something else"))
	if err != nil || again.Status != "completed" || again.SummaryStatus != "ready" {
		t.Fatalf("second finish = %+v err=%v", again, err)
	}
	if len(transcriptOf(t, h.call(call.ID))) != 3 {
		t.Fatal("second finish overwrote the transcript")
	}
	// A checkpoint after the end is refused.
	if err := h.mgr.CheckpointClientCall(ctx, h.user.ID, call.ID, clientTurns("late")); !errors.Is(err, api.ErrCallFinished) {
		t.Fatalf("late checkpoint err = %v", err)
	}
}

func TestRealtimeCallIsOwnerScopedAndEmptyIsAbandoned(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	call := h.newCall()

	stranger := uuid.New()
	if _, err := h.mgr.FinishClientCall(ctx, stranger, call.ID, nil); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("stranger finish err = %v", err)
	}
	if err := h.mgr.CheckpointClientCall(ctx, stranger, call.ID, nil); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("stranger checkpoint err = %v", err)
	}
	if h.call(call.ID).Status != "in_progress" {
		t.Fatal("a stranger changed the call")
	}

	res, err := h.mgr.FinishClientCall(ctx, h.user.ID, call.ID, nil)
	if err != nil || res.Status != "abandoned" || res.SummaryStatus != "skipped" {
		t.Fatalf("empty finish = %+v err=%v", res, err)
	}
}

// If the final request carries no transcript (a dropped connection), the last
// checkpoint is kept rather than thrown away.
func TestRealtimeFinishKeepsLastCheckpointWhenFinalIsEmpty(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	call := h.newCall()
	if err := h.mgr.CheckpointClientCall(ctx, h.user.ID, call.ID, clientTurns("Hi!", "I miss my friends")); err != nil {
		t.Fatal(err)
	}
	if res, err := h.mgr.FinishClientCall(ctx, h.user.ID, call.ID, nil); err != nil || res.Status != "completed" {
		t.Fatalf("finish = %+v err=%v", res, err)
	}
	if got := transcriptOf(t, h.waitSummary(call.ID, "ready")); len(got) != 2 {
		t.Fatalf("transcript = %+v", got)
	}
}

// A browser that vanishes mid-call is finished by the sweeper from its last checkpoint.
func TestRealtimeAbandonedBrowserIsFinalisedBySweeper(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	call := h.newCall()
	if err := h.mgr.CheckpointClientCall(ctx, h.user.ID, call.ID, clientTurns("Hi!", "I miss my friends")); err != nil {
		t.Fatal(err)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE calls SET updated_at = now() - interval '10 minutes' WHERE id = $1`, call.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := h.mgr.FinalizeStale(ctx); err != nil || n != 1 {
		t.Fatalf("finalised %d err %v", n, err)
	}
	if g := h.waitSummary(call.ID, "ready"); g.Status != "completed" || len(transcriptOf(t, g)) != 2 {
		t.Fatalf("call = %s/%s", g.Status, g.SummaryStatus)
	}
}

func TestPrepareRealtimeBuildsPromptAndCues(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	prep := RealtimePreparer{Loader: DBLoader{Store: h.q}, Profile: profile.MustLoad()}
	call := h.newCall()

	fresh, err := prep.PrepareRealtime(ctx, h.user.ID, call.ID, h.member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fresh.Instructions, "Mia") || !strings.Contains(fresh.Instructions, "SAFETY RULES") ||
		strings.Contains(fresh.Instructions, "CONTINUING") ||
		!strings.Contains(fresh.OpeningCue, "Greet Mia") {
		t.Fatalf("fresh prep = %+v", fresh)
	}
	// Re-engagement cues match the Gemini session's wording and timing.
	if len(fresh.QuietCues) != DefaultMaxQuietCues || fresh.QuietAfter != DefaultQuietAfter {
		t.Fatalf("quiet cues = %d, after = %v", len(fresh.QuietCues), fresh.QuietAfter)
	}
	for n, c := range fresh.QuietCues {
		if c != QuietCue("Mia", n) {
			t.Errorf("quiet cue %d = %q", n, c)
		}
	}
	if fresh.UnansweredCue != UnansweredCue("Mia") {
		t.Errorf("unanswered cue = %q", fresh.UnansweredCue)
	}

	// Resuming a call with history puts the transcript in the prompt and swaps the cue.
	if err := h.mgr.CheckpointClientCall(ctx, h.user.ID, call.ID, clientTurns("Hi Mia!", "I like Lego")); err != nil {
		t.Fatal(err)
	}
	resumed, err := prep.PrepareRealtime(ctx, h.user.ID, call.ID, h.member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resumed.Instructions, "CONTINUING") || !strings.Contains(resumed.Instructions, "I like Lego") ||
		!strings.Contains(resumed.OpeningCue, "connection dropped") {
		t.Fatalf("resumed prep = %+v", resumed)
	}

	// Wrong owner / member, and ended calls, map to the API's sentinel errors.
	if _, err := prep.PrepareRealtime(ctx, uuid.New(), call.ID, h.member.ID); err == nil {
		t.Fatal("unknown owner must fail")
	}
	if _, err := prep.PrepareRealtime(ctx, h.user.ID, call.ID, uuid.New()); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("wrong member err = %v", err)
	}
	if _, err := h.q.FinishCall(ctx, store.FinishCallParams{ID: call.ID, Status: "completed", SummaryStatus: "pending", Transcript: []byte("[]")}); err != nil {
		t.Fatal(err)
	}
	if _, err := prep.PrepareRealtime(ctx, h.user.ID, call.ID, h.member.ID); !errors.Is(err, api.ErrCallFinished) {
		t.Fatalf("ended call err = %v", err)
	}
}
