package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/httpx"
	"github.com/hkaur2525/feelio/internal/store"
)

// Sentinel errors a CallRuntime returns for RetrySummary.
var (
	ErrNotFound           = errors.New("not found")
	ErrCallActive         = errors.New("call still in progress")
	ErrNothingToSummarize = errors.New("call has no conversation to summarise")
)

// CallStore is the persistence the call handlers need (satisfied by *store.Queries).
type CallStore interface {
	CreateCall(ctx context.Context, arg store.CreateCallParams) (store.Call, error)
	GetCall(ctx context.Context, arg store.GetCallParams) (store.Call, error)
	ListCalls(ctx context.Context, arg store.ListCallsParams) ([]store.ListCallsRow, error)
	CountCalls(ctx context.Context, ownerID uuid.UUID) (int64, error)
	GetCallDetail(ctx context.Context, arg store.GetCallDetailParams) (store.GetCallDetailRow, error)
}

// CallRuntime is the live-call engine as the API sees it (satisfied by *live.Manager).
type CallRuntime interface {
	// Available reports whether this instance can accept another call.
	Available() bool
	RetrySummary(ctx context.Context, ownerID, callID uuid.UUID) (json.RawMessage, error)
}

// WithCalls enables the /calls routes. model is recorded on each call.
func (a *API) WithCalls(cs CallStore, rt CallRuntime, model string) *API {
	a.Calls, a.Runtime, a.LiveModel = cs, rt, model
	return a
}

func (a *API) callRoutes(r chi.Router) {
	if a.Realtime != nil {
		// Browser WebRTC provider (openai | azure_openai): the media never touches
		// this server, so there is no ticket/WebSocket start.
		r.Post("/realtime", a.startRealtimeCall)
		r.Put("/{id}/transcript", a.checkpointRealtimeCall)
		r.Post("/{id}/finish", a.finishRealtimeCall)
	} else {
		r.Post("/", a.startCall)
	}
	r.Get("/", a.listCalls)
	r.Get("/{id}", a.getCall)
	r.Post("/{id}/summary", a.retrySummary)
}

// startedCall is a call row that was just created or resumed for the signed-in user.
type startedCall struct {
	User     store.User
	CallID   uuid.UUID
	MemberID uuid.UUID
	Resumed  bool
}

