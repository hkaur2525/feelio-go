package live

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hkaur2525/feelio/internal/api"
	"github.com/hkaur2525/feelio/internal/store"
)

var errAlreadyFinished = errors.New("call already finished")

const (
	statusCompleted = "completed"
	statusAbandoned = "abandoned"

	summaryPending = "pending"
	summaryReady   = "ready"
	summaryFailed  = "failed"
	summarySkipped = "skipped"
)

// Finish describes a call that has ended.
type Finish struct {
	CallID     uuid.UUID
	StartedAt  time.Time
	EndedAt    time.Time
	Turns      []Turn
	MemberName string
	MemberAge  int
	Country    string
}

// FinalizeResult is the outcome stored for a finished call.
type FinalizeResult struct {
	Status        string // completed | abandoned
	SummaryStatus string // ready | failed | skipped
	Summary       json.RawMessage
}

func checkpointParams(info CallInfo, transcript json.RawMessage, handle *string) store.CheckpointCallParams {
	return store.CheckpointCallParams{ID: info.CallID, Transcript: transcript, ResumeHandle: handle}
}

// Finalize marks the call finished and stores the transcript. It does not wait
// for the summary: call StartSummary for that, so ending a call is instant even if
// the model is slow or down. A call with no spoken content is stored as
// "abandoned" with no summary.
func (m *Manager) Finalize(parent context.Context, f Finish) (FinalizeResult, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 15*time.Second)
	defer cancel()

	status, summaryStatus := statusCompleted, summaryPending
	if len(f.Turns) == 0 {
		status, summaryStatus = statusAbandoned, summarySkipped
	}
	transcript, err := json.Marshal(f.Turns)
	if err != nil {
		return FinalizeResult{}, err
	}
	if f.Turns == nil {
		transcript = json.RawMessage("[]")
	}
	dur := int32(max(0, f.EndedAt.Sub(f.StartedAt).Round(time.Second).Seconds()))
	ended := f.EndedAt

	if _, err := m.Store.FinishCall(ctx, store.FinishCallParams{
		ID: f.CallID, Status: status, EndedAt: &ended, DurationSeconds: &dur,
		Transcript: transcript, SummaryStatus: summaryStatus,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return FinalizeResult{}, errAlreadyFinished
		}
		return FinalizeResult{}, err
	}
	// Queue knowledge-graph extraction. It is independent of the summary (which
	// stays on its own path) and best effort: the call is already safely stored.
	if m.KG != nil && status == statusCompleted {
		if _, err := m.KG.EnqueueExtractCall(ctx, f.CallID); err != nil {
			m.Log.Error("queue memory extraction", "call_id", f.CallID.String(), "error", err)
		}
	}
	return FinalizeResult{Status: status, SummaryStatus: summaryStatus}, nil
}

// StartSummary summarises a finished call in the background: the call stays
// "pending" until the summary is stored ("ready") or every model failed
// ("failed", and the parent can press Try again). It needs CPU while no request
// is open, so Cloud Run must run with CPU always allocated (the deploy step in
// deploy/cloudbuild.yaml sets this with --no-cpu-throttling).
func (m *Manager) StartSummary(f Finish) {
	in := SummaryInput{
		MemberName: f.MemberName, Age: f.MemberAge, Country: f.Country, Transcript: f.Turns,
		DurationSeconds: int(max(0, f.EndedAt.Sub(f.StartedAt).Seconds())),
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.summarize(f.CallID, in)
	}()
}

// summarize runs one summary (trying each configured model) and records the outcome.
func (m *Manager) summarize(callID uuid.UUID, in SummaryInput) {
	log := m.Log.With("call_id", callID.String())
	ctx, cancel := context.WithTimeout(m.baseCtx, m.Opts.SummaryTimeout)
	defer cancel()

	summary, err := m.Summarizer.Summarize(ctx, in)
	// Record the outcome even if the summary run itself timed out.
	sctx, scancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer scancel()
	if err != nil {
		log.Error("summary failed", "error", err)
		if err := m.Store.SetCallSummary(sctx, store.SetCallSummaryParams{ID: callID, SummaryStatus: summaryFailed}); err != nil {
			log.Error("record summary failure", "error", err)
		}
		return
	}
	if err := m.Store.SetCallSummary(sctx, store.SetCallSummaryParams{ID: callID, Summary: summary, SummaryStatus: summaryReady}); err != nil {
		log.Error("store summary", "error", err)
		return
	}
	log.Info("summary stored")
}

// RetrySummary regenerates the summary of a finished call whose first attempt
// failed (or is still pending). It returns the stored summary, which may already
// exist if another retry won the race.
func (m *Manager) RetrySummary(parent context.Context, ownerID, callID uuid.UUID) (json.RawMessage, error) {
	call, err := m.Store.GetCall(parent, store.GetCallParams{ID: callID, OwnerID: ownerID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, api.ErrNotFound
		}
		return nil, err
	}
	switch {
	case call.Status == "in_progress":
		return nil, api.ErrCallActive
	case call.SummaryStatus == summaryReady && len(call.Summary) > 0:
		return call.Summary, nil
	case call.SummaryStatus == summarySkipped:
		return nil, api.ErrNothingToSummarize
	}

	var turns []Turn
	if err := loadTurns(call.Transcript, &turns); err != nil {
		return nil, err
	}
	in := SummaryInput{Transcript: turns}
	if call.DurationSeconds != nil {
		in.DurationSeconds = int(*call.DurationSeconds)
	}
	if mem, err := m.Store.GetFamilyMember(parent, store.GetFamilyMemberParams{ID: call.FamilyMemberID, OwnerID: ownerID}); err == nil {
		in.MemberName, in.Age = mem.Name, api.AgeOn(mem.DateOfBirth, time.Now().UTC())
	}
	if u, err := m.Store.GetUserByID(parent, ownerID); err == nil && u.Country != nil {
		in.Country = *u.Country
	}

	ctx, cancel := context.WithTimeout(parent, m.Opts.SummaryTimeout)
	defer cancel()
	summary, err := m.Summarizer.Summarize(ctx, in)
	if err != nil {
		m.Log.Error("summary retry failed", "call_id", callID.String(), "error", err)
		return nil, err
	}
	if err := m.Store.SetCallSummary(parent, store.SetCallSummaryParams{ID: callID, Summary: summary, SummaryStatus: summaryReady}); err != nil {
		return nil, err
	}
	return summary, nil
}
