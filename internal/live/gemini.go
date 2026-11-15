package live

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"google.golang.org/genai"
)

// GeminiClient connects to the Gemini Live API with the server-side API key.
type GeminiClient struct {
	client *genai.Client
	model  string
	voice  string
}

// NewGeminiClient builds a Live client. apiKey is the long-lived Gemini API key
// (it never leaves the server). voice is a prebuilt voice name, e.g. "Aoede".
func NewGeminiClient(ctx context.Context, apiKey, model, voice string) (*GeminiClient, error) {
	c, err := genai.NewClient(ctx, &genai.ClientConfig{APIKey: apiKey, Backend: genai.BackendGeminiAPI})
	if err != nil {
		return nil, fmt.Errorf("create genai client: %w", err)
	}
	return &GeminiClient{client: c, model: model, voice: voice}, nil
}

// Connect opens a session with transcription, resumption and context compression enabled.
func (g *GeminiClient) Connect(ctx context.Context, p ConnectParams) (Session, error) {
	cfg := &genai.LiveConnectConfig{
		ResponseModalities: []genai.Modality{genai.ModalityAudio},
		SystemInstruction:  genai.NewContentFromText(p.SystemInstruction, genai.RoleUser),
		// Text transcripts are what we store; audio is never persisted.
		InputAudioTranscription:  &genai.AudioTranscriptionConfig{},
		OutputAudioTranscription: &genai.AudioTranscriptionConfig{},
		SessionResumption:        &genai.SessionResumptionConfig{Handle: p.ResumeHandle},
		ContextWindowCompression: &genai.ContextWindowCompressionConfig{SlidingWindow: &genai.SlidingWindow{}},
	}
	if g.voice != "" {
		cfg.SpeechConfig = &genai.SpeechConfig{VoiceConfig: &genai.VoiceConfig{
			PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{VoiceName: g.voice},
		}}
	}
	s, err := g.client.Live.Connect(ctx, g.model, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect to gemini live: %w", err)
	}
	return &geminiSession{s: s}, nil
}

type geminiSession struct {
	s *genai.Session
	// sendMu serialises writes: the SDK writes straight to a WebSocket, which
	// allows only one writer, and audio and cues are sent from different goroutines.
	sendMu sync.Mutex
}

func (g *geminiSession) SendAudio(pcm []byte) error {
	g.sendMu.Lock()
	defer g.sendMu.Unlock()
	return g.s.SendRealtimeInput(genai.LiveRealtimeInput{Audio: &genai.Blob{Data: pcm, MIMEType: AudioMIME}})
}

func (g *geminiSession) SendAudioEnd() error {
	g.sendMu.Lock()
	defer g.sendMu.Unlock()
	return g.s.SendRealtimeInput(genai.LiveRealtimeInput{AudioStreamEnd: true})
}

func (g *geminiSession) SendText(text string) error {
	g.sendMu.Lock()
	defer g.sendMu.Unlock()
	return g.s.SendRealtimeInput(genai.LiveRealtimeInput{Text: text})
}

func (g *geminiSession) Close() error { return g.s.Close() }

// Receive returns the next event, skipping server messages that carry nothing we use.
func (g *geminiSession) Receive() (Event, error) {
	for {
		msg, err := g.s.Receive()
		if err != nil {
			return Event{}, err
		}
		if ev, ok := convert(msg); ok {
			return ev, nil
		}
	}
}

// convert flattens a server message into one Event. A single message can carry
// several kinds of information (e.g. audio plus a transcription fragment); every
// field is preserved and the consumer handles each one that is set.
func convert(msg *genai.LiveServerMessage) (Event, bool) {
	var ev Event
	var any bool

	if u := msg.SessionResumptionUpdate; u != nil && u.Resumable && u.NewHandle != "" {
		ev.ResumeHandle, any = u.NewHandle, true
	}
	if msg.GoAway != nil {
		ev.GoAway, any = true, true
	}
	if sc := msg.ServerContent; sc != nil {
		if sc.ModelTurn != nil {
			var audio []byte
			for _, p := range sc.ModelTurn.Parts {
				// Skip thought parts; only audio is forwarded to the browser.
				if p == nil || p.Thought || p.InlineData == nil || !strings.HasPrefix(p.InlineData.MIMEType, "audio/pcm") {
					continue
				}
				audio = append(audio, p.InlineData.Data...)
			}
			if len(audio) > 0 {
				ev.Audio, any = audio, true
			}
		}
		if t := sc.InputTranscription; t != nil && t.Text != "" {
			ev.InputText, any = t.Text, true
		}
		if t := sc.OutputTranscription; t != nil && t.Text != "" {
			ev.OutputText, any = t.Text, true
		}
		if sc.Interrupted {
			ev.Interrupted, any = true, true
		}
		if sc.TurnComplete {
			ev.TurnComplete, any = true, true
		}
	}
	return ev, any
}
