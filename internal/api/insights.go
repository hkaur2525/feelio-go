package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/hkaur2525/feelio/internal/httpx"
	"github.com/hkaur2525/feelio/internal/memory/insights"
	"github.com/hkaur2525/feelio/internal/memory/kg"
	"github.com/hkaur2525/feelio/internal/store"
)

// InsightsService is the knowledge-graph reader and editor behind the parent
// dashboard (satisfied by *insights.Service). Every method is scoped to one
// family member; this package checks that the signed-in parent owns that member.
type InsightsService interface {
	Overview(ctx context.Context, memberID uuid.UUID) (insights.Overview, error)
	Network(ctx context.Context, memberID uuid.UUID, nodeLimit, edgeLimit int) (insights.Network, error)
	Trend(ctx context.Context, memberID uuid.UUID, label, bucket string, days, limit int) (insights.Trend, error)
	Node(ctx context.Context, memberID, nodeID uuid.UUID, bucket string, days int) (insights.NodeHistory, error)
	People(ctx context.Context, memberID uuid.UUID, limit int) ([]insights.PersonView, error)
	Coping(ctx context.Context, memberID uuid.UUID) (insights.CopingView, error)
	Themes(ctx context.Context, memberID uuid.UUID) (insights.ThemesView, error)
	Surges(ctx context.Context, memberID uuid.UUID, recentDays int) ([]insights.SurgeItem, error)
	Summary(ctx context.Context, memberID uuid.UUID, days int) (insights.Summary, error)
	ExplainEdge(ctx context.Context, memberID, edgeID uuid.UUID) (insights.Explanation, error)
	RequeueCall(ctx context.Context, memberID, callID uuid.UUID) (bool, error)
	ForgetNode(ctx context.Context, memberID, nodeID uuid.UUID) error
	ClearMemory(ctx context.Context, memberID uuid.UUID) error
}

// WithInsights enables the /insights routes (they also need WithFamily).
func (a *API) WithInsights(s InsightsService) *API {
	a.Insights = s
	return a
}

// FeaturesDTO is what the signed-in app learns about this server. It is the seed
// for per-user capabilities (entitlements, plans) later.
type FeaturesDTO struct {
	Memory bool `json:"memory"`
	// LiveProvider is the voice engine the app must use: gemini | openai | azure_openai.
	LiveProvider string `json:"live_provider"`
	// LiveVoice is the voice the companion speaks with, as set in the server env.
	LiveVoice string `json:"live_voice"`
}

// getFeatures tells the signed-in app which optional features this server has on.
func (a *API) getFeatures(w http.ResponseWriter, _ *http.Request) {
	provider := a.LiveProvider
	if provider == "" {
		provider = "gemini"
	}
	httpx.JSON(w, http.StatusOK, FeaturesDTO{Memory: a.Insights != nil && a.Family != nil, LiveProvider: provider, LiveVoice: a.LiveVoice})
}

func (a *API) insightsRoutes(r chi.Router) {
	r.Get("/", a.insOverview)
	r.Delete("/", a.insClear)
	r.Get("/network", a.insNetwork)
	r.Get("/trend", a.insTrend)
	r.Get("/people", a.insPeople)
	r.Get("/coping", a.insCoping)
	r.Get("/themes", a.insThemes)
	r.Get("/surges", a.insSurges)
	r.Get("/summary", a.insSummary)
	r.Get("/nodes/{nodeID}", a.insNode)
	r.Delete("/nodes/{nodeID}", a.insForgetNode)
	r.Get("/edges/{edgeID}/explain", a.insExplain)
	r.Post("/calls/{callID}/extract", a.insExtract)
}

// insightsMember resolves {memberID} and checks the signed-in parent owns that
// family member. Another parent's child looks exactly like a missing one.
func (a *API) insightsMember(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	u, _ := CurrentUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "memberID"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "not_found", "Family member not found.")
		return uuid.Nil, false
	}
	if _, err := a.Family.GetFamilyMember(r.Context(), store.GetFamilyMemberParams{ID: id, OwnerID: u.ID}); err != nil {
		a.familyErr(w, r, err)
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) insightsErr(w http.ResponseWriter, r *http.Request, what string, err error) {
	if errors.Is(err, insights.ErrNotFound) {
		httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	if errors.Is(err, insights.ErrProtected) {
		httpx.Error(w, http.StatusConflict, "protected", "This can't be removed on its own. Use \"clear all memory\" instead.")
		return
	}
	a.internalError(w, r, what, err)
}

func intParam(r *http.Request, name string) int {
	v, _ := strconv.Atoi(r.URL.Query().Get(name))
	return v
}

func (a *API) insOverview(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	o, err := a.Insights.Overview(r.Context(), id)
	if err != nil {
		a.insightsErr(w, r, "insights overview", err)
		return
	}
	httpx.JSON(w, http.StatusOK, o)
}

func (a *API) insNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	n, err := a.Insights.Network(r.Context(), id, intParam(r, "nodes"), intParam(r, "edges"))
	if err != nil {
		a.insightsErr(w, r, "insights network", err)
		return
	}
	httpx.JSON(w, http.StatusOK, n)
}

