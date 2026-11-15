package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/hkaur2525/feelio/internal/store"
)

func transcriptOf(t *testing.T, c store.Call) []Turn {
	t.Helper()
	var turns []Turn
	if err := json.Unmarshal(c.Transcript, &turns); err != nil {
		t.Fatalf("transcript: %v (%s)", err, c.Transcript)
	}
	return turns
}

func TestHappyPathCallFinalisesWithTranscriptAndSummary(t *testing.T) {
	h := newHarness(t, nil)
	call := h.newCall()
	c := h.dial(call)

	c.waitFor(isType("status", "ready"), 5*time.Second)
	// The model greets after the opening cue (audio frame + captions).
	m, _ := c.waitFor(isType("turn_complete", ""), 5*time.Second)
	_ = m
	if c.pcmFrames() == 0 {
		t.Fatal("no greeting audio reached the browser")
	}
	if cues := h.client.session(0).sentTexts(); len(cues) != 1 || !strings.Contains(cues[0], "Greet Mia") {
		t.Fatalf("opening cue = %v", cues)
	}

	// Speaker talks; the model answers after the third chunk.
	for i := 0; i < 3; i++ {
		c.audio(512)
	}
	c.waitFor(func(m wsMessage) bool {
		return m.json.Type == "caption" && m.json.Role == RoleCompanion && strings.Contains(m.json.Text, "sorry to hear")
	}, 5*time.Second)
	if got := h.client.session(0).audioCount(); got != 3 {
		t.Fatalf("model received %d audio chunks, want 3", got)
	}

	c.sendJSON(map[string]string{"type": "end"})
	// The browser is told the call ended right away; the summary is made afterwards.
	end, _ := c.waitFor(isType("ended", ""), 5*time.Second)
	if end.json.Status != "completed" {
		t.Fatalf("ended status = %q", end.json.Status)
	}
	if ce := c.waitClose(5 * time.Second); ce == nil || ce.Code != websocket.CloseNormalClosure {
		t.Fatalf("close = %v", ce)
	}

	got := h.waitSummary(call.ID, "ready")
	if got.Status != "completed" || got.EndedAt == nil || got.DurationSeconds == nil || !strings.Contains(string(got.Summary), "rough day") {
		t.Fatalf("call row = %+v", got)
	}
	turns := transcriptOf(t, got)
	want := []struct{ role, text string }{
		{RoleCompanion, "Hello Mia! How was your day?"},
		{RoleMember, "I had a rough day"},
		{RoleCompanion, "I'm sorry to hear that."},
	}
	if len(turns) != len(want) {
		t.Fatalf("turns = %+v", turns)
	}
	for i, w := range want {
		if turns[i].Role != w.role || turns[i].Text != w.text {
			t.Errorf("turn %d = %+v, want %+v", i, turns[i], w)
		}
	}
	// The opening cue is an instruction, never part of the transcript.
	if strings.Contains(string(got.Transcript), "[The call has just connected") {
		t.Fatal("opening cue leaked into the transcript")
	}
	if in := h.sum.input(); in.MemberName != "Mia" || in.Age != 9 || len(in.Transcript) != 3 {
		t.Fatalf("summariser input = %+v", in)
	}
}

func TestSystemInstructionIncludesProfileAndSafety(t *testing.T) {
	h := newHarness(t, nil)
	c := h.dial(h.newCall())
	c.waitFor(isType("status", "ready"), 5*time.Second)
	cp := h.client.connectParams()
	if len(cp) != 1 {
		t.Fatalf("connects = %d", len(cp))
	}
	for _, want := range []string{"Mia (age 9)", "IF SOMEONE MAY BE IN DANGER", "988", "loves to: Lego", "is a student: yes"} {
		if !strings.Contains(cp[0].SystemInstruction, want) {
			t.Errorf("system instruction missing %q", want)
		}
	}
}

