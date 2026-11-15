package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) Getenv { return func(k string) string { return m[k] } }

const goodSecret = "0123456789abcdef0123456789abcdef"

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"JWT_SECRET": goodSecret}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != "8080" || c.Env != "development" || c.MaxConcurrentCalls != 50 {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if c.LiveModel != "models/gemini-3.8-live" || c.SummaryModel != "gemini-3.6-flash" {
		t.Fatalf("unexpected models: %s %s", c.LiveModel, c.SummaryModel)
	}
}

func TestLoadValidation(t *testing.T) {
	cases := map[string]map[string]string{
		"short secret":   {"JWT_SECRET": "short"},
		"bad port":       {"JWT_SECRET": goodSecret, "PORT": "abc"},
		"bad env":        {"JWT_SECRET": goodSecret, "APP_ENV": "staging"},
		"bad max calls":  {"JWT_SECRET": goodSecret, "MAX_CONCURRENT_CALLS": "0"},
		"prod needs db":  {"JWT_SECRET": goodSecret, "APP_ENV": "production", "GEMINI_API_KEY": "k"},
		"prod needs key": {"JWT_SECRET": goodSecret, "APP_ENV": "production", "DATABASE_URL": "postgres://x"},
	}
	for name, m := range cases {
		if _, err := Load(env(m)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestMigrationURLFallbackAndOrigins(t *testing.T) {
	c, err := Load(env(map[string]string{
		"JWT_SECRET": goodSecret, "DATABASE_URL": "postgres://pooled",
		"ALLOWED_ORIGINS": " http://localhost:3000, ,https://a.example ",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.MigrationURL() != "postgres://pooled" {
		t.Fatal("expected fallback to DATABASE_URL")
	}
	if len(c.AllowedOrigins) != 2 || c.AllowedOrigins[1] != "https://a.example" {
		t.Fatalf("origins: %v", c.AllowedOrigins)
	}
	c.DatabaseURLDirect = "postgres://direct"
	if c.MigrationURL() != "postgres://direct" {
		t.Fatal("expected direct URL")
	}
}

func TestLogValueRedactsSecrets(t *testing.T) {
	c, _ := Load(env(map[string]string{"JWT_SECRET": goodSecret, "GEMINI_API_KEY": "super-secret-key", "DATABASE_URL": "postgres://u:pw@h/db"}))
	s := c.LogValue().String()
	for _, secret := range []string{goodSecret, "super-secret-key", "pw@h"} {
		if strings.Contains(s, secret) {
			t.Fatalf("log value leaks secret %q: %s", secret, s)
		}
	}
}

func TestCSPModeDefaultsAndValidation(t *testing.T) {
	dev, _ := Load(env(map[string]string{"JWT_SECRET": goodSecret}))
	prod, err := Load(env(map[string]string{"JWT_SECRET": goodSecret, "APP_ENV": "production", "DATABASE_URL": "postgres://x", "GEMINI_API_KEY": "k"}))
	if err != nil {
		t.Fatal(err)
	}
	if dev.CSPMode != "report-only" || prod.CSPMode != "enforce" {
		t.Fatalf("defaults: dev=%s prod=%s", dev.CSPMode, prod.CSPMode)
	}
	if _, err := Load(env(map[string]string{"JWT_SECRET": goodSecret, "CSP_MODE": "strict"})); err == nil {
		t.Fatal("expected error for unknown CSP_MODE")
	}
	if c, _ := Load(env(map[string]string{"JWT_SECRET": goodSecret, "CSP_MODE": "off"})); c.CSPMode != "off" {
		t.Fatal("explicit CSP_MODE must win")
	}
}

func TestKGDefaultsOffAndMock(t *testing.T) {
	c, err := Load(env(map[string]string{"JWT_SECRET": goodSecret}))
	if err != nil {
		t.Fatal(err)
	}
	k := c.KG
	if k.Enabled || k.Embedder.Provider != "mock" || k.LLM.Provider != "mock" || k.Embedder.Dimension != EmbeddingDimension {
		t.Fatalf("unexpected KG defaults: %+v", k)
	}
	if k.SimilarityFor("THEME") != 0.85 || k.ClaimCap != 8 || k.EntityCap != 12 || k.RelationshipCap != 18 {
		t.Fatalf("unexpected KG defaults: %+v", k)
	}
}

func TestKGValidation(t *testing.T) {
	base := map[string]string{"JWT_SECRET": goodSecret}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	azure := []string{"KG_ENABLED", "true", "EMBEDDING_PROVIDER", "azure_openai", "KG_LLM_PROVIDER", "azure_openai"}
	bad := map[string]map[string]string{
		"dimension mismatch":     with("EMBEDDING_DIMENSION", "1536"),
		"unknown provider":       with("EMBEDDING_PROVIDER", "nope"),
		"bad threshold":          with("KG_SIMILARITY_THRESHOLD", "1.5"),
		"bad label threshold":    with("KG_SIMILARITY_THRESHOLDS", "THEME"),
		"bad cap":                with("KG_ENTITY_CAP", "0"),
		"bad timeout":            with("KG_LLM_TIMEOUT", "soon"),
		"azure needs credential": with(azure...),
		"mock in production":     with("APP_ENV", "production", "DATABASE_URL", "postgres://x", "GEMINI_API_KEY", "k", "KG_ENABLED", "true"),
	}
	for name, m := range bad {
		if _, err := Load(env(m)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}

	ok := with(append(azure,
		"EMBEDDING_MODEL", "emb", "EMBEDDING_API_KEY", "k", "EMBEDDING_BASE_URL", "https://r.openai.azure.com/openai/v1/",
		"KG_LLM_MODEL", "chat", "KG_LLM_API_KEY", "k", "KG_LLM_BASE_URL", "https://r.openai.azure.com/openai/v1/",
		"KG_CLAIM_MODEL", "chat-big", "KG_SIMILARITY_THRESHOLDS", "theme=0.9, situation=0.88")...)
	c, err := Load(env(ok))
	if err != nil {
		t.Fatal(err)
	}
	if c.KG.LLM.ClaimModel != "chat-big" || c.KG.LLM.GraphModel != "chat" {
		t.Errorf("per-call models: %+v", c.KG.LLM)
	}
	if c.KG.SimilarityFor("THEME") != 0.9 || c.KG.SimilarityFor("PLACE") != 0.85 {
		t.Errorf("thresholds: %+v", c.KG.LabelThresholds)
	}
	if s := c.LogValue().String(); strings.Contains(s, "r.openai.azure.com") {
		t.Errorf("log value leaks endpoint: %s", s)
	}
}

func TestMaxCallMinutes(t *testing.T) {
	c, err := Load(env(map[string]string{"JWT_SECRET": goodSecret, "MAX_CALL_MINUTES": "45"}))
	if err != nil || c.MaxCallDuration.Minutes() != 45 {
		t.Fatalf("got %v err=%v", c, err)
	}
	for _, bad := range []string{"0", "56", "abc"} {
		if _, err := Load(env(map[string]string{"JWT_SECRET": goodSecret, "MAX_CALL_MINUTES": bad})); err == nil {
			t.Errorf("MAX_CALL_MINUTES=%s should be rejected", bad)
		}
	}
}

func TestLiveProviderDefaultsToGemini(t *testing.T) {
	c, err := Load(env(map[string]string{"JWT_SECRET": goodSecret}))
	if err != nil {
		t.Fatal(err)
	}
	if c.LiveProvider != ProviderGemini || c.IsRealtime() || c.RealtimeOrigin() != "" {
		t.Fatalf("provider = %q realtime=%v origin=%q", c.LiveProvider, c.IsRealtime(), c.RealtimeOrigin())
	}
	if c.Realtime.Model != "gpt-realtime-2.1" {
		t.Fatalf("default realtime model = %q", c.Realtime.Model)
	}
}

func TestRealtimeProviders(t *testing.T) {
	with := func(kv ...string) Getenv {
		m := map[string]string{"JWT_SECRET": goodSecret}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return env(m)
	}
	bad := map[string]Getenv{
		"unknown provider":       with("LIVE_PROVIDER", "other"),
		"openai needs key":       with("LIVE_PROVIDER", "openai"),
		"openai http base":       with("LIVE_PROVIDER", "openai", "OPENAI_API_KEY", "k", "OPENAI_BASE_URL", "http://x"),
		"azure needs endpoint":   with("LIVE_PROVIDER", "azure_openai", "AZURE_OPENAI_API_KEY", "k"),
		"azure needs key":        with("LIVE_PROVIDER", "azure_openai", "AZURE_OPENAI_RESOURCE", "res"),
		"azure bad resource":     with("LIVE_PROVIDER", "azure_openai", "AZURE_OPENAI_RESOURCE", "a/b", "AZURE_OPENAI_API_KEY", "k"),
		"azure endpoint w/ path": with("LIVE_PROVIDER", "azure_openai", "AZURE_OPENAI_ENDPOINT", "https://r.openai.azure.com/openai", "AZURE_OPENAI_API_KEY", "k"),
		"bad ttl":                with("LIVE_PROVIDER", "openai", "OPENAI_API_KEY", "k", "REALTIME_SECRET_TTL", "1"),
	}
	for name, g := range bad {
		if _, err := Load(g); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}

	oa, err := Load(with("LIVE_PROVIDER", "OpenAI", "OPENAI_API_KEY", "sk-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if !oa.IsRealtime() || oa.RealtimeOrigin() != "https://api.openai.com" {
		t.Fatalf("openai: %+v", oa.Realtime)
	}

	az, err := Load(with("LIVE_PROVIDER", "azure_openai", "AZURE_OPENAI_RESOURCE", "my-res", "AZURE_OPENAI_API_KEY", "az-secret", "AZURE_REALTIME_DEPLOYMENT", "rt-dep"))
	if err != nil {
		t.Fatal(err)
	}
	if az.RealtimeOrigin() != "https://my-res.openai.azure.com" || az.Realtime.Model != "rt-dep" {
		t.Fatalf("azure: %+v", az.Realtime)
	}
	for _, c := range []*Config{oa, az} {
		s := c.LogValue().String()
		if strings.Contains(s, "sk-secret") || strings.Contains(s, "az-secret") {
			t.Fatalf("log leaks key: %s", s)
		}
	}
}

func TestVoiceAndTranscriberSettings(t *testing.T) {
	load := func(kv ...string) *Config {
		m := map[string]string{"JWT_SECRET": goodSecret, "OPENAI_API_KEY": "k"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		c, err := Load(env(m))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	// Each provider speaks with its own voice setting.
	if v := load("LIVE_VOICE", "Puck", "REALTIME_VOICE", "cedar").ActiveVoice(); v != "Puck" {
		t.Errorf("gemini voice = %q", v)
	}
	if v := load("LIVE_PROVIDER", "openai", "LIVE_VOICE", "Puck", "REALTIME_VOICE", " Cedar ").ActiveVoice(); v != "cedar" {
		t.Errorf("openai voice = %q", v)
	}
	if v := load("LIVE_PROVIDER", "openai").ActiveVoice(); v != "marin" {
		t.Errorf("default realtime voice = %q", v)
	}
	if v := load().ActiveVoice(); v != "Aoede" {
		t.Errorf("default gemini voice = %q", v)
	}

	// On Azure the transcriber is a deployment name, which wins over the shared setting.
	az := func(kv ...string) *Config {
		base := []string{"LIVE_PROVIDER", "azure_openai", "AZURE_OPENAI_RESOURCE", "res", "AZURE_OPENAI_API_KEY", "k"}
		return load(append(base, kv...)...)
	}
	if got := az("REALTIME_TRANSCRIBE_MODEL", "gpt-4o-mini-transcribe", "AZURE_TRANSCRIBE_DEPLOYMENT", "my-mini-transcribe").Realtime.TranscribeModel; got != "my-mini-transcribe" {
		t.Errorf("azure transcribe deployment = %q", got)
	}
	if got := az("AZURE_TRANSCRIBE_DEPLOYMENT", "off").Realtime.TranscribeModel; got != "" {
		t.Errorf("azure transcribe off = %q", got)
	}
	if got := az().Realtime.TranscribeModel; got != DefaultTranscribeModel {
		t.Errorf("azure default transcriber = %q", got)
	}
	// Ignored for OpenAI direct.
	if got := load("LIVE_PROVIDER", "openai", "AZURE_TRANSCRIBE_DEPLOYMENT", "x").Realtime.TranscribeModel; got != DefaultTranscribeModel {
		t.Errorf("openai must ignore the azure deployment: %q", got)
	}

	// Speaker transcription is on by default, can be named, and can be switched off.
	for in, want := range map[string]string{"": DefaultTranscribeModel, "gpt-4o-transcribe": "gpt-4o-transcribe", "off": "", "NONE": ""} {
		if got := load("REALTIME_TRANSCRIBE_MODEL", in).Realtime.TranscribeModel; got != want {
			t.Errorf("REALTIME_TRANSCRIBE_MODEL=%q -> %q, want %q", in, got, want)
		}
	}
}
