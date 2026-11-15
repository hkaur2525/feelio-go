// Package realtime mints short-lived ephemeral tokens for browser WebRTC sessions
// with the OpenAI Realtime API, either OpenAI direct or Azure OpenAI. The browser
// then talks to the provider directly; our long-lived API keys never leave the server.
package realtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/hkaur2525/feelio/internal/config"
)

// SessionSpec is what varies per call.
type SessionSpec struct {
	// Instructions is the full system prompt for this call.
	Instructions string
}

// Secret is what the browser needs to open a WebRTC session.
type Secret struct {
	Token     string    // ephemeral client secret (treat as a password; never log it)
	ExpiresAt time.Time // zero if the provider did not say
	// WebRTCURL is where the browser POSTs its SDP offer (Content-Type application/sdp).
	WebRTCURL string
	// Model is the OpenAI model id, or the Azure deployment name.
	Model string
}

// Minter creates ephemeral tokens. It is an interface so other credentials
// (for example Microsoft Entra ID) can be added without touching callers.
type Minter interface {
	Mint(ctx context.Context, spec SessionSpec) (Secret, error)
	// Provider is config.ProviderOpenAI or config.ProviderAzureOpenAI.
	Provider() string
	// ModelLabel is stored on the call row, e.g. "openai/gpt-realtime-2.1".
	ModelLabel() string
}

// UpstreamError is a failure reported by the provider. Message is safe to log
// (it is the provider's error message, truncated; never the request).
type UpstreamError struct {
	Status  int
	Message string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("realtime provider returned %d: %s", e.Status, e.Message)
}

const (
	mintTimeout     = 15 * time.Second
	maxResponseSize = 1 << 20
)

// New returns the minter for cfg's provider. hc may be nil.
func New(provider string, cfg config.RealtimeConfig, hc *http.Client) (Minter, error) {
	if hc == nil {
		hc = &http.Client{Timeout: mintTimeout}
	}
	switch provider {
	case config.ProviderOpenAI:
		return &minter{
			provider: provider, cfg: cfg, hc: hc,
			secretsURL: cfg.OpenAIBaseURL + "/v1/realtime/client_secrets",
			webrtcURL:  cfg.OpenAIBaseURL + "/v1/realtime/calls",
			setAuth:    func(h http.Header) { h.Set("Authorization", "Bearer "+cfg.OpenAIAPIKey) },
			withExpiry: true,
		}, nil
	case config.ProviderAzureOpenAI:
		return &minter{
			provider: provider, cfg: cfg, hc: hc,
			// GA endpoints: no api-version parameter.
			secretsURL: cfg.AzureEndpoint + "/openai/v1/realtime/client_secrets",
			webrtcURL:  cfg.AzureEndpoint + "/openai/v1/realtime/calls?webrtcfilter=on",
			setAuth:    func(h http.Header) { h.Set("api-key", cfg.AzureAPIKey) },
		}, nil
	}
	return nil, fmt.Errorf("realtime: unsupported provider %q", provider)
}

type minter struct {
	provider   string
	cfg        config.RealtimeConfig
	hc         *http.Client
	secretsURL string
	webrtcURL  string
	setAuth    func(http.Header)
	// withExpiry sends expires_after (documented for OpenAI; not sent to Azure).
	withExpiry bool
}

func (m *minter) Provider() string   { return m.provider }
func (m *minter) ModelLabel() string { return m.provider + "/" + m.cfg.Model }

type sessionBody struct {
	Type         string       `json:"type"`
	Model        string       `json:"model"`
	Instructions string       `json:"instructions"`
	Audio        audioSection `json:"audio"`
}

type audioSection struct {
	Input  audioInput  `json:"input"`
	Output audioOutput `json:"output"`
}

type audioInput struct {
	Transcription *transcription `json:"transcription,omitempty"`
	TurnDetection *turnDetection `json:"turn_detection,omitempty"`
}

type transcription struct {
	Model string `json:"model"`
}

type turnDetection struct {
	Type string `json:"type"`
}

type audioOutput struct {
	Voice string `json:"voice"`
}

type expiresAfter struct {
	Anchor  string `json:"anchor"`
	Seconds int    `json:"seconds"`
}

func (m *minter) body(spec SessionSpec) ([]byte, error) {
	in := audioInput{TurnDetection: &turnDetection{Type: "semantic_vad"}}
	if m.cfg.TranscribeModel != "" {
		in.Transcription = &transcription{Model: m.cfg.TranscribeModel}
	}
	req := struct {
		ExpiresAfter *expiresAfter `json:"expires_after,omitempty"`
		Session      sessionBody   `json:"session"`
	}{
		Session: sessionBody{
			Type: "realtime", Model: m.cfg.Model, Instructions: spec.Instructions,
			Audio: audioSection{Input: in, Output: audioOutput{Voice: m.cfg.Voice}},
		},
	}
	if m.withExpiry {
		req.ExpiresAfter = &expiresAfter{Anchor: "created_at", Seconds: int(m.cfg.SecretTTL.Seconds())}
	}
	return json.Marshal(req)
}

func (m *minter) Mint(ctx context.Context, spec SessionSpec) (Secret, error) {
	payload, err := m.body(spec)
	if err != nil {
		return Secret{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, mintTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.secretsURL, bytes.NewReader(payload))
	if err != nil {
		return Secret{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	m.setAuth(req.Header)

	resp, err := m.hc.Do(req)
	if err != nil {
		// net/http errors include the URL but never headers or the body.
		return Secret{}, fmt.Errorf("realtime mint request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return Secret{}, fmt.Errorf("read realtime mint response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Secret{}, &UpstreamError{Status: resp.StatusCode, Message: upstreamMessage(raw)}
	}
	var out struct {
		Value     string `json:"value"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Secret{}, errors.New("realtime mint: unreadable response")
	}
	if out.Value == "" {
		return Secret{}, errors.New("realtime mint: response had no token")
	}
	s := Secret{Token: out.Value, WebRTCURL: m.webrtcURL, Model: m.cfg.Model}
	if out.ExpiresAt > 0 {
		s.ExpiresAt = time.Unix(out.ExpiresAt, 0)
	}
	return s, nil
}

// upstreamMessage extracts error.message from a provider error body, truncated.
func upstreamMessage(raw []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := ""
	if json.Unmarshal(raw, &e) == nil {
		msg = e.Error.Message
	}
	msg = strings.Join(strings.Fields(msg), " ")
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	return msg
}