func TestEmptyCallIsAbandonedWithoutSummary(t *testing.T) {
	h := newHarness(t, nil)
	h.client.script = nil // the model says nothing
	call := h.newCall()
	c := h.dial(call)
	c.waitFor(isType("status", "ready"), 5*time.Second)
	c.sendJSON(map[string]string{"type": "end"})
	end, _ := c.waitFor(isType("ended", ""), 5*time.Second)
	if end.json.Status != "abandoned" {
		t.Fatalf("status = %q", end.json.Status)
	}
	got := h.call(call.ID)
	if got.Status != "abandoned" || got.SummaryStatus != "skipped" {
		t.Fatalf("row = %s/%s", got.Status, got.SummaryStatus)
	}
	if h.sum.callCount() != 0 {
		t.Fatal("summariser must not run for an empty call")
	}
}

func TestEndingACallDoesNotWaitForTheSummary(t *testing.T) {
	h := newHarness(t, nil)
	block := make(chan struct{})
	h.sum.block = block // the summariser hangs, as an overloaded model does
	call := h.newCall()
	c := h.dial(call)
	c.waitFor(isType("turn_complete", ""), 5*time.Second)
	c.sendJSON(map[string]string{"type": "end"})

	start := time.Now()
	end, _ := c.waitFor(isType("ended", ""), 5*time.Second)
	if end.json.Status != "completed" || time.Since(start) > 3*time.Second {
		t.Fatalf("ended took %v with status %q", time.Since(start), end.json.Status)
	}
	if g := h.call(call.ID); g.Status != "completed" || g.SummaryStatus != "pending" {
		t.Fatalf("while the summary is running: %s/%s", g.Status, g.SummaryStatus)
	}
	close(block)
	h.waitSummary(call.ID, "ready")
}

func TestFailedSummaryIsMarkedFailedAndCanBeRetriedByHand(t *testing.T) {
	h := newHarness(t, nil)
	h.sum.setErr(errors.New("llm down"))
	call := h.newCall()
	c := h.dial(call)
	c.waitFor(isType("turn_complete", ""), 5*time.Second)
	c.sendJSON(map[string]string{"type": "end"})
	end, _ := c.waitFor(isType("ended", ""), 8*time.Second)
	if end.json.Status != "completed" {
		t.Fatalf("a failed summary must not fail the call: %q", end.json.Status)
	}

	got := h.waitSummary(call.ID, "failed")
	if got.Status != "completed" || len(transcriptOf(t, got)) != 1 {
		t.Fatalf("the call and transcript must be intact: %s, %s", got.Status, got.Transcript)
	}

	// Still failing: the manual retry reports it and changes nothing.
	if _, err := h.mgr.RetrySummary(context.Background(), h.user.ID, call.ID); err == nil {
		t.Fatal("manual retry should fail while the summariser is down")
	}
	h.sum.setErr(nil)
	if _, err := h.mgr.RetrySummary(context.Background(), h.user.ID, call.ID); err != nil {
		t.Fatalf("manual retry: %v", err)
	}
	if g := h.call(call.ID); g.SummaryStatus != "ready" || len(g.Summary) == 0 {
		t.Fatalf("after manual retry: %s", g.SummaryStatus)
	}
}

func TestLostPendingSummariesAreMarkedFailedButFreshOnesAreLeftAlone(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	finish := func() store.Call {
		c := h.newCall()
		ended := time.Now()
		if _, err := h.q.FinishCall(ctx, store.FinishCallParams{ID: c.ID, Status: "completed", EndedAt: &ended,
			Transcript: json.RawMessage(`[{"role":"member","text":"hi","ts":"2026-01-01T00:00:00Z"}]`), SummaryStatus: "pending"}); err != nil {
			t.Fatal(err)
		}
		return c
	}
	lost, fresh := finish(), finish()
	if _, err := h.pool.Exec(ctx, `UPDATE calls SET updated_at = now() - interval '30 minutes' WHERE id = $1`, lost.ID); err != nil {
		t.Fatal(err)
	}

	n, err := h.q.FailStalePendingSummaries(ctx, int32(SummaryStaleAfter.Seconds()))
	if err != nil || n != 1 {
		t.Fatalf("marked %d, err %v", n, err)
	}
	if g := h.call(lost.ID); g.SummaryStatus != "failed" {
		t.Fatalf("lost summary = %s", g.SummaryStatus)
	}
	if g := h.call(fresh.ID); g.SummaryStatus != "pending" {
		t.Fatalf("a summary still being written must not be touched: %s", g.SummaryStatus)
	}
}

