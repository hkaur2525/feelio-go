package live

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

type endReason int32

const (
	reasonNone       endReason = iota
	reasonClientEnd            // the speaker pressed End
	reasonMaxLength            // hit the per-call time cap
	reasonClientGone           // browser disconnected or went silent: leave the call resumable
	reasonShutdown             // this instance is stopping (SIGTERM)
	reasonTakeover             // the same call reconnected, possibly through another socket
	reasonModelFail            // the model connection could not be recovered
)

// Custom WebSocket close code: a newer connection took over this call.
const closeTakeover = 4001

// serverMsg is a JSON control message to the browser. Audio travels as binary frames.
type serverMsg struct {
	Type    string          `json:"type"` // status | caption | interrupted | turn_complete | ended | error
	State   string          `json:"state,omitempty"`
	Role    string          `json:"role,omitempty"`
	Text    string          `json:"text,omitempty"`
	Status  string          `json:"status,omitempty"`
	Code    string          `json:"code,omitempty"`
	Message string          `json:"message,omitempty"`
	Summary json.RawMessage `json:"summary,omitempty"`
	CallID  string          `json:"call_id,omitempty"`
}

type frame struct {
	kind int // websocket.TextMessage or websocket.BinaryMessage
	data []byte
}

// modelHolder lets the receiver swap the model session (resume) while the
// browser reader keeps sending audio.
type modelHolder struct {
	mu sync.RWMutex
	s  Session
}

func (h *modelHolder) get() Session {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.s
}

func (h *modelHolder) swap(s Session) {
	h.mu.Lock()
	old := h.s
	h.s = s
	h.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

type session struct {
	m    *Manager
	info CallInfo
	ws   *websocket.Conn

	ctx    context.Context
	cancel context.CancelFunc
	reason atomic.Int32
	done   chan struct{}

	tr     *Transcript
	handle atomic.Value // string
	model  modelHolder
	out    chan frame
	quiet  *quietWatch
	ep     *endpointer // nil when end-of-speech signalling is disabled
}

// stop records why the call is ending (first reason wins) and cancels it.
func (s *session) stop(r endReason) {
	s.reason.CompareAndSwap(int32(reasonNone), int32(r))
	s.cancel()
}

func (s *session) endReason() endReason { return endReason(s.reason.Load()) }

func (s *session) resumeHandle() string {
	h, _ := s.handle.Load().(string)
	return h
}

func (s *session) send(f frame, final bool) {
	var abort <-chan struct{}
	if !final {
		abort = s.ctx.Done()
	}
	select {
	case s.out <- f:
	case <-abort:
	case <-time.After(5 * time.Second):
		// The browser isn't draining; don't let one slow client hold resources.
		if !final {
			s.stop(reasonClientGone)
		}
	}
}

func (s *session) sendJSON(v serverMsg, final bool) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.send(frame{kind: websocket.TextMessage, data: b}, final)
}

// Serve runs one call over an already-upgraded WebSocket until it ends. It owns
// ws and closes it. If the same call is already active on this instance (the
// browser reconnected), the older connection is taken over.
func (m *Manager) Serve(ws *websocket.Conn, info CallInfo) {
	m.wg.Add(1)
	defer m.wg.Done()

	ctx, cancel := context.WithCancel(m.baseCtx)
	s := &session{
		m: m, info: info, ws: ws, ctx: ctx, cancel: cancel,
		done: make(chan struct{}), tr: NewTranscript(), out: make(chan frame, 128),
		quiet: newQuietWatch(time.Now()),
	}
	if m.Opts.EndOfSpeechSilence > 0 {
		s.ep = newEndpointer(m.Opts.EndOfSpeechSilence)
	}
	s.handle.Store(info.ResumeHandle)
	defer cancel()

	m.mu.Lock()
	old := m.active[info.CallID]
	m.active[info.CallID] = s
	m.mu.Unlock()
	if old != nil {
		old.stop(reasonTakeover)
		select {
		case <-old.done:
		case <-time.After(5 * time.Second):
		}
	}
	defer func() {
		m.mu.Lock()
		if m.active[info.CallID] == s {
			delete(m.active, info.CallID)
		}
		m.mu.Unlock()
		close(s.done)
	}()

	s.run()
}

