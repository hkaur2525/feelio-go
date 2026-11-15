// Package live runs concurrent voice calls: it bridges a browser WebSocket to a
// Gemini Live session, records a text transcript, and finalises the call.
package live

import (
	"context"
	"errors"
	"time"
)

// AudioMIME is the mime type for audio we send to Gemini (PCM16 mono @ 24 kHz,
// the same rate the model replies with, so the browser uses one sample rate).
const AudioMIME = "audio/pcm;rate=24000"

// ErrSessionClosed is returned by Session.Receive after Close.
var ErrSessionClosed = errors.New("live session closed")

// Event is one thing the model session produced. Exactly one group is set.
type Event struct {
	Audio        []byte // PCM16 24 kHz mono from the model
	InputText    string // transcription fragment of what the speaker said
	OutputText   string // transcription fragment of what the model said
	TurnComplete bool
	Interrupted  bool   // the speaker barged in; drop queued model audio
	ResumeHandle string // latest session-resumption handle
	GoAway       bool   // server will disconnect soon
}

// Session is one live model connection. Implementations must be safe for
// concurrent senders plus one concurrent receiver.
type Session interface {
	SendAudio(pcm []byte) error
	// SendAudioEnd tells the model the speaker has stopped talking, closing
	// their turn so it can reply. Sending more audio afterwards reopens the stream.
	SendAudioEnd() error
	SendText(text string) error
	// Receive blocks for the next event. It returns an error when the connection ends.
	Receive() (Event, error)
	Close() error
}

// ConnectParams configure a new model session.
type ConnectParams struct {
	SystemInstruction string
	// ResumeHandle continues a previous session when non-empty.
	ResumeHandle string
}

// Client opens model sessions. The production implementation wraps the Gemini
// SDK; tests use a fake.
type Client interface {
	Connect(ctx context.Context, p ConnectParams) (Session, error)
}

// Turn is one entry in a call transcript.
type Turn struct {
	Role string    `json:"role"` // "member" or "companion"
	Text string    `json:"text"`
	TS   time.Time `json:"ts"`
}

const (
	RoleMember    = "member"
	RoleCompanion = "companion"
)
