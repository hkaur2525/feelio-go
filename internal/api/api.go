// Package api implements Feelio's REST API under /api/v1.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/httpx"
	"github.com/hkaur2525/feelio/internal/profile"
	"github.com/hkaur2525/feelio/internal/store"
)

// UserStore is the persistence the auth/user handlers need (satisfied by *store.Queries).
type UserStore interface {
	CreateUser(ctx context.Context, arg store.CreateUserParams) (store.User, error)
	GetUserByEmail(ctx context.Context, email string) (store.User, error)
	GetUserByID(ctx context.Context, id uuid.UUID) (store.User, error)
	UpdateUserProfile(ctx context.Context, arg store.UpdateUserProfileParams) (store.User, error)
	UpdateUserPassword(ctx context.Context, arg store.UpdateUserPasswordParams) error
	BumpTokenVersion(ctx context.Context, id uuid.UUID) error
	SetCallConsent(ctx context.Context, id uuid.UUID) error
}

// API holds handler dependencies.
type API struct {
	Users  UserStore
	Tokens *auth.Tokens
	Log    *slog.Logger
	// TrustProxy makes rate limiting use the client IP from X-Forwarded-For
	// (set when running behind Cloud Run's front end).
	TrustProxy bool

	// Family and Profile are set by WithFamily.
	Family  FamilyStore
	Profile *profile.Config

	// Calls, Runtime and LiveModel are set by WithCalls.
	Calls     CallStore
	Runtime   CallRuntime
	LiveModel string

	// Realtime is set by WithRealtime (openai / azure_openai providers).
	Realtime *RealtimeService

	// LiveProvider is the configured voice engine (gemini | openai | azure_openai);
	// empty means gemini. Reported to the app through GET /features.
	LiveProvider string
	// LiveVoice is the configured voice name, reported through GET /features.
	LiveVoice string

	// Insights is set by WithInsights (the knowledge-graph dashboard).
	Insights InsightsService

	authLimiter *ipLimiter
	callLimiter *ipLimiter // keyed by user id: bounds ticket/call creation
}

// New creates an API.
func New(users UserStore, tokens *auth.Tokens, log *slog.Logger, trustProxy bool) *API {
	return &API{Users: users, Tokens: tokens, Log: log, TrustProxy: trustProxy, authLimiter: newIPLimiter(10, 6), callLimiter: newIPLimiter(8, 10)}
}

// Routes returns the /api/v1 router. Additional feature routes are mounted by callers via Mount.
func (a *API) Routes(mount func(r chi.Router, authed func(http.Handler) http.Handler)) http.Handler {
	r := chi.NewRouter()
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		httpx.Error(w, http.StatusNotFound, "not_found", "No such API route.")
	})

	r.Group(func(r chi.Router) {
		r.Use(a.rateLimit(a.authLimiter))
		r.Post("/auth/signup", a.signUp)
		r.Post("/auth/signin", a.signIn)
	})

	r.Group(func(r chi.Router) {
		r.Use(a.Authenticate)
		r.Get("/me", a.getMe)
		r.Patch("/me", a.patchMe)
		r.Post("/me/consent", a.postConsent)
		r.Post("/auth/logout", a.logout)
		r.Post("/auth/change-password", a.changePassword)
		if a.Family != nil {
			r.Route("/family-members", a.familyRoutes)
		}
		if a.Calls != nil && a.Family != nil {
			r.Route("/calls", a.callRoutes)
		}
		r.Get("/features", a.getFeatures)
		if a.Insights != nil && a.Family != nil {
			r.Route("/insights/{memberID}", a.insightsRoutes)
		}
		if mount != nil {
			mount(r, a.Authenticate)
		}
	})
	return r
}

type ctxKey int

const userKey ctxKey = iota

// CurrentUser returns the authenticated user set by Authenticate.
func CurrentUser(ctx context.Context) (store.User, bool) {
	u, ok := ctx.Value(userKey).(store.User)
	return u, ok
}

// Authenticate validates the Bearer token, loads the user, and enforces token_version.
func (a *API) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		raw, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || raw == "" {
			httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Sign in to continue.")
			return
		}
		id, tv, err := a.Tokens.ParseAccess(raw)
		if err != nil {
			httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Your session has expired. Please sign in again.")
			return
		}
		u, err := a.Users.GetUserByID(r.Context(), id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Your session has expired. Please sign in again.")
				return
			}
			a.Log.Error("load user", "error", err, "request_id", httpx.RequestID(r.Context()))
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
			return
		}
		if u.TokenVersion != tv {
			httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Your session has expired. Please sign in again.")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
	})
}

func (a *API) internalError(w http.ResponseWriter, r *http.Request, msg string, err error) {
	a.Log.Error(msg, "error", err, "request_id", httpx.RequestID(r.Context()))
	httpx.Error(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
