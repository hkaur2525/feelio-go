package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/profile"
	"github.com/hkaur2525/feelio/internal/store"
	"github.com/hkaur2525/feelio/internal/testdb"
)

type fakeRuntime struct {
	unavailable atomic.Bool
	retryErr    error
	retryOut    json.RawMessage
}

func (f *fakeRuntime) Available() bool { return !f.unavailable.Load() }
func (f *fakeRuntime) RetrySummary(context.Context, uuid.UUID, uuid.UUID) (json.RawMessage, error) {
	return f.retryOut, f.retryErr
}

func newCallsServer(t *testing.T) (http.Handler, *fakeRuntime, *store.Queries, *auth.Tokens) {
	t.Helper()
	pool := testdb.New(t)
	q := store.New(pool)
	rt := &fakeRuntime{}
	tokens := auth.NewTokens(testSecret)
	a := New(q, tokens, slog.New(slog.NewTextHandler(io.Discard, nil)), false).
		WithFamily(q, profile.MustLoad()).WithCalls(q, rt, "models/test-live")
	return a.Routes(nil), rt, q, tokens
}

func createMember(t *testing.T, h http.Handler, token, name string) FamilyMemberDTO {
	t.Helper()
	rec := do(t, h, "POST", "/family-members/", token, map[string]any{"name": name, "date_of_birth": "2015-05-05"})
	if rec.Code != 201 {
		t.Fatalf("create member: %d %s", rec.Code, rec.Body.String())
	}
	var m FamilyMemberDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return m
}

func TestStartCallRequiresConsentThenIssuesTicket(t *testing.T) {
	h, _, q, tokens := newCallsServer(t)
	owner := signUp(t, h, "c@example.com")
	member := createMember(t, h, owner.Token, "Mia")

	rec := do(t, h, "POST", "/calls/", owner.Token, map[string]string{"member_id": member.ID})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "consent_required") {
		t.Fatalf("without consent: %d %s", rec.Code, rec.Body.String())
	}

	if rec := do(t, h, "POST", "/me/consent", owner.Token, nil); rec.Code != 200 {
		t.Fatalf("consent: %d", rec.Code)
	}
	rec = do(t, h, "POST", "/calls/", owner.Token, map[string]string{"member_id": member.ID})
	if rec.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		CallID    string `json:"call_id"`
		Ticket    string `json:"ticket"`
		WSPath    string `json:"ws_path"`
		ExpiresIn int    `json:"expires_in"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.WSPath != "/ws/call" || out.ExpiresIn != 30 {
		t.Fatalf("response = %+v", out)
	}
	tk, err := tokens.ParseTicket(out.Ticket)
	if err != nil || tk.CallID.String() != out.CallID || tk.MemberID.String() != member.ID || tk.UserID.String() != owner.User.ID {
		t.Fatalf("ticket = %+v err=%v", tk, err)
	}
	c, err := q.GetCallByID(t.Context(), tk.CallID)
	if err != nil || c.Status != "in_progress" || c.Model != "models/test-live" {
		t.Fatalf("call row = %+v err=%v", c, err)
	}
}

func TestStartCallResumeAndOwnership(t *testing.T) {
	h, _, q, _ := newCallsServer(t)
	owner := signUp(t, h, "own@example.com")
	do(t, h, "POST", "/me/consent", owner.Token, nil)
	mia := createMember(t, h, owner.Token, "Mia")
	leo := createMember(t, h, owner.Token, "Leo")

	var first struct {
		CallID string `json:"call_id"`
	}
	_ = json.Unmarshal(do(t, h, "POST", "/calls/", owner.Token, map[string]string{"member_id": mia.ID}).Body.Bytes(), &first)

	// Resume the same call: same id, a new ticket, no new row.
	rec := do(t, h, "POST", "/calls/", owner.Token, map[string]string{"member_id": mia.ID, "call_id": first.CallID})
	var again struct {
		CallID string `json:"call_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &again)
	if rec.Code != 201 || again.CallID != first.CallID {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body.String())
	}
	if n, _ := q.CountCalls(t.Context(), uuid.MustParse(owner.User.ID)); n != 1 {
		t.Fatalf("resume created a new call row (count=%d)", n)
	}
	// Wrong member for that call, unknown call, other user's call.
	if rec := do(t, h, "POST", "/calls/", owner.Token, map[string]string{"member_id": leo.ID, "call_id": first.CallID}); rec.Code != 404 {
		t.Errorf("member mismatch: %d", rec.Code)
	}
	if rec := do(t, h, "POST", "/calls/", owner.Token, map[string]string{"member_id": mia.ID, "call_id": uuid.NewString()}); rec.Code != 404 {
		t.Errorf("unknown call: %d", rec.Code)
	}
	other := signUp(t, h, "other@example.com")
	do(t, h, "POST", "/me/consent", other.Token, nil)
	if rec := do(t, h, "POST", "/calls/", other.Token, map[string]string{"member_id": mia.ID}); rec.Code != 404 {
		t.Errorf("another user's member: %d", rec.Code)
	}
	if rec := do(t, h, "POST", "/calls/", other.Token, map[string]string{"member_id": uuid.NewString(), "call_id": first.CallID}); rec.Code != 404 {
		t.Errorf("another user's call: %d", rec.Code)
	}

	// An ended call can't be resumed.
	if _, err := q.FinishCall(t.Context(), store.FinishCallParams{ID: uuid.MustParse(first.CallID), Status: "completed", SummaryStatus: "pending", Transcript: json.RawMessage("[]")}); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, h, "POST", "/calls/", owner.Token, map[string]string{"member_id": mia.ID, "call_id": first.CallID}); rec.Code != http.StatusConflict {
		t.Errorf("ended call: %d", rec.Code)
	}
	if rec := do(t, h, "POST", "/calls/", owner.Token, map[string]string{"member_id": "nope"}); rec.Code != 422 {
		t.Errorf("bad member id: %d", rec.Code)
	}
}