func TestModelConnectionDropResumesWithHandle(t *testing.T) {
	h := newHarness(t, nil)
	call := h.newCall()
	c := h.dial(call)
	c.waitFor(isType("turn_complete", ""), 5*time.Second) // handle-1 delivered with the greeting

	h.client.session(0).Drop()
	c.waitFor(isType("status", "reconnecting"), 5*time.Second)
	c.waitFor(isType("status", "ready"), 8*time.Second)

	cp := h.client.connectParams()
	if len(cp) != 2 || cp[1].ResumeHandle != "handle-1" {
		t.Fatalf("expected a resume with handle-1, got %+v", cp)
	}
	// The call keeps working on the new model session.
	for i := 0; i < 3; i++ {
		c.audio(256)
	}
	eventually(t, 3*time.Second, func() bool { return h.client.session(1).audioCount() == 3 }, "audio reaches the resumed model session")
}

func TestModelConnectionLossWithoutRecoveryEndsSuspended(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.ResumeAttempts = 2 })
	call := h.newCall()
	c := h.dial(call)
	c.waitFor(isType("turn_complete", ""), 5*time.Second)

	h.client.mu.Lock()
	h.client.failConnects = 100
	h.client.mu.Unlock()
	h.client.session(0).Drop()

	c.waitFor(isType("error", ""), 15*time.Second)
	if ce := c.waitClose(5 * time.Second); ce == nil || ce.Code != websocket.CloseInternalServerErr {
		t.Fatalf("close = %v", ce)
	}
	// The call stays resumable; nothing was lost.
	got := h.call(call.ID)
	if got.Status != "in_progress" || len(transcriptOf(t, got)) == 0 {
		t.Fatalf("row = %s, transcript %s", got.Status, got.Transcript)
	}
}

func TestBrowserDisconnectLeavesCallResumable(t *testing.T) {
	h := newHarness(t, nil)
	call := h.newCall()
	c := h.dial(call)
	c.waitFor(isType("turn_complete", ""), 5*time.Second)
	for i := 0; i < 3; i++ {
		c.audio(256)
	}
	c.waitFor(func(m wsMessage) bool { return m.json.Type == "caption" && strings.Contains(m.json.Text, "sorry") }, 5*time.Second)
	c.conn.Close() // network drop: no "end" message

	eventually(t, 5*time.Second, func() bool {
		g := h.call(call.ID)
		return g.Status == "in_progress" && g.ResumeHandle != nil && *g.ResumeHandle == "handle-2" && len(transcriptOf(t, g)) == 3
	}, "transcript and resume handle checkpointed")

	// Reconnect with a fresh ticket: another instance would do exactly this.
	before := len(h.client.connectParams())
	c2 := h.dial(call)
	c2.waitFor(isType("status", "ready"), 5*time.Second)
	cp := h.client.connectParams()
	if len(cp) != before+1 || cp[before].ResumeHandle != "handle-2" {
		t.Fatalf("resume should use handle-2: %+v", cp)
	}
	if texts := h.client.session(before).sentTexts(); len(texts) != 0 {
		t.Fatalf("a resumed call must not be greeted again: %v", texts)
	}

	// The previous transcript is carried forward and extended.
	c2.sendJSON(map[string]string{"type": "end"})
	c2.waitFor(isType("ended", ""), 8*time.Second)
	if n := len(transcriptOf(t, h.call(call.ID))); n != 3 {
		t.Fatalf("transcript turns after resume = %d", n)
	}
}

