package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/memory/insights"
	"github.com/hkaur2525/feelio/internal/profile"
	"github.com/hkaur2525/feelio/internal/store"
	"github.com/hkaur2525/feelio/internal/testdb"
)

// fakeInsights records which child each call was for.
type fakeInsights struct {
	members []uuid.UUID
	err     error
	forgot  []uuid.UUID
	cleared []uuid.UUID

	summaryDays []int
}

func (f *fakeInsights) note(m uuid.UUID) { f.members = append(f.members, m) }

func (f *fakeInsights) Overview(_ context.Context, m uuid.UUID) (insights.Overview, error) {
	f.note(m)
	return insights.Overview{MemberID: m, Sessions: 3, NodeCounts: map[string]int{"PERSON": 2}}, f.err
}
func (f *fakeInsights) Network(_ context.Context, m uuid.UUID, _, _ int) (insights.Network, error) {
	f.note(m)
	return insights.Network{}, f.err
}
func (f *fakeInsights) Trend(_ context.Context, m uuid.UUID, label, bucket string, _, _ int) (insights.Trend, error) {
	f.note(m)
	return insights.Trend{Label: label, Bucket: bucket}, f.err
}
func (f *fakeInsights) Node(_ context.Context, m, _ uuid.UUID, _ string, _ int) (insights.NodeHistory, error) {
	f.note(m)
	return insights.NodeHistory{}, f.err
}
func (f *fakeInsights) People(_ context.Context, m uuid.UUID, _ int) ([]insights.PersonView, error) {
	f.note(m)
	return nil, f.err
}
func (f *fakeInsights) Coping(_ context.Context, m uuid.UUID) (insights.CopingView, error) {
	f.note(m)
	return insights.CopingView{}, f.err
}
func (f *fakeInsights) Themes(_ context.Context, m uuid.UUID) (insights.ThemesView, error) {
	f.note(m)
	return insights.ThemesView{}, f.err
}
func (f *fakeInsights) Surges(_ context.Context, m uuid.UUID, _ int) ([]insights.SurgeItem, error) {
	f.note(m)
	return nil, f.err
}
func (f *fakeInsights) Summary(_ context.Context, m uuid.UUID, days int) (insights.Summary, error) {
	f.note(m)
	f.summaryDays = append(f.summaryDays, days)
	return insights.Summary{MemberID: m, WindowDays: days}, f.err
}
func (f *fakeInsights) ExplainEdge(_ context.Context, m, _ uuid.UUID) (insights.Explanation, error) {
	f.note(m)
	return insights.Explanation{}, f.err
}
func (f *fakeInsights) RequeueCall(_ context.Context, m, _ uuid.UUID) (bool, error) {
	f.note(m)
	return true, f.err
}
func (f *fakeInsights) ForgetNode(_ context.Context, m, n uuid.UUID) error {
	f.forgot = append(f.forgot, n)
	f.note(m)
	return f.err
}
func (f *fakeInsights) ClearMemory(_ context.Context, m uuid.UUID) error {
	f.cleared = append(f.cleared, m)
	f.note(m)
	return f.err
}

func newInsightsServer(t *testing.T, f *fakeInsights) http.Handler {
	t.Helper()
	pool := testdb.New(t)
	q := store.New(pool)
	a := New(q, auth.NewTokens(testSecret), slog.New(slog.NewTextHandler(io.Discard, nil)), false).
		WithFamily(q, profile.MustLoad()).WithInsights(f)
	return a.Routes(nil)
}

func TestInsightsRequireSignInAndOwnership(t *testing.T) {
	f := &fakeInsights{}
	h := newInsightsServer(t, f)
	owner := signUp(t, h, "owner@example.com")
	other := signUp(t, h, "other@example.com")
	member := createMember(t, h, owner.Token, "Mia").ID

	paths := []struct{ method, path string }{
		{"GET", "/insights/" + member + "/"},
		{"GET", "/insights/" + member + "/network"},
		{"GET", "/insights/" + member + "/trend"},
		{"GET", "/insights/" + member + "/people"},
		{"GET", "/insights/" + member + "/coping"},
		{"GET", "/insights/" + member + "/themes"},
		{"GET", "/insights/" + member + "/surges"},
		{"GET", "/insights/" + member + "/summary"},
		{"GET", "/insights/" + member + "/nodes/" + uuid.NewString()},
		{"GET", "/insights/" + member + "/edges/" + uuid.NewString() + "/explain"},
		{"POST", "/insights/" + member + "/calls/" + uuid.NewString() + "/extract"},
		{"DELETE", "/insights/" + member + "/nodes/" + uuid.NewString()},
		{"DELETE", "/insights/" + member + "/"},
	}
	for _, p := range paths {
		if rec := do(t, h, p.method, p.path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a token: %d, want 401", p.method, p.path, rec.Code)
		}
		if rec := do(t, h, p.method, p.path, other.Token, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s by another parent: %d, want 404", p.method, p.path, rec.Code)
		}
	}
	if len(f.members) != 0 || len(f.forgot) != 0 || len(f.cleared) != 0 {
		t.Fatalf("the service must not be reached by a non-owner: %v", f.members)
	}

	for _, p := range paths {
		rec := do(t, h, p.method, p.path, owner.Token, nil)
		if rec.Code >= 400 {
			t.Errorf("%s %s by the owner: %d %s", p.method, p.path, rec.Code, rec.Body.String())
		}
	}
	for _, m := range f.members {
		if m.String() != member {
			t.Fatalf("service called for %s, want %s", m, member)
		}
	}
	if len(f.forgot) != 1 || len(f.cleared) != 1 {
		t.Errorf("forget/clear calls: %d/%d", len(f.forgot), len(f.cleared))
	}
}

