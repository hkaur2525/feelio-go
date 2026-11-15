package live

import (
	"encoding/binary"
	"math"
	"time"
)

// Gemini's own voice activity detection closes a speaker's turn after it hears
// a stretch of silence. In a room with background noise, or with the
// companion's voice leaking into the mic, it can fail to hear that silence and
// the turn stays open: no reply, no captions, until the speaker talks again.
//
// endpointer is a second, independent detector that runs on the mic audio the
// server already receives. When the speaker has clearly stopped talking it
// tells the session to send an explicit end-of-audio signal ("hybrid VAD" in
// Google's terms), which closes the turn whatever the noise is doing. Gemini's
// own detection stays on and still handles the normal case.

const (
	epSampleRate = 24000 // matches AudioMIME

	// A frame counts as speech when its RMS (int16 scale) is above
	// max(epMinRMS, noise floor * epFloorRatio), capped at epMaxRMS so a very
	// noisy room cannot make speech undetectable.
	epMinRMS      = 300.0
	epMaxRMS      = 3000.0
	epFloorRatio  = 3.0
	epHysteresis  = 0.7 // once speaking, quieter sound still counts as speech
	epFloorFrames = 75  // noise floor = quietest frame in the last ~3 s (at 40 ms frames)

	epStartMs        = 120 // continuous speech needed to begin an utterance (ignores clicks)
	epMinUtteranceMs = 250 // shorter sounds (a cough, a bump) are not signalled
)

type epEvent int

const (
	epNone    epEvent = iota
	epStarted         // the speaker began talking
	epEnded           // the speaker has been quiet long enough: close their turn
)

// endpointer is not safe for concurrent use; the session's mic reader owns it.
type endpointer struct {
	silenceMs float64 // trailing quiet that ends an utterance

	frames [epFloorFrames]float64 // recent per-frame RMS, ring buffer
	n, pos int

	speaking bool
	loudMs   float64 // consecutive speech while not yet speaking
	voicedMs float64 // speech in the current utterance
	quietMs  float64 // consecutive quiet while speaking
}

func newEndpointer(silence time.Duration) *endpointer {
	return &endpointer{silenceMs: float64(silence) / float64(time.Millisecond)}
}

// Feed processes one chunk of PCM16 little-endian mono audio. hold should be
// true while the companion's own voice is playing: a new utterance is not
// started then, so echo of the companion is not mistaken for the speaker. An
// utterance already under way (the speaker talking over the companion) carries on.
func (e *endpointer) Feed(pcm []byte, hold bool) epEvent {
	samples := len(pcm) / 2
	if samples == 0 {
		return epNone
	}
	var sum float64
	for i := 0; i < samples; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(pcm[2*i:])))
		sum += v * v
	}
	rms := math.Sqrt(sum / float64(samples))
	ms := float64(samples) * 1000 / epSampleRate

	thr := math.Min(math.Max(epMinRMS, e.pushFloor(rms)*epFloorRatio), epMaxRMS)
	if e.speaking {
		thr *= epHysteresis
	}
	loud := rms >= thr

	if !e.speaking {
		if hold || !loud {
			e.loudMs = 0
			return epNone
		}
		e.loudMs += ms
		if e.loudMs < epStartMs {
			return epNone
		}
		e.speaking, e.voicedMs, e.quietMs = true, e.loudMs, 0
		return epStarted
	}

	if loud {
		e.voicedMs += ms
		e.quietMs = 0
		return epNone
	}
	e.quietMs += ms
	if e.quietMs < e.silenceMs {
		return epNone
	}
	e.speaking, e.loudMs = false, 0
	if e.voicedMs < epMinUtteranceMs {
		return epNone
	}
	return epEnded
}

// pushFloor records a frame and returns the noise floor: the quietest of the
// recent frames. It follows a drop in background noise immediately and a rise
// within a few seconds.
func (e *endpointer) pushFloor(rms float64) float64 {
	e.frames[e.pos] = rms
	e.pos = (e.pos + 1) % epFloorFrames
	if e.n < epFloorFrames {
		e.n++
	}
	lo := e.frames[0]
	for _, v := range e.frames[:e.n] {
		if v < lo {
			lo = v
		}
	}
	return lo
}
