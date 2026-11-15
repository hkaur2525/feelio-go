package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Live providers selectable with LIVE_PROVIDER. ProviderAzureOpenAI ("azure_openai")
// is shared with the KG providers in kg.go.
const (
	ProviderGemini = "gemini" // server-side WebSocket bridge to Gemini Live (default)
	ProviderOpenAI = "openai" // browser WebRTC straight to OpenAI Realtime
)

// RealtimeConfig configures the WebRTC providers (openai, azure_openai).
type RealtimeConfig struct {
	// Model is the OpenAI model id, or the Azure *deployment name* for azure_openai.
	Model string
	Voice string
	// TranscribeModel transcribes the *speaker's* audio. The realtime model returns
	// a transcript of its own speech, but not of the input: that needs this separate
	// model, which is on by default. "off" turns it off (the stored transcript then
	// has the companion's lines only).
	TranscribeModel string
	// SecretTTL is how long a minted ephemeral token may be used to start a connection.
	SecretTTL time.Duration

	OpenAIAPIKey  string
	OpenAIBaseURL string // default https://api.openai.com

	// AzureEndpoint is https://{resource}.openai.azure.com (no trailing slash).
	AzureEndpoint string
	AzureAPIKey   string
}

var azureResourceRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,62}$`)

// DefaultTranscribeModel transcribes the speaker when REALTIME_TRANSCRIBE_MODEL is unset.
const DefaultTranscribeModel = "gpt-4o-mini-transcribe"

// transcribeModel maps REALTIME_TRANSCRIBE_MODEL: unset means the default (on), "off" or "none" means no transcriber.
func transcribeModel(v string) string {
	switch v = strings.TrimSpace(v); strings.ToLower(v) {
	case "":
		return DefaultTranscribeModel
	case "off", "none":
		return ""
	}
	return v
}

// ActiveVoice is the voice the configured provider speaks with: LIVE_VOICE for
// Gemini, REALTIME_VOICE for openai / azure_openai. They use different voice
// names, so they are separate settings.
func (c *Config) ActiveVoice() string {
	if c.IsRealtime() {
		return c.Realtime.Voice
	}
	return c.LiveVoice
}

// IsRealtime reports whether calls run over browser WebRTC instead of the Gemini WebSocket.
func (c *Config) IsRealtime() bool {
	return c.LiveProvider == ProviderOpenAI || c.LiveProvider == ProviderAzureOpenAI
}

// RealtimeOrigin returns the origin the browser connects to (for the CSP), or "".
func (c *Config) RealtimeOrigin() string {
	switch c.LiveProvider {
	case ProviderOpenAI:
		return c.Realtime.OpenAIBaseURL
	case ProviderAzureOpenAI:
		return c.Realtime.AzureEndpoint
	}
	return ""
}

// loadRealtime reads provider settings and validates those needed by provider.
func loadRealtime(getenv Getenv, provider string, errs *[]error) RealtimeConfig {
	r := RealtimeConfig{
		Model:           orDefault(getenv("REALTIME_MODEL"), "gpt-realtime-2.1"),
		Voice:           strings.ToLower(strings.TrimSpace(orDefault(getenv("REALTIME_VOICE"), "marin"))),
		TranscribeModel: transcribeModel(getenv("REALTIME_TRANSCRIBE_MODEL")),
		SecretTTL:       2 * time.Minute,
		OpenAIAPIKey:    getenv("OPENAI_API_KEY"),
		OpenAIBaseURL:   strings.TrimRight(orDefault(getenv("OPENAI_BASE_URL"), "https://api.openai.com"), "/"),
		AzureAPIKey:     getenv("AZURE_OPENAI_API_KEY"),
	}
	// Azure: a full endpoint, or just the resource name.
	if ep := strings.TrimRight(getenv("AZURE_OPENAI_ENDPOINT"), "/"); ep != "" {
		r.AzureEndpoint = ep
	} else if res := getenv("AZURE_OPENAI_RESOURCE"); res != "" {
		if azureResourceRE.MatchString(res) {
			r.AzureEndpoint = "https://" + res + ".openai.azure.com"
		} else {
			*errs = append(*errs, fmt.Errorf("AZURE_OPENAI_RESOURCE %q is not a valid resource name", res))
		}
	}
	// Azure resolves both models by *deployment name* on the resource, not by model
	// id. Azure-specific deployment names win over the shared settings. If the
	// transcription deployment does not exist, Azure fails the child's transcription
	// silently in the browser (webrtcfilter=on drops the .failed event), so the
	// stored transcript has the companion's lines only.
	if provider == ProviderAzureOpenAI {
		r.Model = orDefault(getenv("AZURE_REALTIME_DEPLOYMENT"), r.Model)
		if d := strings.TrimSpace(getenv("AZURE_TRANSCRIBE_DEPLOYMENT")); d != "" {
			r.TranscribeModel = transcribeModel(d)
		}
	}

	if v := getenv("REALTIME_SECRET_TTL"); v != "" {
		secs, err := strconv.Atoi(v)
		if err != nil || secs < 10 || secs > 7200 {
			*errs = append(*errs, fmt.Errorf("REALTIME_SECRET_TTL must be 10-7200 seconds, got %q", v))
		} else {
			r.SecretTTL = time.Duration(secs) * time.Second
		}
	}

	switch provider {
	case ProviderOpenAI:
		if r.OpenAIAPIKey == "" {
			*errs = append(*errs, fmt.Errorf("OPENAI_API_KEY is required when LIVE_PROVIDER=openai"))
		}
		if !httpsOrigin(r.OpenAIBaseURL) {
			*errs = append(*errs, fmt.Errorf("OPENAI_BASE_URL must be an https origin, got %q", r.OpenAIBaseURL))
		}
	case ProviderAzureOpenAI:
		if r.AzureEndpoint == "" {
			*errs = append(*errs, fmt.Errorf("AZURE_OPENAI_ENDPOINT (or AZURE_OPENAI_RESOURCE) is required when LIVE_PROVIDER=azure_openai"))
		} else if !httpsOrigin(r.AzureEndpoint) {
			*errs = append(*errs, fmt.Errorf("AZURE_OPENAI_ENDPOINT must be an https origin, got %q", r.AzureEndpoint))
		}
		if r.AzureAPIKey == "" {
			*errs = append(*errs, fmt.Errorf("AZURE_OPENAI_API_KEY is required when LIVE_PROVIDER=azure_openai"))
		}
	}
	return r
}

// httpsOrigin reports whether s is a bare https origin (scheme and host only).
func httpsOrigin(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && (u.Path == "" || u.Path == "/") && u.RawQuery == ""
}
