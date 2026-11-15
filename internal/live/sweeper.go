package live

import (
	"context"
	"time"

	"github.com/hkaur2525/feelio/internal/api"
	"github.com/hkaur2525/feelio/internal/store"
)

// StaleAfter is how long an in-progress call may go without a checkpoint (every
// 20 s while running) before it is considered orphaned, for example because the
// browser never reconnected or the instance was killed.
const StaleAfter = 3 * time.Minute

// FinalizeStale finishes calls nobody is running any more. Each stale call is
// claimed atomically in SQL, so with many instances exactly one finalises it.
// It returns how many calls were finalised.
func (m *Manager) FinalizeStale(ctx context.Context) (int, error) {
	calls, err := m.Store.ClaimStaleCalls(ctx, store.ClaimStaleCallsParams{StaleSecs: int32(StaleAfter.Seconds()), MaxRows: 10})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range calls {
		f := Finish{CallID: c.ID, StartedAt: c.StartedAt, EndedAt: time.Now().Add(-StaleAfter)}
		if f.EndedAt.Before(f.StartedAt) {
			f.EndedAt = f.StartedAt
		}
		if err := loadTurns(c.Transcript, &f.Turns); err != nil {
			m.Log.Error("stale call has unreadable transcript", "call_id", c.ID.String(), "error", err)
		}
		if mem, err := m.Store.GetFamilyMember(ctx, store.GetFamilyMemberParams{ID: c.FamilyMemberID, OwnerID: c.OwnerID}); err == nil {
			f.MemberName, f.MemberAge = mem.Name, api.AgeOn(mem.DateOfBirth, time.Now().UTC())
		}
		if u, err := m.Store.GetUserByID(ctx, c.OwnerID); err == nil && u.Country != nil {
			f.Country = *u.Country
		}
		res, err := m.Finalize(ctx, f)
		if err != nil {
			m.Log.Error("finalize stale call", "call_id", c.ID.String(), "error", err)
			continue
		}
		if res.Status == statusCompleted {
			m.StartSummary(f)
		}
		n++
	}
	return n, nil
}

// SummaryStaleAfter is how long a summary may stay "pending" before it is
// considered lost and shown as failed (a normal run takes seconds; the longest
// possible run is SummaryTimeout).
const SummaryStaleAfter = 10 * time.Minute

// RunSweeper finalises stale calls and fails lost summaries every interval until ctx is cancelled.
func (m *Manager) RunSweeper(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := m.FinalizeStale(ctx); err != nil {
			m.Log.Error("stale call sweep failed", "error", err)
		} else if n > 0 {
			m.Log.Info("finalised stale calls", "count", n)
		}
		if n, err := m.Store.FailStalePendingSummaries(ctx, int32(SummaryStaleAfter.Seconds())); err != nil {
			m.Log.Error("stale summary sweep failed", "error", err)
		} else if n > 0 {
			m.Log.Warn("marked lost summaries as failed", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
