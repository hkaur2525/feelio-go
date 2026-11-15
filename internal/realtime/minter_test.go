package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hkaur2525/feelio/internal/config"
)

func testCfg() config.RealtimeConfig {
	return config.RealtimeConfig{
		Model: "gpt-realtime-2.1", Voice: "marin", TranscribeModel: "gpt-4o-mini-transcribe",
		SecretTTL: 90 * time.Second, OpenAIAPIKey: "sk-test", AzureAPIKey: "az-test",
	}
}

type captured struct {
	path, query string
	header      http.Header
	body        map[string]any
}

func fakeProvider(t *testing.T, status int, reply string) (*httptest.Server, *captured) {
	t.Helper()
	c := &captured{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.path, c.query, c.header = r.URL.Path, r.URL.RawQuery, r.Header.Clone()
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &c.body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

func TestOpenAIMint(t *testing.T) {
	srv, got := fakeProvider(t, 200, `{"value":"ek_abc","expires_at":1900000000}`)
	cfg := testCfg()
	cfg.OpenAIBaseURL = srv.URL
	m, err := New(config.ProviderOpenAI, cfg, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.Mint(context.Background(), SessionSpec{Instructions: "be kind"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Token != "ek_abc" || s.WebRTCURL != srv.URL+"/v1/realtime/calls" || s.Model != "gpt-realtime-2.1" || s.ExpiresAt.Unix() != 1900000000 {
		t.Fatalf("secret: %+v", s)
	}
	if got.path != "/v1/realtime/client_secrets" || got.header.Get("Authorization") != "Bearer sk-test" || got.header.Get("api-key") != "" {
		t.Fatalf("request: %+v", got)
	}
	exp := got.body["expires_after"].(map[string]any)
	if exp["seconds"].(float64) != 90 || exp["anchor"] != "created_at" {
		t.Fatalf("expires_after: %v", exp)
	}
	checkSession(t, got.body)
	if m.ModelLabel() != "openai/gpt-realtime-2.1" || m.Provider() != "openai" {
		t.Fatalf("labels: %s %s", m.ModelLabel(), m.Provider())
	}
}

func TestAzureMint(t *testing.T) {
	srv, got := fakeProvider(t, 200, `{"value":"ek_az"}`)
	cfg := testCfg()
	cfg.AzureEndpoint = srv.URL
	cfg.Model = "my-deployment"
	m, err := New(config.ProviderAzureOpenAI, cfg, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.Mint(context.Background(), SessionSpec{Instructions: "be kind"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Token != "ek_az" || s.WebRTCURL != srv.URL+"/openai/v1/realtime/calls?webrtcfilter=on" || !s.ExpiresAt.IsZero() {
		t.Fatalf("secret: %+v", s)
	}
	// GA endpoint: api-key header, no api-version, no expires_after.
	if got.path != "/openai/v1/realtime/client_secrets" || got.query != "" ||
		got.header.Get("api-key") != "az-test" || got.header.Get("Authorization") != "" {
		t.Fatalf("request: %+v", got)
	}
	if _, ok := got.body["expires_after"]; ok {
		t.Fatal("azure must not receive expires_after")
	}
	if got.body["session"].(map[string]any)["model"] != "my-deployment" {
		t.Fatalf("model must be the deployment name: %v", got.body)
	}
	if m.ModelLabel() != "azure_openai/my-deployment" {
		t.Fatalf("label: %s", m.ModelLabel())
	}
}

func checkSession(t *testing.T, body map[string]any) {
	t.Helper()
	s := body["session"].(map[string]any)
	if s["type"] != "realtime" || s["instructions"] != "be kind" {
		t.Fatalf("session: %v", s)
	}
	audio := s["audio"].(map[string]any)
	in, out := audio["input"].(map[string]any), audio["output"].(map[string]any)
	if out["voice"] != "marin" ||
		in["transcription"].(map[string]any)["model"] != "gpt-4o-mini-transcribe" ||
		in["turn_detection"].(map[string]any)["type"] != "semantic_vad" {
		t.Fatalf("audio: %v", audio)
	}
}

func TestMintErrorsAreSafe(t *testing.T) {
	srv, _ := fakeProvider(t, 401, `{"error":{"message":"Incorrect API key provided: sk-test"}}`)
	cfg := testCfg()
	cfg.OpenAIBaseURL = srv.URL
	m, _ := New(config.ProviderOpenAI, cfg, srv.Client())
	_, err := m.Mint(context.Background(), SessionSpec{Instructions: "SECRET CHILD PROFILE"})
	var ue *UpstreamError
	if !errors.As(err, &ue) || ue.Status != 401 {
		t.Fatalf("want UpstreamError 401, got %v", err)
	}
	if strings.Contains(err.Error(), "CHILD PROFILE") {
		t.Fatal("error leaks the instructions")
	}

	for name, reply := range map[string]string{"no token": `{}`, "not json": `<html>`} {
		srv, _ := fakeProvider(t, 200, reply)
		cfg.OpenAIBaseURL = srv.URL
		m, _ := New(config.ProviderOpenAI, cfg, srv.Client())
		if _, err := m.Mint(context.Background(), SessionSpec{}); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestNewRejectsUnknownProvider(t *testing.T) {
	if _, err := New("gemini", testCfg(), nil); err == nil {
		t.Fatal("expected error")
	}
}

// The speaker's words only exist as text if input transcription is in the
// session (it is off by default at the provider). With it switched off the
// field is omitted rather than sent empty.
func TestTranscriptionOnByDefaultAndCanBeOmitted(t *testing.T) {
	cfg := testCfg()
	cfg.OpenAIBaseURL = "https://x"
	for model, want := range map[string]bool{config.DefaultTranscribeModel: true, "": false} {
		cfg.TranscribeModel = model
		m, _ := New(config.ProviderOpenAI, cfg, nil)
		raw, err := m.(*minter).body(SessionSpec{})
		if err != nil {
			t.Fatal(err)
		}
		var b map[string]any
		_ = json.Unmarshal(raw, &b)
		in := b["session"].(map[string]any)["audio"].(map[string]any)["input"].(map[string]any)
		if _, has := in["transcription"]; has != want {
			t.Errorf("model %q: transcription present = %v, want %v (%s)", model, has, want, raw)
		}
	}
}