func TestResumeWithoutHandleReseedsModelFromTranscript(t *testing.T) {
	h := newHarness(t, nil)
	call := h.newCall()
	// Stored state: a conversation but no usable resume handle.
	tr := NewTranscript()
	tr.Add(RoleCompanion, "How was school?")
	tr.EndTurn()
	tr.Add(RoleMember, "Someone was mean to me.")
	tr.EndTurn()
	if err := h.q.CheckpointCall(context.Background(), store.CheckpointCallParams{ID: call.ID, Transcript: tr.JSON()}); err != nil {
		t.Fatal(err)
	}

	c := h.dial(call)
	c.waitFor(isType("status", "ready"), 5*time.Second)
	cp := h.client.connectParams()
	if len(cp) != 1 || cp[0].ResumeHandle != "" {
		t.Fatalf("connect = %+v", cp)
	}
	if !strings.Contains(cp[0].SystemInstruction, "Speaker: Someone was mean to me.") {
		t.Fatal("prior conversation not carried into the prompt")
	}
	if texts := h.client.session(0).sentTexts(); len(texts) != 0 {
		t.Fatalf("no greeting expected on a continued call: %v", texts)
	}
}

func TestSameCallReconnectTakesOverOldConnection(t *testing.T) {
	h := newHarness(t, nil)
	call := h.newCall()
	first := h.dial(call)
	first.waitFor(isType("status", "ready"), 5*time.Second)

	second := h.dial(call)
	second.waitFor(isType("status", "ready"), 5*time.Second)
	if ce := first.waitClose(8 * time.Second); ce == nil || ce.Code != closeTakeover {
		t.Fatalf("first connection close = %v, want takeover", ce)
	}
	if g := h.call(call.ID); g.Status != "in_progress" {
		t.Fatalf("takeover must not finish the call: %s", g.Status)
	}
}

func TestShutdownDrainsActiveCalls(t *testing.T) {
	h := newHarness(t, nil)
	var clients []*wsClient
	var calls []store.Call
	for i := 0; i < 3; i++ {
		call := h.newCall()
		calls = append(calls, call)
		c := h.dial(call)
		c.waitFor(isType("turn_complete", ""), 5*time.Second)
		clients = append(clients, c)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.mgr.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	for i, c := range clients {
		if ce := c.waitClose(5 * time.Second); ce == nil || ce.Code != websocket.CloseServiceRestart {
			t.Fatalf("client %d close = %v, want 1012", i, ce)
		}
		g := h.call(calls[i].ID)
		if g.Status != "in_progress" || len(transcriptOf(t, g)) == 0 {
			t.Fatalf("call %d not checkpointed: %s %s", i, g.Status, g.Transcript)
		}
	}
	// A draining instance refuses new calls.
	if _, ok := h.mgr.TryAcquire(); ok {
		t.Fatal("draining manager accepted a new call")
	}
}

func TestCapacityLimitReturns503(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.MaxConcurrent = 2 })
	c1 := h.dial(h.newCall())
	c2 := h.dial(h.newCall())
	c1.waitFor(isType("status", "ready"), 5*time.Second)
	c2.waitFor(isType("status", "ready"), 5*time.Second)
	if h.mgr.Available() {
		t.Fatal("manager should report no capacity")
	}

	third := h.newCall()
	url := "ws" + strings.TrimPrefix(h.srv.URL, "http") + "/?ticket=" + h.ticket(third)
	_, resp, err := websocket.DefaultDialer.Dial(url, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("expected 503 with Retry-After, got err=%v resp=%v", err, resp)
	}

	// Ending a call frees its slot.
	c1.sendJSON(map[string]string{"type": "end"})
	c1.waitFor(isType("ended", ""), 8*time.Second)
	eventually(t, 3*time.Second, h.mgr.Available, "slot released")
}