// beginCall runs the checks and bookkeeping shared by every provider's start
// endpoint: rate limit, consent, capacity, member ownership, and creating (or
// resuming) the call row. On failure it has already written the response.
func (a *API) beginCall(w http.ResponseWriter, r *http.Request) (startedCall, bool) {
	u, _ := CurrentUser(r.Context())
	if !a.callLimiter.allow(u.ID.String()) {
		w.Header().Set("Retry-After", "10")
		httpx.Error(w, http.StatusTooManyRequests, "rate_limited", "Too many call attempts. Please wait a moment.")
		return startedCall{}, false
	}
	var in struct {
		MemberID string `json:"member_id"`
		// CallID resumes an existing in-progress call after a dropped connection.
		CallID string `json:"call_id"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "Invalid request body.")
		return startedCall{}, false
	}
	memberID, err := uuid.Parse(in.MemberID)
	if err != nil {
		httpx.FieldError(w, map[string]string{"member_id": "Choose a family member."})
		return startedCall{}, false
	}
	if u.CallConsentAt == nil {
		httpx.Error(w, http.StatusForbidden, "consent_required", "Please accept the AI companion notice before starting a call.")
		return startedCall{}, false
	}
	if !a.Runtime.Available() {
		w.Header().Set("Retry-After", "5")
		httpx.Error(w, http.StatusServiceUnavailable, "at_capacity", "Feelio is busy right now. Please try again in a moment.")
		return startedCall{}, false
	}
	if _, err := a.Family.GetFamilyMember(r.Context(), store.GetFamilyMemberParams{ID: memberID, OwnerID: u.ID}); err != nil {
		a.familyErr(w, r, err)
		return startedCall{}, false
	}

	var callID uuid.UUID
	if in.CallID != "" {
		id, err := uuid.Parse(in.CallID)
		if err != nil {
			httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
			return startedCall{}, false
		}
		c, err := a.Calls.GetCall(r.Context(), store.GetCallParams{ID: id, OwnerID: u.ID})
		if err != nil {
			a.callErr(w, r, err)
			return startedCall{}, false
		}
		if c.FamilyMemberID != memberID {
			httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
			return startedCall{}, false
		}
		if c.Status != "in_progress" {
			httpx.Error(w, http.StatusConflict, "call_ended", "That call has already ended.")
			return startedCall{}, false
		}
		callID = c.ID
	} else {
		c, err := a.Calls.CreateCall(r.Context(), store.CreateCallParams{OwnerID: u.ID, FamilyMemberID: memberID, Model: a.LiveModel})
		if err != nil {
			a.internalError(w, r, "create call", err)
			return startedCall{}, false
		}
		callID = c.ID
	}

	return startedCall{User: u, CallID: callID, MemberID: memberID, Resumed: in.CallID != ""}, true
}

// startCall creates (or resumes) a call and returns a short-lived WebSocket ticket
// for the Gemini Live bridge.
func (a *API) startCall(w http.ResponseWriter, r *http.Request) {
	sc, ok := a.beginCall(w, r)
	if !ok {
		return
	}
	ticket, err := a.Tokens.IssueTicket(sc.User.ID, sc.CallID, sc.MemberID, sc.User.TokenVersion)
	if err != nil {
		a.internalError(w, r, "issue ticket", err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{
		"call_id":    sc.CallID.String(),
		"ticket":     ticket,
		"ws_path":    "/ws/call",
		"expires_in": int(auth.TicketTTL.Seconds()),
	})
}

func (a *API) callErr(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
		return
	}
	a.internalError(w, r, "call query", err)
}

// CallSummaryDTO is a call in the list view.
type CallSummaryDTO struct {
	ID              string          `json:"id"`
	MemberID        string          `json:"member_id"`
	MemberName      string          `json:"member_name"`
	Status          string          `json:"status"`
	StartedAt       time.Time       `json:"started_at"`
	EndedAt         *time.Time      `json:"ended_at"`
	DurationSeconds *int32          `json:"duration_seconds"`
	SummaryStatus   string          `json:"summary_status"`
	Summary         json.RawMessage `json:"summary"`
}

func (a *API) listCalls(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	limit, offset := 20, 0
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 100 {
		limit = v
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && v > 0 {
		offset = v
	}
	rows, err := a.Calls.ListCalls(r.Context(), store.ListCallsParams{OwnerID: u.ID, Limit: int32(limit), Offset: int32(offset)})
	if err != nil {
		a.internalError(w, r, "list calls", err)
		return
	}
	total, err := a.Calls.CountCalls(r.Context(), u.ID)
	if err != nil {
		a.internalError(w, r, "count calls", err)
		return
	}
	items := make([]CallSummaryDTO, 0, len(rows))
	for _, c := range rows {
		items = append(items, CallSummaryDTO{
			ID: c.ID.String(), MemberID: c.FamilyMemberID.String(), MemberName: c.MemberName, Status: c.Status,
			StartedAt: c.StartedAt, EndedAt: c.EndedAt, DurationSeconds: c.DurationSeconds,
			SummaryStatus: c.SummaryStatus, Summary: c.Summary,
		})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}

// CallDetailDTO adds the transcript to the list view.
type CallDetailDTO struct {
	CallSummaryDTO
	Transcript json.RawMessage `json:"transcript"`
}

func (a *API) getCall(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
		return
	}
	c, err := a.Calls.GetCallDetail(r.Context(), store.GetCallDetailParams{ID: id, OwnerID: u.ID})
	if err != nil {
		a.callErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, CallDetailDTO{
		CallSummaryDTO: CallSummaryDTO{
			ID: c.ID.String(), MemberID: c.FamilyMemberID.String(), MemberName: c.MemberName, Status: c.Status,
			StartedAt: c.StartedAt, EndedAt: c.EndedAt, DurationSeconds: c.DurationSeconds,
			SummaryStatus: c.SummaryStatus, Summary: c.Summary,
		},
		Transcript: c.Transcript,
	})
}

// retrySummary regenerates the summary of a finished call whose first attempt failed.
func (a *API) retrySummary(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
		return
	}
	summary, err := a.Runtime.RetrySummary(r.Context(), u.ID, id)
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
	case errors.Is(err, ErrCallActive):
		httpx.Error(w, http.StatusConflict, "call_active", "The call hasn't finished yet.")
	case errors.Is(err, ErrNothingToSummarize):
		httpx.Error(w, http.StatusConflict, "nothing_to_summarize", "This call didn't have any conversation to summarise.")
	case err != nil:
		a.Log.Error("retry summary", "error", err, "request_id", httpx.RequestID(r.Context()))
		httpx.Error(w, http.StatusBadGateway, "summary_failed", "We couldn't create the summary right now. Please try again.")
	default:
		httpx.JSON(w, http.StatusOK, map[string]any{"summary": summary, "summary_status": "ready"})
	}
}