func (s *session) run() {
	m := s.m
	log := m.Log.With("call_id", s.info.CallID.String())

	if err := s.tr.Load(s.info.Transcript); err != nil {
		log.Error("stored transcript is unreadable; starting empty", "error", err)
	}

	writerDone := make(chan struct{})
	go s.writeLoop(writerDone)
	finishWriter := func() {
		close(s.out)
		<-writerDone
	}

	s.sendJSON(serverMsg{Type: "status", State: "connecting", CallID: s.info.CallID.String()}, false)
	fresh, err := s.connectModel()
	if err != nil {
		log.Error("model connect failed", "error", err)
		s.sendJSON(serverMsg{Type: "error", Code: "model_unavailable", Message: "The companion couldn't connect. Please try again."}, true)
		s.stop(reasonModelFail)
		s.checkpoint()
		finishWriter()
		return
	}
	if fresh && s.tr.Len() == 0 {
		// The Live model won't speak first on its own.
		if err := s.model.get().SendText(OpeningCue(s.info.MemberName)); err != nil {
			log.Warn("could not send opening cue", "error", err)
		}
	}
	s.sendJSON(serverMsg{Type: "status", State: "ready"}, false)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); s.readLoop() }()
	go func() { defer wg.Done(); s.recvLoop() }()

	// Supervise: periodic checkpoints and the hard duration cap.
	ckpt := time.NewTicker(m.Opts.CheckpointEvery)
	remaining := m.Opts.MaxCallDuration - time.Since(s.info.StartedAt)
	if remaining < m.Opts.MinRemaining {
		remaining = m.Opts.MinRemaining // never cut a resumed call off immediately
	}
	maxTimer := time.NewTimer(remaining)
	var quietC <-chan time.Time
	if m.Opts.QuietAfter > 0 {
		quietTick := time.NewTicker(time.Second)
		defer quietTick.Stop()
		quietC = quietTick.C
	}
supervise:
	for {
		select {
		case <-s.ctx.Done():
			break supervise
		case <-ckpt.C:
			s.checkpoint()
		case <-maxTimer.C:
			s.stop(reasonMaxLength)
		case now := <-quietC:
			s.checkQuiet(now)
		}
	}
	ckpt.Stop()
	maxTimer.Stop()

	// Unblock both loops and wait for them.
	if cur := s.model.get(); cur != nil {
		_ = cur.Close()
	}
	_ = s.ws.SetReadDeadline(time.Now())
	wg.Wait()
	if cur := s.model.get(); cur != nil {
		_ = cur.Close() // catches a session swapped in during shutdown
	}

	switch r := s.endReason(); r {
	case reasonClientEnd, reasonMaxLength:
		s.finalize()
	default:
		// Leave the call in progress and resumable; the stale sweeper finalises it
		// if the browser never comes back.
		s.checkpoint()
		if r == reasonModelFail {
			s.sendJSON(serverMsg{Type: "error", Code: "model_lost", Message: "The connection to the companion was lost."}, true)
		}
		log.Info("call suspended", "reason", int32(r))
	}
	finishWriter()
}

// connectModel opens the first model session. It reports whether the session is
// fresh (not resumed from a handle), in which case the model has no memory of
// the conversation beyond what the prompt carries.
func (s *session) connectModel() (fresh bool, err error) {
	handle := s.resumeHandle()
	if handle != "" {
		sess, err := s.m.Client.Connect(s.ctx, ConnectParams{SystemInstruction: s.prompt(nil), ResumeHandle: handle})
		if err == nil {
			s.model.swap(sess)
			return false, nil
		}
		s.m.Log.Warn("resume handle rejected; starting a fresh model session", "call_id", s.info.CallID.String(), "error", err)
		s.handle.Store("")
	}
	sess, err := s.m.Client.Connect(s.ctx, ConnectParams{SystemInstruction: s.prompt(s.tr.Snapshot())})
	if err != nil {
		return false, err
	}
	s.model.swap(sess)
	return true, nil
}

// signalEndOfSpeech tells the model the speaker has finished, for when its own
// voice detection did not close the turn. If the model has already started
// answering, its detection worked and there is nothing to do.
func (s *session) signalEndOfSpeech(spokeAt time.Time) {
	callID := s.info.CallID.String()
	if s.quiet.respondedSince(spokeAt) {
		s.m.Log.Debug("end of speech: model already replying", "call_id", callID)
		return
	}
	cur := s.model.get()
	if cur == nil {
		return
	}
	if err := cur.SendAudioEnd(); err != nil {
		s.m.Log.Debug("end of speech signal failed", "call_id", callID, "error", err)
		return
	}
	s.m.Log.Info("end of speech signalled", "call_id", callID, "after_ms", time.Since(spokeAt).Milliseconds())
}