func (a *API) insTrend(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	label, bucket := q.Get("label"), q.Get("bucket")
	if label != "" && !kg.ValidLabel(label) {
		httpx.FieldError(w, map[string]string{"label": "Unknown label."})
		return
	}
	if bucket != "" && !kg.ValidBucket(bucket) {
		httpx.FieldError(w, map[string]string{"bucket": "Use day, week or month."})
		return
	}
	t, err := a.Insights.Trend(r.Context(), id, label, bucket, intParam(r, "days"), intParam(r, "limit"))
	if err != nil {
		a.insightsErr(w, r, "insights trend", err)
		return
	}
	httpx.JSON(w, http.StatusOK, t)
}

// insSummary serves the chart-based dashboard: GET /summary?days=30|90 (default 90).
func (a *API) insSummary(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	days := 0
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || !insights.ValidSummaryDays(n) {
			httpx.FieldError(w, map[string]string{"days": "Use 30 or 90."})
			return
		}
		days = n
	}
	s, err := a.Insights.Summary(r.Context(), id, days)
	if err != nil {
		a.insightsErr(w, r, "insights summary", err)
		return
	}
	httpx.JSON(w, http.StatusOK, s)
}

func (a *API) insPeople(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	p, err := a.Insights.People(r.Context(), id, intParam(r, "limit"))
	if err != nil {
		a.insightsErr(w, r, "insights people", err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"people": p})
}

func (a *API) insCoping(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	c, err := a.Insights.Coping(r.Context(), id)
	if err != nil {
		a.insightsErr(w, r, "insights coping", err)
		return
	}
	httpx.JSON(w, http.StatusOK, c)
}

func (a *API) insThemes(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	t, err := a.Insights.Themes(r.Context(), id)
	if err != nil {
		a.insightsErr(w, r, "insights themes", err)
		return
	}
	httpx.JSON(w, http.StatusOK, t)
}

func (a *API) insSurges(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	s, err := a.Insights.Surges(r.Context(), id, intParam(r, "days"))
	if err != nil {
		a.insightsErr(w, r, "insights surges", err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"surges": s})
}

func (a *API) insNode(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	nodeID, err := uuid.Parse(chi.URLParam(r, "nodeID"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	bucket := r.URL.Query().Get("bucket")
	if bucket != "" && !kg.ValidBucket(bucket) {
		httpx.FieldError(w, map[string]string{"bucket": "Use day, week or month."})
		return
	}
	h, err := a.Insights.Node(r.Context(), id, nodeID, bucket, intParam(r, "days"))
	if err != nil {
		a.insightsErr(w, r, "insights node", err)
		return
	}
	httpx.JSON(w, http.StatusOK, h)
}

func (a *API) insExplain(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	edgeID, err := uuid.Parse(chi.URLParam(r, "edgeID"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	e, err := a.Insights.ExplainEdge(r.Context(), id, edgeID)
	if err != nil {
		a.insightsErr(w, r, "insights explain", err)
		return
	}
	httpx.JSON(w, http.StatusOK, e)
}

// insExtract asks for a call to be analysed again (for example after a failure).
func (a *API) insExtract(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	callID, err := uuid.Parse(chi.URLParam(r, "callID"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "not_found", "Call not found.")
		return
	}
	queued, err := a.Insights.RequeueCall(r.Context(), id, callID)
	if err != nil {
		a.insightsErr(w, r, "insights requeue", err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"queued": queued})
}

// insForgetNode removes one remembered thing (and everything linked to it) from
// the child's memory, and stops it being learned again.
func (a *API) insForgetNode(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	nodeID, err := uuid.Parse(chi.URLParam(r, "nodeID"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	if err := a.Insights.ForgetNode(r.Context(), id, nodeID); err != nil {
		a.insightsErr(w, r, "insights forget node", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// insClear erases everything remembered about the child. Calls, transcripts and
// summaries are not touched.
func (a *API) insClear(w http.ResponseWriter, r *http.Request) {
	id, ok := a.insightsMember(w, r)
	if !ok {
		return
	}
	if err := a.Insights.ClearMemory(r.Context(), id); err != nil {
		a.insightsErr(w, r, "insights clear", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
