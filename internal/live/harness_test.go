package live

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/profile"
	"github.com/hkaur2525/feelio/internal/store"
	"github.com/hkaur2525/feelio/internal/testdb"
)

// ---- fake model ----------------------------------------------------------

type fakeSession struct {
	events chan Event
	closed chan struct{}
	once   sync.Once
	drop   chan struct{}

	mu     sync.Mutex
	audio  int
	ends   int // SendAudioEnd calls
	texts  []string
	script func(s *fakeSession, kind string, n int)
}

func newFakeSession(script func(*fakeSession, string, int)) *fakeSession {
	return &fakeSession{events: make(chan Event, 256), closed: make(chan struct{}), drop: make(chan struct{}), script: script}
}

func (f *fakeSession) emit(e Event) { f.events <- e }

func (f *fakeSession) SendAudio(pcm []byte) error {
	select {
	case <-f.closed:
		return ErrSessionClosed
	default:
	}
	f.mu.Lock()
	f.audio++
	n := f.audio
	f.mu.Unlock()
	if f.script != nil {
		f.script(f, "audio", n)
	}
	return nil
}

func (f *fakeSession) SendAudioEnd() error {
	f.mu.Lock()
	f.ends++
	f.mu.Unlock()
	return nil
}

func (f *fakeSession) SendText(t string) error {
	f.mu.Lock()
	f.texts = append(f.texts, t)
	f.mu.Unlock()
	if f.script != nil {
		f.script(f, "text", 0)
	}
	return nil
}

func (f *fakeSession) Receive() (Event, error) {
	select {
	case e := <-f.events:
		return e, nil
	case <-f.closed:
		return Event{}, ErrSessionClosed
	case <-f.drop:
		return Event{}, errors.New("connection reset")
	}
}

func (f *fakeSession) Close() error { f.once.Do(func() { close(f.closed) }); return nil }

// Drop simulates the network connection to the model failing.
func (f *fakeSession) Drop() { close(f.drop) }

func (f *fakeSession) audioCount() int { f.mu.Lock(); defer f.mu.Unlock(); return f.audio }
func (f *fakeSession) sentTexts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.texts...)
}

// chatty greets on the opening cue and answers after the third audio chunk.
func chatty(s *fakeSession, kind string, n int) {
	switch {
	case kind == "text" && strings.HasPrefix(s.sentTexts()[0], "[The call has just connected"):
		s.emit(Event{Audio: []byte{1, 2, 3, 4}, OutputText: "Hello Mia! "})
		s.emit(Event{OutputText: "How was your day?", ResumeHandle: "handle-1"})
		s.emit(Event{TurnComplete: true})
	case kind == "audio" && n == 3:
		s.emit(Event{InputText: "I had a "})
		s.emit(Event{InputText: "rough day"})
		s.emit(Event{Audio: []byte{5, 6, 7, 8}, OutputText: "I'm sorry to hear that."})
		s.emit(Event{TurnComplete: true, ResumeHandle: "handle-2"})
	}
}

type fakeClient struct {
	mu           sync.Mutex
	connects     []ConnectParams
	sessions     []*fakeSession
	failConnects int
	script       func(*fakeSession, string, int)
}

func (c *fakeClient) Connect(ctx context.Context, p ConnectParams) (Session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connects = append(c.connects, p)
	if c.failConnects > 0 {
		c.failConnects--
		return nil, errors.New("connect refused")
	}
	s := newFakeSession(c.script)
	c.sessions = append(c.sessions, s)
	return s, nil
}

func (c *fakeClient) session(i int) *fakeSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	if i < len(c.sessions) {
		return c.sessions[i]
	}
	return nil
}

func (c *fakeClient) connectParams() []ConnectParams {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ConnectParams(nil), c.connects...)
}

type fakeSummarizer struct {
	mu    sync.Mutex
	err   error
	calls int
	last  SummaryInput
	// block, when set, makes Summarize wait for it to close (an overloaded model).
	block chan struct{}
}

