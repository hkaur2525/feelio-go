package live

import (
	"encoding/json"
	"strings"
	"sync"
	"time"
)

// Transcript accumulates transcription fragments into speaker turns. It is safe
// for concurrent use.
//
// Fragments for the same speaker are concatenated; a turn ends when the speaker
// changes, the model finishes its turn, or the speaker is interrupted.
type Transcript struct {
	mu    sync.Mutex
	turns []Turn
	role  string
	buf   strings.Builder
	start time.Time
	now   func() time.Time
}

// NewTranscript returns an empty transcript.
func NewTranscript() *Transcript { return &Transcript{now: time.Now} }

// Load seeds the transcript from previously stored turns (call resume).
func (t *Transcript) Load(raw json.RawMessage) error {
	var turns []Turn
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &turns); err != nil {
			return err
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.turns = turns
	return nil
}

// Add appends a fragment from role. It returns the completed turn if this
// fragment closed the previous speaker's turn.
func (t *Transcript) Add(role, fragment string) (closed *Turn) {
	if fragment == "" {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.role != "" && t.role != role {
		closed = t.flushLocked()
	}
	if t.role == "" {
		t.role, t.start = role, t.now()
	}
	t.buf.WriteString(fragment)
	return closed
}

// EndTurn closes the in-progress turn, returning it (nil if there was none).
func (t *Transcript) EndTurn() *Turn {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.flushLocked()
}

func (t *Transcript) flushLocked() *Turn {
	text := strings.TrimSpace(t.buf.String())
	role, start := t.role, t.start
	t.role = ""
	t.buf.Reset()
	if text == "" || role == "" {
		return nil
	}
	turn := Turn{Role: role, Text: text, TS: start}
	t.turns = append(t.turns, turn)
	return &turn
}

// Snapshot returns all turns including the in-progress one, without closing it.
func (t *Transcript) Snapshot() []Turn {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Turn, len(t.turns), len(t.turns)+1)
	copy(out, t.turns)
	if text := strings.TrimSpace(t.buf.String()); text != "" && t.role != "" {
		out = append(out, Turn{Role: t.role, Text: text, TS: t.start})
	}
	return out
}

// JSON marshals Snapshot (never null: an empty transcript is []).
func (t *Transcript) JSON() json.RawMessage {
	b, err := json.Marshal(t.Snapshot())
	if err != nil {
		return json.RawMessage("[]")
	}
	return b
}

// Len returns the number of turns in the snapshot.
func (t *Transcript) Len() int { return len(t.Snapshot()) }

// Tail renders the last maxChars characters of the conversation as plain text,
// used to re-seed a model session that cannot be resumed.
func Tail(turns []Turn, maxChars int) string {
	var lines []string
	total := 0
	for i := len(turns) - 1; i >= 0; i-- {
		who := "Companion"
		if turns[i].Role == RoleMember {
			who = "Speaker"
		}
		line := who + ": " + turns[i].Text
		if total+len(line) > maxChars && len(lines) > 0 {
			break
		}
		total += len(line)
		lines = append(lines, line)
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return strings.Join(lines, "\n")
}

// loadTurns decodes stored transcript JSON ("" and null decode to no turns).
func loadTurns(raw json.RawMessage, dst *[]Turn) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dst)
}