// checkQuiet cues the companion to re-engage when the conversation has stalled.
// The cue is an instruction to the model, so like the opening cue it is not
// stored in the transcript.
func (s *session) checkQuiet(now time.Time) {
	kind, n := s.quiet.due(now, s.m.Opts.QuietAfter, s.m.Opts.MaxQuietCues)
	var cue string
	switch kind {
	case cueQuiet:
		cue = QuietCue(s.info.MemberName, n)
	case cueUnanswered:
		cue = UnansweredCue(s.info.MemberName)
	default:
		return
	}
	cur := s.model.get()
	if cur == nil {
		return
	}
	if err := cur.SendText(cue); err != nil {
		s.m.Log.Debug("quiet cue failed", "call_id", s.info.CallID.String(), "error", err)
		return
	}
	s.m.Log.Info("quiet cue sent", "call_id", s.info.CallID.String(), "unanswered", kind == cueUnanswered, "n", n)
}

func (s *session) prompt(prior []Turn) string {
	return BuildSystemInstruction(s.m.Profile, PromptInput{
		Name: s.info.MemberName, Age: s.info.MemberAge, Country: s.info.Country,
		Profile: s.info.Profile, Interests: s.info.Interests, Psychological: s.info.Psychological, Needs: s.info.Needs,
		Memory: s.info.Memory,
		Prior:  prior,
	})
}

// readLoop forwards the browser's audio to the model and handles control messages.
func (s *session) readLoop() {
	ws := s.ws
	ws.SetReadLimit(64 * 1024)
	idle := s.m.Opts.IdleTimeout
	_ = ws.SetReadDeadline(time.Now().Add(idle))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(idle)) })

	var spokeAt time.Time // when the current utterance began, per the endpointer
	for {
		kind, data, err := ws.ReadMessage()
		if err != nil {
			if s.ctx.Err() == nil {
				s.stop(reasonClientGone)
			}
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(idle))

		switch kind {
		case websocket.BinaryMessage:
			// PCM16 mono 24 kHz. Reject odd lengths (not whole samples).
			if len(data) == 0 || len(data)%2 != 0 {
				continue
			}
			now := time.Now()
			s.quiet.mic(now)
			if cur := s.model.get(); cur != nil {
				if err := cur.SendAudio(data); err != nil {
					// Expected briefly while the model session is being resumed.
					s.m.Log.Debug("send audio failed", "call_id", s.info.CallID.String(), "error", err)
				}
			}
			// After the audio, so the end signal always follows the speaker's last frame.
			if s.ep != nil {
				switch s.ep.Feed(data, s.quiet.playing(now)) {
				case epStarted:
					spokeAt = now
				case epEnded:
					s.signalEndOfSpeech(spokeAt)
				}
			}
		case websocket.TextMessage:
			var msg struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			if msg.Type == "end" {
				s.stop(reasonClientEnd)
				return
			}
		}
	}
}

// recvLoop turns model events into audio frames, captions and transcript turns.
func (s *session) recvLoop() {
	for {
		cur := s.model.get()
		ev, err := cur.Receive()
		if err != nil {
			if s.ctx.Err() != nil {
				return
			}
			s.m.Log.Warn("model receive failed", "call_id", s.info.CallID.String(), "error", err)
			if !s.reconnectModel() {
				s.stop(reasonModelFail)
				return
			}
			continue
		}
		s.handleEvent(ev)
	}
}

func (s *session) handleEvent(ev Event) {
	if ev.ResumeHandle != "" {
		s.handle.Store(ev.ResumeHandle)
	}
	if ev.GoAway {
		s.m.Log.Info("model will disconnect soon", "call_id", s.info.CallID.String())
	}
	now := time.Now()
	if len(ev.Audio) > 0 {
		s.quiet.companionAudio(now, len(ev.Audio))
		s.send(frame{kind: websocket.BinaryMessage, data: ev.Audio}, false)
	}
	if ev.InputText != "" {
		s.quiet.member(now)
		s.tr.Add(RoleMember, ev.InputText)
		s.sendJSON(serverMsg{Type: "caption", Role: RoleMember, Text: ev.InputText}, false)
	}
	if ev.OutputText != "" {
		s.quiet.companionText(now)
		s.tr.Add(RoleCompanion, ev.OutputText)
		s.sendJSON(serverMsg{Type: "caption", Role: RoleCompanion, Text: ev.OutputText}, false)
	}
	if ev.Interrupted {
		s.quiet.interrupted(now)
		s.tr.EndTurn()
		s.sendJSON(serverMsg{Type: "interrupted"}, false)
	}
	if ev.TurnComplete {
		s.tr.EndTurn()
		s.sendJSON(serverMsg{Type: "turn_complete"}, false)
	}
}