func TestManyConcurrentCalls(t *testing.T) {
	const n = 12
	h := newHarness(t, nil)
	calls := make([]store.Call, n)
	for i := range calls {
		calls[i] = h.newCall()
	}

	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					errs <- fmt.Errorf("call %d: %v", i, r)
				}
			}()
			c := h.dialQuiet(calls[i], errs)
			if c == nil {
				return
			}
			for j := 0; j < 3; j++ {
				_ = c.conn.WriteMessage(websocket.BinaryMessage, make([]byte, 480))
			}
			deadline := time.After(10 * time.Second)
			gotAnswer := false
			for !gotAnswer {
				select {
				case m := <-c.msgs:
					gotAnswer = m.err == nil && m.json.Type == "caption" && strings.Contains(m.json.Text, "sorry")
				case <-deadline:
					errs <- fmt.Errorf("call %d never got an answer", i)
					return
				}
			}
			_ = c.conn.WriteJSON(map[string]string{"type": "end"})
			for {
				select {
				case m := <-c.msgs:
					if m.err == nil && m.json.Type == "ended" {
						return
					}
					if m.err != nil {
						errs <- fmt.Errorf("call %d closed before ended: %v", i, m.err)
						return
					}
				case <-deadline:
					errs <- fmt.Errorf("call %d never ended", i)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	for i, c := range calls {
		g := h.waitSummary(c.ID, "ready")
		if g.Status != "completed" {
			t.Errorf("call %d: %s/%s", i, g.Status, g.SummaryStatus)
		}
		if turns := transcriptOf(t, g); len(turns) != 3 {
			t.Errorf("call %d transcript has %d turns (cross-talk?)", i, len(turns))
		}
	}
	if h.mgr.ActiveCalls() != 0 {
		t.Errorf("slots leaked: %d", h.mgr.ActiveCalls())
	}
}

// dialQuiet is dial for goroutines: it reports failures on errs instead of calling t.Fatal.
func (h *harness) dialQuiet(c store.Call, errs chan<- error) *wsClient {
	url := "ws" + strings.TrimPrefix(h.srv.URL, "http") + "/?ticket=" + h.ticket(c)
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		errs <- err
		return nil
	}
	return newWSClient(h.t, conn)
}

func TestMaxDurationEndsAndFinalisesCall(t *testing.T) {
	h := newHarness(t, func(o *Options) {
		o.MaxCallDuration = 300 * time.Millisecond
		o.MinRemaining = 300 * time.Millisecond
	})
	call := h.newCall()
	c := h.dial(call)
	c.waitFor(isType("turn_complete", ""), 5*time.Second)

	// No "end" from the browser: the server enforces the cap and finalises.
	end, _ := c.waitFor(isType("ended", ""), 8*time.Second)
	if end.json.Status != "completed" {
		t.Fatalf("status = %q", end.json.Status)
	}
	if g := h.waitSummary(call.ID, "ready"); g.Status != "completed" {
		t.Fatalf("row = %s/%s", g.Status, g.SummaryStatus)
	}
}

