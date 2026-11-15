package live

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/hkaur2525/feelio/internal/profile"
	"github.com/hkaur2525/feelio/internal/store"
)

// CallStore is the persistence calls need (satisfied by *store.Queries).
type CallStore interface {
	CheckpointCall(ctx context.Context, arg store.CheckpointCallParams) error
	FinishCall(ctx context.Context, arg store.FinishCallParams) (store.Call, error)
	SetCallSummary(ctx context.Context, arg store.SetCallSummaryParams) error
	ClaimStaleCalls(ctx context.Context, arg store.ClaimStaleCallsParams) ([]store.Call, error)
	FailStalePendingSummaries(ctx context.Context, staleSecs int32) (int64, error)
	GetCall(ctx context.Context, arg store.GetCallParams) (store.Call, error)
	GetFamilyMember(ctx context.Context, arg store.GetFamilyMemberParams) (store.FamilyMember, error)
	GetUserByID(ctx context.Context, id uuid.UUID) (store.User, error)
}

// SummaryInput is what the summarizer receives.
type SummaryInput struct {
	MemberName      string
	Age             int
	Country         string
	DurationSeconds int
	Transcript      []Turn
}

// Summarizer turns a finished transcript into the stored summary JSON.
type Summarizer interface {
	Summarize(ctx context.Context, in SummaryInput) (json.RawMessage, error)
}

// CallInfo is everything a session needs about one call, loaded before the
// WebSocket is upgraded.
type CallInfo struct {
	CallID    uuid.UUID
	OwnerID   uuid.UUID
	MemberID  uuid.UUID
	StartedAt time.Time

	MemberName string
	MemberAge  int
	Country    string

	Profile, Interests, Psychological, Needs json.RawMessage

	// Memory is the rendered briefing from earlier conversations ("" when none).
	Memory string

	// Stored state when continuing an existing call.
	Transcript   json.RawMessage
	ResumeHandle string
}

// Options tune a Manager. Zero values get production defaults.
type Options struct {
	MaxConcurrent   int
	MaxCallDuration time.Duration // hard cap per call
	MinRemaining    time.Duration // floor on the time left when a call is (re)connected
	CheckpointEvery time.Duration // transcript + resume handle persistence interval
	IdleTimeout     time.Duration // no traffic or pong from the browser
	PingEvery       time.Duration
	// SummaryTimeout bounds one whole summary run (all fallback models together).
	SummaryTimeout time.Duration
	ResumeAttempts int
	// QuietAfter is how long the conversation may stay silent (after the
	// companion finishes speaking) before the companion is cued to re-engage.
	// Negative disables quiet cues.
	QuietAfter time.Duration
	// MaxQuietCues caps cues per silence; the count resets when the speaker talks.
	MaxQuietCues int
	// EndOfSpeechSilence is how long the speaker must be quiet before the server
	// tells the model their turn is over, as a backstop for the model's own voice
	// detection missing it. Keep it above the model's own (about 0.8 s) so the
	// model normally closes the turn first. Negative disables.
	EndOfSpeechSilence time.Duration
}

func (o *Options) defaults() {
	if o.MaxConcurrent <= 0 {
		o.MaxConcurrent = 50
	}
	if o.MaxCallDuration <= 0 {
		o.MaxCallDuration = 30 * time.Minute
	}
	if o.MinRemaining <= 0 {
		o.MinRemaining = time.Minute
	}
	if o.CheckpointEvery <= 0 {
		o.CheckpointEvery = 20 * time.Second
	}
	if o.IdleTimeout <= 0 {
		o.IdleTimeout = 70 * time.Second
	}
	if o.PingEvery <= 0 {
		o.PingEvery = 25 * time.Second
	}
	if o.SummaryTimeout <= 0 {
		o.SummaryTimeout = 90 * time.Second
	}
	if o.ResumeAttempts <= 0 {
		o.ResumeAttempts = 3
	}
	if o.QuietAfter == 0 {
		o.QuietAfter = DefaultQuietAfter
	}
	if o.MaxQuietCues <= 0 {
		o.MaxQuietCues = DefaultMaxQuietCues
	}
	if o.EndOfSpeechSilence == 0 {
		o.EndOfSpeechSilence = 1500 * time.Millisecond
	}
}

// Manager owns every active call on this instance. Capacity is enforced with a
// semaphore so a burst of callers gets a clean 503 instead of overloading the
// instance, and Shutdown drains calls gracefully on SIGTERM.
type Manager struct {
	Client     Client
	Store      CallStore
	Summarizer Summarizer
	Profile    *profile.Config
	Log        *slog.Logger
	Opts       Options
	// KG is nil when the knowledge-graph feature is off.
	KG KnowledgeGraph

	baseCtx context.Context
	slots   chan struct{}

	mu     sync.Mutex
	active map[uuid.UUID]*session

	wg       sync.WaitGroup
	draining atomic.Bool
}

// Deps are the collaborators of a Manager.
type Deps struct {
	Client     Client
	Store      CallStore
	Summarizer Summarizer
	Profile    *profile.Config
	Log        *slog.Logger
	Opts       Options
	// KG is optional. When set, a finished call is queued for knowledge-graph
	// extraction, and the child's memory briefing is read when a call starts.
	KG KnowledgeGraph
}

// KnowledgeGraph is what the call engine needs from the memory feature. Both
// methods are best effort: a failure is logged and never affects the call.
type KnowledgeGraph interface {
	// EnqueueExtractCall queues extraction of a completed call.
	EnqueueExtractCall(ctx context.Context, callID uuid.UUID) (bool, error)
	// Briefing returns the child's memory briefing for the system prompt, or "".
	Briefing(ctx context.Context, memberID uuid.UUID) (string, error)
}

// NewManager creates a Manager. baseCtx should live as long as the server; call
// sessions are tied to it, not to the (hijacked) HTTP request context.
func NewManager(baseCtx context.Context, d Deps) *Manager {
	d.Opts.defaults()
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Manager{
		Client: d.Client, Store: d.Store, Summarizer: d.Summarizer, Profile: d.Profile, Log: d.Log, Opts: d.Opts, KG: d.KG,
		baseCtx: baseCtx,
		slots:   make(chan struct{}, d.Opts.MaxConcurrent),
		active:  map[uuid.UUID]*session{},
	}
}

// Available reports whether a new call could start right now (advisory).
func (m *Manager) Available() bool { return !m.draining.Load() && len(m.slots) < cap(m.slots) }

// ActiveCalls returns the number of calls currently running here.
func (m *Manager) ActiveCalls() int { return len(m.slots) }

// TryAcquire reserves a call slot. The returned func must be called exactly once.
func (m *Manager) TryAcquire() (release func(), ok bool) {
	if m.draining.Load() {
		return nil, false
	}
	select {
	case m.slots <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-m.slots }) }, true
	default:
		return nil, false
	}
}

// Shutdown stops accepting calls, asks every active call to checkpoint and
// disconnect its browser (who reconnects elsewhere), and waits for them.
func (m *Manager) Shutdown(ctx context.Context) error {
	m.draining.Store(true)
	m.mu.Lock()
	for _, s := range m.active {
		s.stop(reasonShutdown)
	}
	m.mu.Unlock()

	done := make(chan struct{})
	go func() { m.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