func TestStartCallReportsCapacity(t *testing.T) {
	h, rt, _, _ := newCallsServer(t)
	owner := signUp(t, h, "cap@example.com")
	do(t, h, "POST", "/me/consent", owner.Token, nil)
	m := createMember(t, h, owner.Token, "Mia")
	rt.unavailable.Store(true)
	rec := do(t, h, "POST", "/calls/", owner.Token, map[string]string{"member_id": m.ID})
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 503 + Retry-After, got %d", rec.Code)
	}
}

func TestListAndGetCalls(t *testing.T) {
	h, rt, q, _ := newCallsServer(t)
	owner := signUp(t, h, "list@example.com")
	other := signUp(t, h, "list2@example.com")
	mia := createMember(t, h, owner.Token, "Mia")
	ctx := t.Context()
	ownerID := uuid.MustParse(owner.User.ID)

	// Three finished calls for the owner, one for somebody else.
	var ids []uuid.UUID
	for i := 0; i < 3; i++ {
		c, err := q.CreateCall(ctx, store.CreateCallParams{OwnerID: ownerID, FamilyMemberID: uuid.MustParse(mia.ID), Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		ended := time.Now()
		dur := int32(60 + i)
		if _, err := q.FinishCall(ctx, store.FinishCallParams{ID: c.ID, Status: "completed", EndedAt: &ended, DurationSeconds: &dur,
			Transcript: json.RawMessage(`[{"role":"member","text":"hi","ts":"2026-01-01T00:00:00Z"}]`), SummaryStatus: "pending"}); err != nil {
			t.Fatal(err)
		}
		if err := q.SetCallSummary(ctx, store.SetCallSummaryParams{ID: c.ID, Summary: json.RawMessage(`{"summary":"s"}`), SummaryStatus: "ready"}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
		time.Sleep(5 * time.Millisecond)
	}
	otherMember := createMember(t, h, other.Token, "Zed")
	if _, err := q.CreateCall(ctx, store.CreateCallParams{OwnerID: uuid.MustParse(other.User.ID), FamilyMemberID: uuid.MustParse(otherMember.ID), Model: "m"}); err != nil {
		t.Fatal(err)
	}

	rec := do(t, h, "GET", "/calls/?limit=2", owner.Token, nil)
	var list struct {
		Items []CallSummaryDTO `json:"items"`
		Total int              `json:"total"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if rec.Code != 200 || list.Total != 3 || len(list.Items) != 2 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	if list.Items[0].ID != ids[2].String() || list.Items[0].MemberName != "Mia" || list.Items[0].SummaryStatus != "ready" {
		t.Fatalf("newest first expected: %+v", list.Items[0])
	}
	if strings.Contains(rec.Body.String(), `"transcript"`) {
		t.Fatal("list view must not include transcripts")
	}

	rec = do(t, h, "GET", "/calls/"+ids[0].String(), owner.Token, nil)
	var detail CallDetailDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if rec.Code != 200 || !strings.Contains(string(detail.Transcript), `"hi"`) || detail.MemberName != "Mia" {
		t.Fatalf("detail: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, "GET", "/calls/"+ids[0].String(), other.Token, nil); rec.Code != 404 {
		t.Fatalf("another user's call detail: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/calls/nope", owner.Token, nil); rec.Code != 404 {
		t.Fatalf("bad id: %d", rec.Code)
	}

	// Retry-summary error mapping.
	for _, c := range []struct {
		err  error
		code int
	}{{ErrNotFound, 404}, {ErrCallActive, 409}, {ErrNothingToSummarize, 409}, {errors.New("llm"), 502}} {
		rt.retryErr = c.err
		if rec := do(t, h, "POST", "/calls/"+ids[0].String()+"/summary", owner.Token, nil); rec.Code != c.code {
			t.Errorf("retry err %v: %d, want %d", c.err, rec.Code, c.code)
		}
	}
	rt.retryErr, rt.retryOut = nil, json.RawMessage(`{"summary":"new"}`)
	rec = do(t, h, "POST", "/calls/"+ids[0].String()+"/summary", owner.Token, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"new"`) {
		t.Fatalf("retry ok: %d %s", rec.Code, rec.Body.String())
	}
}

func TestStartCallIsRateLimitedPerUser(t *testing.T) {
	h, _, _, _ := newCallsServer(t)
	owner := signUp(t, h, "rl@example.com")
	do(t, h, "POST", "/me/consent", owner.Token, nil)
	m := createMember(t, h, owner.Token, "Mia")
	var last int
	for i := 0; i < 14; i++ {
		last = do(t, h, "POST", "/calls/", owner.Token, map[string]string{"member_id": m.ID}).Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after a burst, got %d", last)
	}
	// Another account is unaffected.
	other := signUp(t, h, "rl2@example.com")
	do(t, h, "POST", "/me/consent", other.Token, nil)
	m2 := createMember(t, h, other.Token, "Zed")
	if rec := do(t, h, "POST", "/calls/", other.Token, map[string]string{"member_id": m2.ID}); rec.Code != http.StatusCreated {
		t.Fatalf("other user blocked: %d", rec.Code)
	}
}
