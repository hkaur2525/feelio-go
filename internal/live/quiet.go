package live

import (
	"sync"
	"sync/atomic"
	"time"
)

// The Live model only speaks in response to input, so if a shy child doesn't
// answer (or the model chooses not to reply to a short answer) the call goes
// silent indefinitely. quietWatch notices that and tells the session when to
// cue the companion to re-engage.

// Defaults shared by the Gemini session (Options) and the browser-run WebRTC
// providers (sent to the browser with the call start).
const (
	// DefaultQuietAfter is how long the call may stay silent before the companion re-engages.
	DefaultQuietAfter = 12 * time.Second
	// DefaultMaxQuietCues caps cues per silence; the count resets when the speaker talks.
	DefaultMaxQuietCues = 3
)

// micGrace is how recently browser audio must have arrived for the speaker to
// count as listening. The browser streams continuously and stops while muted.
const micGrace = 2 * time.Second

// pcmBytesPerSecond is the model's output rate: PCM16 mono at 24 kHz.
const pcmBytesPerSecond = 24000 * 2

type cueKind int

const (
	cueNone       cueKind = iota
	cueQuiet              // nobody has spoken since the companion's last reply
	cueUnanswered         // the speaker spoke and the companion didn't reply
)

type quietWatch struct {
	micAt atomic.Int64 // unix nanos of the last browser audio frame

	mu sync.Mutex
	// last is when the conversation last had activity. Companion audio pushes it
	// to the estimated end of playback, because the model sends audio faster
	// than the browser plays it.
	last       time.Time
	unanswered bool // the speaker talked after the companion finished
	cues       int  // cues of any kind sent since the speaker last talked (capped)
	quietN     int  // quiet cues sent since the speaker last talked (picks the wording)

	respondedAt time.Time // when the model last sent audio or speech text
}

// playing reports whether the companion's last audio is still expected to be
// playing in the browser.
func (q *quietWatch) playing(now time.Time) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.last.After(now)
}

// respondedSince reports whether the model has started a reply at or after t.
func (q *quietWatch) respondedSince(t time.Time) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return !q.respondedAt.Before(t)
}

func newQuietWatch(now time.Time) *quietWatch {
	return &quietWatch{last: now}
}

func (q *quietWatch) mic(now time.Time) { q.micAt.Store(now.UnixNano()) }

func (q *quietWatch) member(now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	// A transcription fragment can land while the companion's reply is still
	// playing; that speech is already being answered.
	if !now.Before(q.last) {
		q.unanswered = true
		q.last = now
	}
	q.cues, q.quietN = 0, 0
}

func (q *quietWatch) companionAudio(now time.Time, n int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.last.Before(now) {
		q.last = now
	}
	q.last = q.last.Add(time.Duration(n) * time.Second / pcmBytesPerSecond)
	q.unanswered = false
	q.respondedAt = now
}

func (q *quietWatch) companionText(now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.last.Before(now) {
		q.last = now
	}
	q.unanswered = false
	q.respondedAt = now
}

// interrupted: the speaker barged in, so queued companion audio was dropped.
func (q *quietWatch) interrupted(now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.last = now
}

// due reports whether a cue should be sent now and of which kind. For quiet
// cues n is how many were already sent in this silence. It records the cue as sent.
func (q *quietWatch) due(now time.Time, after time.Duration, maxCues int) (cueKind, int) {
	if now.Sub(time.Unix(0, q.micAt.Load())) > micGrace {
		return cueNone, 0 // muted, or not streaming yet
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if now.Sub(q.last) < after || q.cues >= maxCues {
		return cueNone, 0
	}
	q.cues++
	q.last = now // give the companion time to respond before the next cue
	if q.unanswered {
		return cueUnanswered, 0
	}
	n := q.quietN
	q.quietN++
	return cueQuiet, n
}