// reconnectModel re-establishes the model session after a drop, resuming from
// the latest handle, or re-seeding from the transcript if there is none.
func (s *session) reconnectModel() bool {
	s.sendJSON(serverMsg{Type: "status", State: "reconnecting"}, false)
	for attempt := 1; attempt <= s.m.Opts.ResumeAttempts; attempt++ {
		select {
		case <-s.ctx.Done():
			return false
		case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
		}
		handle := s.resumeHandle()
		var prior []Turn
		if handle == "" {
			s.tr.EndTurn()
			prior = s.tr.Snapshot()
		}
		sess, err := s.m.Client.Connect(s.ctx, ConnectParams{SystemInstruction: s.prompt(prior), ResumeHandle: handle})
		if err != nil {
			s.m.Log.Warn("model reconnect failed", "call_id", s.info.CallID.String(), "attempt", attempt, "error", err)
			if handle != "" && attempt == s.m.Opts.ResumeAttempts-1 {
				s.handle.Store("") // last resort next time: a fresh session seeded from the transcript
			}
			continue
		}
		if s.ctx.Err() != nil { // the call ended while we were connecting
			_ = sess.Close()
			return false
		}
		s.model.swap(sess)
		s.sendJSON(serverMsg{Type: "status", State: "ready"}, false)
		return true
	}
	return false
}

func (s *session) checkpoint() {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.m.baseCtx), 5*time.Second)
	defer cancel()
	h := s.resumeHandle()
	var hp *string
	if h != "" {
		hp = &h
	}
	if err := s.m.Store.CheckpointCall(ctx, checkpointParams(s.info, s.tr.JSON(), hp)); err != nil {
		s.m.Log.Error("checkpoint failed", "call_id", s.info.CallID.String(), "error", err)
	}
}

func (s *session) finalize() {
	s.tr.EndTurn()
	f := Finish{
		CallID: s.info.CallID, StartedAt: s.info.StartedAt, EndedAt: time.Now(),
		Turns: s.tr.Snapshot(), MemberName: s.info.MemberName, MemberAge: s.info.MemberAge, Country: s.info.Country,
	}
	res, err := s.m.Finalize(s.m.baseCtx, f)

	callID := s.info.CallID.String()
	switch {
	case errors.Is(err, errAlreadyFinished):
		s.sendJSON(serverMsg{Type: "ended", Status: "completed", CallID: callID}, true)
	case err != nil:
		s.m.Log.Error("finalize failed", "call_id", callID, "error", err)
		s.sendJSON(serverMsg{Type: "error", Code: "finalize_failed", Message: "We couldn't save the end of the call."}, true)
	default:
		// Tell the browser right away; the summary is produced in the background.
		s.sendJSON(serverMsg{Type: "ended", Status: res.Status, CallID: callID}, true)
		if res.Status == statusCompleted {
			s.m.StartSummary(f)
		}
	}
}

// writeLoop is the only goroutine that writes to the WebSocket.
func (s *session) writeLoop(done chan<- struct{}) {
	defer close(done)
	ping := time.NewTicker(s.m.Opts.PingEvery)
	defer ping.Stop()
	failed := false

	for {
		select {
		case f, ok := <-s.out:
			if !ok {
				s.writeClose()
				return
			}
			if failed {
				continue // keep draining so senders never block on a dead socket
			}
			_ = s.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := s.ws.WriteMessage(f.kind, f.data); err != nil {
				failed = true
				s.stop(reasonClientGone)
			}
		case <-ping.C:
			if !failed {
				if err := s.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
					failed = true
					s.stop(reasonClientGone)
				}
			}
		}
	}
}

func (s *session) writeClose() {
	code, text := websocket.CloseNormalClosure, "call ended"
	switch s.endReason() {
	case reasonShutdown:
		code, text = websocket.CloseServiceRestart, "server restarting, reconnect"
	case reasonTakeover:
		code, text = closeTakeover, "call opened elsewhere"
	case reasonModelFail:
		code, text = websocket.CloseInternalServerErr, "companion unavailable"
	case reasonClientGone:
		code, text = websocket.CloseGoingAway, "going away"
	}
	_ = s.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, text), time.Now().Add(2*time.Second))
	_ = s.ws.Close()
}