func TestInsightsValidatesParametersAndMapsErrors(t *testing.T) {
	f := &fakeInsights{}
	h := newInsightsServer(t, f)
	owner := signUp(t, h, "owner@example.com")
	member := createMember(t, h, owner.Token, "Mia").ID
	base := "/insights/" + member

	for _, path := range []string{base + "/trend?bucket=year", base + "/trend?label=NOPE", base + "/nodes/" + uuid.NewString() + "?bucket=hour"} {
		if rec := do(t, h, "GET", path, owner.Token, nil); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("GET %s: %d, want 422", path, rec.Code)
		}
	}
	for _, path := range []string{base + "/nodes/not-a-uuid", base + "/edges/xyz/explain"} {
		if rec := do(t, h, "GET", path, owner.Token, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", path, rec.Code)
		}
	}
	if rec := do(t, h, "GET", "/insights/not-a-uuid/", owner.Token, nil); rec.Code != http.StatusNotFound {
		t.Errorf("bad member id: %d", rec.Code)
	}

	f.err = insights.ErrNotFound
	if rec := do(t, h, "GET", base+"/edges/"+uuid.NewString()+"/explain", owner.Token, nil); rec.Code != http.StatusNotFound {
		t.Errorf("ErrNotFound maps to %d", rec.Code)
	}
	f.err = insights.ErrProtected
	if rec := do(t, h, "DELETE", base+"/nodes/"+uuid.NewString(), owner.Token, nil); rec.Code != http.StatusConflict {
		t.Errorf("ErrProtected maps to %d", rec.Code)
	}
	f.err = context.DeadlineExceeded
	rec := do(t, h, "GET", base+"/", owner.Token, nil)
	if rec.Code != http.StatusInternalServerError || json.Valid(rec.Body.Bytes()) == false {
		t.Errorf("unexpected errors map to a generic 500: %d %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); len(body) > 0 && (contains(body, "deadline") || contains(body, "context")) {
		t.Errorf("internal error text leaked: %s", body)
	}
}

func TestInsightsSummaryDays(t *testing.T) {
	f := &fakeInsights{}
	h := newInsightsServer(t, f)
	owner := signUp(t, h, "owner@example.com")
	member := createMember(t, h, owner.Token, "Mia").ID
	path := "/insights/" + member + "/summary"

	for _, q := range []string{"", "?days=30", "?days=90"} {
		if rec := do(t, h, "GET", path+q, owner.Token, nil); rec.Code != http.StatusOK {
			t.Errorf("GET %s%s: %d, want 200", path, q, rec.Code)
		}
	}
	if fmt.Sprint(f.summaryDays) != "[0 30 90]" {
		t.Errorf("service got days %v, want [0 30 90]", f.summaryDays)
	}
	calls := len(f.summaryDays)
	for _, q := range []string{"?days=7", "?days=abc", "?days=-30", "?days=365"} {
		if rec := do(t, h, "GET", path+q, owner.Token, nil); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("GET %s%s: %d, want 422", path, q, rec.Code)
		}
	}
	if len(f.summaryDays) != calls {
		t.Error("invalid days must not reach the service")
	}

	f.err = context.DeadlineExceeded
	if rec := do(t, h, "GET", path, owner.Token, nil); rec.Code != http.StatusInternalServerError {
		t.Errorf("service error maps to %d, want 500", rec.Code)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestFeaturesReflectInsights(t *testing.T) {
	pool := testdb.New(t)
	q := store.New(pool)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	off := New(q, auth.NewTokens(testSecret), log, false).WithFamily(q, profile.MustLoad()).Routes(nil)
	on := New(q, auth.NewTokens(testSecret), log, false).WithFamily(q, profile.MustLoad()).WithInsights(&fakeInsights{}).Routes(nil)
	for i, c := range []struct {
		h    http.Handler
		want bool
	}{{off, false}, {on, true}} {
		h, want := c.h, c.want
		u := signUp(t, h, fmt.Sprintf("f%d@example.com", i))
		rec := do(t, h, "GET", "/features", u.Token, nil)
		var got FeaturesDTO
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		if rec.Code != 200 || got.Memory != want || got.LiveProvider != "gemini" {
			t.Errorf("features: %d %s, want memory=%v provider=gemini", rec.Code, rec.Body.String(), want)
		}
	}
	// A configured realtime provider is reported to the app.
	rt := New(q, auth.NewTokens(testSecret), log, false).WithFamily(q, profile.MustLoad())
	rt.LiveProvider, rt.LiveVoice = "azure_openai", "cedar"
	h := rt.Routes(nil)
	u := signUp(t, h, "rt@example.com")
	var got FeaturesDTO
	rec := do(t, h, "GET", "/features", u.Token, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.LiveProvider != "azure_openai" || got.LiveVoice != "cedar" {
		t.Errorf("provider not reported: %s", rec.Body.String())
	}
	// With memory off, the insights routes simply do not exist.
	u = signUp(t, off, "g@example.com")
	if rec := do(t, off, "GET", "/insights/"+uuid.NewString()+"/", u.Token, nil); rec.Code != http.StatusNotFound {
		t.Errorf("insights with memory off: %d", rec.Code)
	}
}
