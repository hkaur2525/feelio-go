package embedder

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hkaur2525/feelio/internal/config"
)

func TestMockDeterministicAndUnit(t *testing.T) {
	m := NewMock(8)
	ctx := context.Background()
	v1, err := m.Embed(ctx, []string{"Sam"})
	if err != nil {
		t.Fatal(err)
	}
	v2, _ := m.Embed(ctx, []string{"Sam"})
	if len(v1[0]) != 8 {
		t.Fatalf("dimension = %d", len(v1[0]))
	}
	var sumSq float64
	for i := range v1[0] {
		if v1[0][i] != v2[0][i] {
			t.Fatalf("non-deterministic at %d", i)
		}
		sumSq += float64(v1[0][i]) * float64(v1[0][i])
	}
	if math.Abs(math.Sqrt(sumSq)-1) > 1e-5 {
		t.Errorf("not unit length: %v", math.Sqrt(sumSq))
	}
	other, _ := m.Embed(ctx, []string{"Sara"})
	same := true
	for i := range other[0] {
		if other[0][i] != v1[0][i] {
			same = false
		}
	}
	if same {
		t.Error("different text must give a different vector")
	}
}

func TestMockVectorFuncAndModel(t *testing.T) {
	m := NewMock(4)
	m.VectorFunc = func(string) []float32 { return []float32{1, 0} }
	v, _ := m.Embed(context.Background(), []string{"x"})
	if len(v[0]) != 4 || v[0][0] != 1 {
		t.Errorf("VectorFunc not padded/applied: %v", v[0])
	}
	if m.Model() != "mock" {
		t.Errorf("model = %q", m.Model())
	}
}

func TestValidateDimensionAndEmbedOne(t *testing.T) {
	m := NewMock(768)
	if err := ValidateDimension(m, 768); err != nil {
		t.Error(err)
	}
	if err := ValidateDimension(m, 1536); err == nil {
		t.Error("expected mismatch error")
	}
	v, err := EmbedOne(context.Background(), NewMock(3), "x")
	if err != nil || len(v) != 3 {
		t.Errorf("EmbedOne: %v %v", v, err)
	}
}

// TestAzureRequestShapeAndOrder drives the real SDK against an httptest server:
// it checks the request (path, auth headers, deployment name, dimensions) and
// that out-of-order responses are re-aligned to the input order.
func TestAzureRequestShapeAndOrder(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/embeddings") {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("api-key") != "key" || r.Header.Get("Authorization") != "Bearer key" {
			t.Errorf("auth headers: api-key=%q authorization=%q", r.Header.Get("api-key"), r.Header.Get("Authorization"))
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list", "model": "emb",
			"data": []map[string]any{
				{"object": "embedding", "index": 1, "embedding": []float64{0.4, 0.5, 0.6}},
				{"object": "embedding", "index": 0, "embedding": []float64{0.1, 0.2, 0.3}},
			},
			"usage": map[string]any{"prompt_tokens": 2, "total_tokens": 2},
		})
	}))
	defer srv.Close()

	e := NewAzureOpenAI("key", "my-embedding-deployment", srv.URL+"/openai/v1/", 3)
	vecs, err := e.Embed(context.Background(), []string{"first", "second"})
	if err != nil {
		t.Fatal(err)
	}
	if vecs[0][0] != 0.1 || vecs[1][0] != 0.4 {
		t.Errorf("order not preserved: %v", vecs)
	}
	if gotBody["model"] != "my-embedding-deployment" {
		t.Errorf("model = %v", gotBody["model"])
	}
	if gotBody["dimensions"] != float64(3) {
		t.Errorf("dimensions = %v", gotBody["dimensions"])
	}
	if e.Model() != "my-embedding-deployment" || e.Name() != "azure_openai" {
		t.Errorf("identity: %s %s", e.Name(), e.Model())
	}
}

func TestAzureWrongDimensionIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list", "model": "m",
			"data":  []map[string]any{{"object": "embedding", "index": 0, "embedding": []float64{0.1, 0.2}}},
			"usage": map[string]any{"prompt_tokens": 1, "total_tokens": 1},
		})
	}))
	defer srv.Close()
	e := NewAzureOpenAI("key", "m", srv.URL+"/", 3)
	if _, err := e.Embed(context.Background(), []string{"x"}); err == nil {
		t.Fatal("expected dimension error")
	}
}

func TestAzureEmptyInputMakesNoRequest(t *testing.T) {
	e := NewAzureOpenAI("key", "m", "http://127.0.0.1:1", 3)
	vecs, err := e.Embed(context.Background(), nil)
	if err != nil || len(vecs) != 0 {
		t.Errorf("got %v %v", vecs, err)
	}
}

func TestFactory(t *testing.T) {
	if _, err := New(config.EmbedderConfig{Provider: "mock", Dimension: 8}); err != nil {
		t.Errorf("mock: %v", err)
	}
	if _, err := New(config.EmbedderConfig{Provider: "azure_openai", Dimension: 768, Model: "m", APIKey: "k", BaseURL: "https://x/openai/v1/"}); err != nil {
		t.Errorf("azure: %v", err)
	}
	for _, p := range []string{"openai", "gemini", "bedrock", "anthropic"} {
		_, err := New(config.EmbedderConfig{Provider: p})
		if err == nil || !strings.Contains(err.Error(), "not implemented") {
			t.Errorf("%s: want not-implemented error, got %v", p, err)
		}
	}
	if _, err := New(config.EmbedderConfig{Provider: "bogus"}); err == nil {
		t.Error("expected unknown provider error")
	}
}