func TestStaleCallsAreFinalisedBySweeper(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()

	withTalk := h.newCall()
	empty := h.newCall()
	tr := NewTranscript()
	tr.Add(RoleMember, "I miss my friends")
	tr.EndTurn()
	if err := h.q.CheckpointCall(ctx, store.CheckpointCallParams{ID: withTalk.ID, Transcript: tr.JSON()}); err != nil {
		t.Fatal(err)
	}
	fresh := h.newCall() // recent activity: must be left alone

	// Age two of them past the stale threshold.
	if _, err := h.pool.Exec(ctx, `UPDATE calls SET updated_at = now() - interval '10 minutes' WHERE id = ANY($1)`, []uuid.UUID{withTalk.ID, empty.ID}); err != nil {
		t.Fatal(err)
	}

	n, err := h.mgr.FinalizeStale(ctx)
	if err != nil || n != 2 {
		t.Fatalf("finalised %d, err %v", n, err)
	}
	if g := h.waitSummary(withTalk.ID, "ready"); g.Status != "completed" {
		t.Fatalf("withTalk = %s/%s", g.Status, g.SummaryStatus)
	}
	if g := h.call(empty.ID); g.Status != "abandoned" || g.SummaryStatus != "skipped" {
		t.Fatalf("empty = %s/%s", g.Status, g.SummaryStatus)
	}
	if g := h.call(fresh.ID); g.Status != "in_progress" {
		t.Fatalf("fresh call was touched: %s", g.Status)
	}
	// Running again finds nothing: claims are exclusive and finished calls are skipped.
	if n, _ := h.mgr.FinalizeStale(ctx); n != 0 {
		t.Fatalf("second sweep finalised %d", n)
	}
}

func TestHandlerRejectsBadTicketsAndForeignCalls(t *testing.T) {
	h := newHarness(t, nil)
	call := h.newCall()
	base := "ws" + strings.TrimPrefix(h.srv.URL, "http") + "/?ticket="
	status := func(ticket string) int {
		_, resp, err := websocket.DefaultDialer.Dial(base+ticket, nil)
		if err == nil {
			t.Fatal("expected the dial to fail")
		}
		return resp.StatusCode
	}

	if s := status("garbage"); s != http.StatusUnauthorized {
		t.Errorf("garbage ticket: %d", s)
	}
	// An access token is not a ticket.
	access, _, _ := h.tokens.IssueAccess(h.user.ID, 0)
	if s := status(access); s != http.StatusUnauthorized {
		t.Errorf("access token as ticket: %d", s)
	}
	// Revoked since issue (token_version bumped by logout).
	old := h.ticket(call)
	if err := h.q.BumpTokenVersion(context.Background(), h.user.ID); err != nil {
		t.Fatal(err)
	}
	if s := status(old); s != http.StatusUnauthorized {
		t.Errorf("revoked ticket: %d", s)
	}
	// A ticket for someone else's call id.
	other, _ := h.q.CreateUser(context.Background(), store.CreateUserParams{Email: "o@example.com", PasswordHash: "x", Name: "O"})
	tk, _ := h.tokens.IssueTicket(other.ID, call.ID, h.member.ID, other.TokenVersion)
	if s := status(tk); s != http.StatusNotFound {
		t.Errorf("foreign call: %d", s)
	}
	// Unknown call.
	tk, _ = h.tokens.IssueTicket(h.user.ID, uuid.New(), h.member.ID, 1)
	if s := status(tk); s != http.StatusNotFound {
		t.Errorf("unknown call: %d", s)
	}
}

func TestEndedCallCannotBeReopened(t *testing.T) {
	h := newHarness(t, nil)
	call := h.newCall()
	c := h.dial(call)
	c.waitFor(isType("turn_complete", ""), 5*time.Second)
	c.sendJSON(map[string]string{"type": "end"})
	c.waitFor(isType("ended", ""), 8*time.Second)

	url := "ws" + strings.TrimPrefix(h.srv.URL, "http") + "/?ticket=" + h.ticket(call)
	_, resp, err := websocket.DefaultDialer.Dial(url, nil)
	if err == nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for an ended call, got %v / %v", err, resp)
	}
}

func TestOddLengthAndEmptyAudioFramesAreIgnored(t *testing.T) {
	h := newHarness(t, nil)
	c := h.dial(h.newCall())
	c.waitFor(isType("status", "ready"), 5*time.Second)
	c.sendBinary([]byte{1, 2, 3}) // not whole 16-bit samples
	c.sendBinary(nil)
	c.audio(100)
	eventually(t, 3*time.Second, func() bool { return h.client.session(0).audioCount() == 1 }, "only the valid frame is forwarded")
}
