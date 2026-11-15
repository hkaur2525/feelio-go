package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/hkaur2525/feelio/internal/memory/ingest"
)

// Ingester extracts a finished call (satisfied by *ingest.Service).
type Ingester interface {
	IngestCall(ctx context.Context, callID uuid.UUID) (ingest.Result, error)
}

// CardRebuilder rebuilds a child's memory briefing (satisfied by *memory.Builder).
type CardRebuilder interface {
	Rebuild(ctx context.Context, memberID, sourceRunID uuid.UUID) error
}

// WorkerOptions tune a Worker. Zero values get defaults.
type WorkerOptions struct {
	// Concurrency is the number of jobs run at once (default 2). Extraction is
	// mostly waiting on the LLM, so a small number is plenty.
	Concurrency int
	// PollEvery is how long an idle worker waits before looking again (default 5 s).
	PollEvery time.Duration
	// JobTimeout bounds one job (default 5 min).
	JobTimeout time.Duration
	// StaleAfter is how long a job may run before it is presumed lost (default 15 min).
	StaleAfter time.Duration
	// SweepEvery is how often stale jobs are returned to the queue (default 1 min).
	SweepEvery time.Duration
	// EvidenceRetention, when positive, erases stored quotes older than this
	// (checked hourly). Zero keeps them.
	EvidenceRetention time.Duration
}

func (o *WorkerOptions) defaults() {
	if o.Concurrency <= 0 {
		o.Concurrency = 2
	}
	if o.PollEvery <= 0 {
		o.PollEvery = 5 * time.Second
	}
	if o.JobTimeout <= 0 {
		o.JobTimeout = 5 * time.Minute
	}
	if o.StaleAfter <= 0 {
		o.StaleAfter = 15 * time.Minute
	}
	if o.SweepEvery <= 0 {
		o.SweepEvery = time.Minute
	}
}

// Worker runs queued jobs.
type Worker struct {
	Queue  *Queue
	Ingest Ingester
	Cards  CardRebuilder // optional
	Log    *slog.Logger
	Opts   WorkerOptions
}

// Run works until ctx is cancelled, then waits for running jobs to finish their
// current step. A job interrupted by shutdown is left "running" and picked up
// again by RequeueStale on the next start.
func (w *Worker) Run(ctx context.Context) {
	w.Opts.defaults()
	if w.Log == nil {
		w.Log = slog.Default()
	}
	w.Log.Info("knowledge-graph worker started", "concurrency", w.Opts.Concurrency)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); w.sweep(ctx) }()
	for i := 0; i < w.Opts.Concurrency; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); w.loop(ctx) }()
	}
	wg.Wait()
	w.Log.Info("knowledge-graph worker stopped")
}

func (w *Worker) sweep(ctx context.Context) {
	t := time.NewTicker(w.Opts.SweepEvery)
	defer t.Stop()
	var lastPrune time.Time
	for {
		if w.Opts.EvidenceRetention > 0 && time.Since(lastPrune) >= time.Hour {
			lastPrune = time.Now()
			if n, err := PruneEvidence(ctx, w.Queue.db, w.Opts.EvidenceRetention); err != nil && ctx.Err() == nil {
				w.Log.Error("prune evidence", "error", err)
			} else if n > 0 {
				w.Log.Info("erased old evidence quotes", "rows", n)
			}
		}
		if n, err := w.Queue.RequeueStale(ctx, w.Opts.StaleAfter); err != nil && ctx.Err() == nil {
			w.Log.Error("requeue stale jobs", "error", err)
		} else if n > 0 {
			w.Log.Warn("returned stale jobs to the queue", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (w *Worker) loop(ctx context.Context) {
	for ctx.Err() == nil {
		job, err := w.Queue.Claim(ctx)
		if err != nil {
			if ctx.Err() == nil {
				w.Log.Error("claim job", "error", err)
			}
			w.sleep(ctx)
			continue
		}
		if job == nil {
			w.sleep(ctx)
			continue
		}
		w.RunJob(ctx, job)
	}
}

// sleep waits one poll interval with jitter, so idle workers do not poll in lockstep.
func (w *Worker) sleep(ctx context.Context) {
	d := w.Opts.PollEvery + time.Duration(rand.Int64N(int64(w.Opts.PollEvery/2)+1))
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// RunJob executes one claimed job and records the outcome. It is exported so
// tests and the admin command can drive jobs directly.
func (w *Worker) RunJob(ctx context.Context, job *Job) {
	w.Opts.defaults()
	if w.Log == nil {
		w.Log = slog.Default()
	}
	log := w.Log.With("job_id", job.ID.String(), "job_type", job.Type, "attempt", job.Attempts)

	jctx, cancel := context.WithTimeout(ctx, w.Opts.JobTimeout)
	defer cancel()
	err := w.execute(jctx, job)

	// Record the outcome even if the job's own context ended.
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer rcancel()
	switch {
	case err == nil:
		if e := w.Queue.Complete(rctx, job.ID); e != nil {
			log.Error("complete job", "error", e)
		}
		log.Info("job done")
	case ctx.Err() != nil:
		// Shutting down: leave the job running; RequeueStale returns it.
		log.Warn("job interrupted by shutdown")
	default:
		permanent := errors.Is(err, ingest.ErrCallNotFound)
		if e := w.Queue.Fail(rctx, job, err, permanent); e != nil {
			log.Error("record job failure", "error", e)
		}
		log.Warn("job failed", "permanent", permanent, "error", err)
	}
}

func (w *Worker) execute(ctx context.Context, job *Job) error {
	switch job.Type {
	case TypeExtractCall:
		if job.CallID == nil {
			return fmt.Errorf("extract_call job %s has no call", job.ID)
		}
		_, err := w.Ingest.IngestCall(ctx, *job.CallID)
		return err
	case TypeRebuildCard:
		if w.Cards == nil {
			return errors.New("no card builder configured")
		}
		return w.Cards.Rebuild(ctx, job.FamilyMemberID, uuid.Nil)
	default:
		return fmt.Errorf("unknown job type %q", job.Type)
	}
}