func (f *fakeSummarizer) Summarize(ctx context.Context, in SummaryInput) (json.RawMessage, error) {
	f.mu.Lock()
	block := f.block
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.last = in
	if f.err != nil {
		return nil, f.err
	}
	return json.RawMessage(`{"summary":"Mia had a rough day.","mood_observed":"low","topics":["school"],"concerns":[],"risk_level":"none","risk_flags":[],"suggested_followups":["Ask about school"]}`), nil
}

func (f *fakeSummarizer) setErr(err error) { f.mu.Lock(); f.err = err; f.mu.Unlock() }

// ---- harness ---------------------------------------------------------------

type harness struct {
	t      *testing.T
	pool   *pgxpool.Pool
	q      *store.Queries
	mgr    *Manager
	client *fakeClient
	sum    *fakeSummarizer
	tokens *auth.Tokens
	srv    *httptest.Server
	user   store.User
	member store.FamilyMember
}

func newHarness(t *testing.T, mutate func(*Options)) *harness {
	t.Helper()
	pool := testdb.New(t)
	q := store.New(pool)
	ctx := context.Background()

	u, err := q.CreateUser(ctx, store.CreateUserParams{Email: "p@example.com", PasswordHash: "x", Name: "Pat"})
	if err != nil {
		t.Fatal(err)
	}
	country := "US"
	if u, err = q.UpdateUserProfile(ctx, store.UpdateUserProfileParams{ID: u.ID, Name: u.Name, Country: &country}); err != nil {
		t.Fatal(err)
	}
	m, err := q.CreateFamilyMember(ctx, store.CreateFamilyMemberParams{
		OwnerID: u.ID, Name: "Mia", DateOfBirth: time.Now().AddDate(-9, 0, 0),
		Profile: json.RawMessage(`{"schema_version":1,"is_student":true,"grade":"4th"}`), Interests: json.RawMessage(`{"schema_version":1,"hobbies":["Lego"]}`),
		PsychologicalProfile: json.RawMessage(`{"schema_version":1}`), SocialNeeds: json.RawMessage(`{"schema_version":1}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	h := &harness{t: t, pool: pool, q: q, client: &fakeClient{script: chatty}, sum: &fakeSummarizer{}, tokens: auth.NewTokens("0123456789abcdef0123456789abcdef"), user: u, member: m}
	opts := Options{MaxConcurrent: 50, CheckpointEvery: 100 * time.Millisecond, PingEvery: time.Second, IdleTimeout: 5 * time.Second, SummaryTimeout: 2 * time.Second}
	if mutate != nil {
		mutate(&opts)
	}
	baseCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.mgr = NewManager(baseCtx, Deps{Client: h.client, Store: q, Summarizer: h.sum, Profile: profile.MustLoad(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Opts: opts})
	handler := &Handler{Mgr: h.mgr, Tokens: h.tokens, Loader: DBLoader{Store: q}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	h.srv = httptest.NewServer(handler)
	t.Cleanup(h.srv.Close)
	return h
}

func (h *harness) newCall() store.Call {
	h.t.Helper()
	c, err := h.q.CreateCall(context.Background(), store.CreateCallParams{OwnerID: h.user.ID, FamilyMemberID: h.member.ID, Model: "test"})
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

func (h *harness) ticket(c store.Call) string {
	h.t.Helper()
	tk, err := h.tokens.IssueTicket(h.user.ID, c.ID, h.member.ID, h.user.TokenVersion)
	if err != nil {
		h.t.Fatal(err)
	}
	return tk
}

func (h *harness) dial(c store.Call) *wsClient {
	h.t.Helper()
	return h.dialTicket(h.ticket(c))
}

func (h *harness) dialTicket(ticket string) *wsClient {
	h.t.Helper()
	url := "ws" + strings.TrimPrefix(h.srv.URL, "http") + "/?ticket=" + ticket
	conn, resp, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		h.t.Fatalf("dial: %v (status %d)", err, status)
	}
	return newWSClient(h.t, conn)
}

func (h *harness) call(id uuid.UUID) store.Call {
	h.t.Helper()
	c, err := h.q.GetCall(context.Background(), store.GetCallParams{ID: id, OwnerID: h.user.ID})
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

// ---- websocket test client -------------------------------------------------

type wsMessage struct {
	kind int
	data []byte
	json serverMsg
	err  error
}

type wsClient struct {
	t    *testing.T
	conn *websocket.Conn
	msgs chan wsMessage
	mu   sync.Mutex
	pcm  [][]byte
}

func newWSClient(t *testing.T, conn *websocket.Conn) *wsClient {
	c := &wsClient{t: t, conn: conn, msgs: make(chan wsMessage, 512)}
	go func() {
		for {
			kind, data, err := conn.ReadMessage()
			m := wsMessage{kind: kind, data: data, err: err}
			if err == nil && kind == websocket.TextMessage {
				_ = json.Unmarshal(data, &m.json)
			}
			if err == nil && kind == websocket.BinaryMessage {
				c.mu.Lock()
				c.pcm = append(c.pcm, data)
				c.mu.Unlock()
			}
			c.msgs <- m
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { conn.Close() })
	return c
}

func (c *wsClient) pcmFrames() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.pcm) }

func (c *wsClient) audio(n int) { c.t.Helper(); c.sendBinary(make([]byte, n*2)) }
func (c *wsClient) sendBinary(b []byte) {
	c.t.Helper()
	if err := c.conn.WriteMessage(websocket.BinaryMessage, b); err != nil {
		c.t.Fatalf("write binary: %v", err)
	}
}
func (c *wsClient) sendJSON(v any) {
	c.t.Helper()
	if err := c.conn.WriteJSON(v); err != nil {
		c.t.Fatalf("write json: %v", err)
	}
}

// waitFor reads messages until pred is true, returning that message and everything seen.
func (c *wsClient) waitFor(pred func(wsMessage) bool, d time.Duration) (wsMessage, []wsMessage) {
	c.t.Helper()
	var seen []wsMessage
	deadline := time.After(d)
	for {
		select {
		case m := <-c.msgs:
			seen = append(seen, m)
			if pred(m) {
				return m, seen
			}
			if m.err != nil {
				c.t.Fatalf("connection ended before expected message (seen %d): %v", len(seen), m.err)
			}
		case <-deadline:
			c.t.Fatalf("timed out waiting for message; saw %d messages: %s", len(seen), describe(seen))
		}
	}
}

func describe(ms []wsMessage) string {
	var parts []string
	for _, m := range ms {
		switch {
		case m.err != nil:
			parts = append(parts, "ERR("+m.err.Error()+")")
		case m.kind == websocket.BinaryMessage:
			parts = append(parts, "audio")
		default:
			parts = append(parts, m.json.Type+":"+m.json.State)
		}
	}
	return strings.Join(parts, ", ")
}

func isType(t, state string) func(wsMessage) bool {
	return func(m wsMessage) bool {
		return m.err == nil && m.json.Type == t && (state == "" || m.json.State == state)
	}
}

func (c *wsClient) waitClose(d time.Duration) *websocket.CloseError {
	c.t.Helper()
	deadline := time.After(d)
	for {
		select {
		case m := <-c.msgs:
			if m.err != nil {
				var ce *websocket.CloseError
				if errors.As(m.err, &ce) {
					return ce
				}
				return nil
			}
		case <-deadline:
			c.t.Fatal("timed out waiting for close")
		}
	}
}

func eventually(t *testing.T, d time.Duration, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("condition not met in %v: %s", d, what)
}

// waitSummary waits until the call's summary_status is want (summaries are produced in the background).
func (h *harness) waitSummary(id uuid.UUID, want string) store.Call {
	h.t.Helper()
	var c store.Call
	eventually(h.t, 10*time.Second, func() bool {
		c = h.call(id)
		return c.SummaryStatus == want
	}, "summary_status="+want)
	return c
}

func (f *fakeSummarizer) input() SummaryInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

func (f *fakeSummarizer) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}
