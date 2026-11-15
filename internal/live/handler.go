package live

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"

	"github.com/hkaur2525/feelio/internal/api"
	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/httpx"
	"github.com/hkaur2525/feelio/internal/store"
)

// Errors a Loader returns so the handler can pick an HTTP status.
var (
	ErrUnauthorized = errors.New("ticket no longer valid")
	ErrCallNotFound = errors.New("call not found")
	ErrCallEnded    = errors.New("call already ended")
)

// Loader resolves a verified ticket into the data needed to run the call.
type Loader interface {
	Load(ctx context.Context, t auth.Ticket) (CallInfo, error)
}

// LoaderStore is the persistence DBLoader needs (satisfied by *store.Queries).
type LoaderStore interface {
	GetUserByID(ctx context.Context, id uuid.UUID) (store.User, error)
	GetCallByID(ctx context.Context, id uuid.UUID) (store.Call, error)
	GetFamilyMember(ctx context.Context, arg store.GetFamilyMemberParams) (store.FamilyMember, error)
}

// briefingTimeout bounds the memory lookup so it can never hold up a call
// starting. The briefing is one primary-key read, normally a few milliseconds.
const briefingTimeout = 400 * time.Millisecond

// DBLoader loads call context from PostgreSQL.
type DBLoader struct {
	Store LoaderStore
	// KG, when set, supplies the child's memory briefing. It is best effort: a
	// slow or failing lookup means the call starts without memory.
	KG  KnowledgeGraph
	Log *slog.Logger
}

func (l DBLoader) Load(ctx context.Context, t auth.Ticket) (CallInfo, error) {
	u, err := l.Store.GetUserByID(ctx, t.UserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CallInfo{}, ErrUnauthorized
		}
		return CallInfo{}, err
	}
	// Revoked (logout / password change) since the ticket was issued.
	if u.TokenVersion != t.TokenVersion {
		return CallInfo{}, ErrUnauthorized
	}
	call, err := l.Store.GetCallByID(ctx, t.CallID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CallInfo{}, ErrCallNotFound
		}
		return CallInfo{}, err
	}
	if call.OwnerID != t.UserID || call.FamilyMemberID != t.MemberID {
		return CallInfo{}, ErrCallNotFound // never reveal other people's calls
	}
	if call.Status != "in_progress" {
		return CallInfo{}, ErrCallEnded
	}
	m, err := l.Store.GetFamilyMember(ctx, store.GetFamilyMemberParams{ID: call.FamilyMemberID, OwnerID: t.UserID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CallInfo{}, ErrCallNotFound
		}
		return CallInfo{}, err
	}
	info := CallInfo{
		CallID: call.ID, OwnerID: call.OwnerID, MemberID: m.ID, StartedAt: call.StartedAt,
		MemberName: m.Name, MemberAge: api.AgeOn(m.DateOfBirth, time.Now().UTC()),
		Profile: m.Profile, Interests: m.Interests, Psychological: m.PsychologicalProfile, Needs: m.SocialNeeds,
		Transcript: call.Transcript,
	}
	if u.Country != nil {
		info.Country = *u.Country
	}
	if call.ResumeHandle != nil {
		info.ResumeHandle = *call.ResumeHandle
	}
	if l.KG != nil {
		bctx, cancel := context.WithTimeout(ctx, briefingTimeout)
		memory, err := l.KG.Briefing(bctx, m.ID)
		cancel()
		if err != nil {
			if l.Log != nil {
				l.Log.Warn("memory briefing unavailable; starting without it", "call_id", call.ID.String(), "error", err)
			}
		} else {
			info.Memory = memory
		}
	}
	return info, nil
}

// Handler upgrades GET /ws/call?ticket=... to a WebSocket and runs the call.
type Handler struct {
	Mgr            *Manager
	Tokens         *auth.Tokens
	Loader         Loader
	AllowedOrigins []string
	Log            *slog.Logger
}

func (h *Handler) upgrader() *websocket.Upgrader {
	return &websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 16384,
		CheckOrigin: func(r *http.Request) bool {
			return originAllowed(r, h.AllowedOrigins)
		},
	}
}

// originAllowed permits same-origin requests, requests without an Origin header
// (non-browser clients, which still need a valid ticket), and an explicit allowlist.
func originAllowed(r *http.Request, allowed []string) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	return slices.Contains(allowed, origin)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ticket, err := h.Tokens.ParseTicket(r.URL.Query().Get("ticket"))
	if err != nil {
		httpx.Error(w, http.StatusUnauthorized, "unauthorized", "This call link has expired. Please start the call again.")
		return
	}
	info, err := h.Loader.Load(r.Context(), ticket)
	switch {
	case errors.Is(err, ErrUnauthorized):
		httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Your session has expired. Please sign in again.")
		return
	case errors.Is(err, ErrCallNotFound):
		httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
		return
	case errors.Is(err, ErrCallEnded):
		httpx.Error(w, http.StatusConflict, "call_ended", "This call has already ended.")
		return
	case err != nil:
		h.Log.Error("load call", "error", err)
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
		return
	}

	release, ok := h.Mgr.TryAcquire()
	if !ok {
		w.Header().Set("Retry-After", "5")
		httpx.Error(w, http.StatusServiceUnavailable, "at_capacity", "Feelio is busy right now. Please try again in a moment.")
		return
	}
	defer release()

	conn, err := h.upgrader().Upgrade(w, r, nil)
	if err != nil {
		// Upgrade already wrote an HTTP error response.
		h.Log.Warn("websocket upgrade failed", "error", err)
		return
	}
	h.Mgr.Serve(conn, info)
}
