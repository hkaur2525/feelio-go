package embedder

import (
	"context"
	"hash/fnv"
	"math"
)

// Mock is a deterministic Embedder for tests and local development. It needs no
// network or credentials. The same text always yields the same unit vector. A
// VectorFunc hook lets tests supply exact vectors for crafted similarity cases.
type Mock struct {
	dim        int
	VectorFunc func(text string) []float32
}

// NewMock returns a Mock producing vectors of the given dimension.
func NewMock(dim int) *Mock {
	if dim < 1 {
		dim = 1
	}
	return &Mock{dim: dim}
}

func (m *Mock) Name() string   { return "mock" }
func (m *Mock) Model() string  { return "mock" }
func (m *Mock) Dimension() int { return m.dim }

// Embed returns one deterministic unit vector per input.
func (m *Mock) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		if m.VectorFunc != nil {
			out[i] = fit(m.VectorFunc(t), m.dim)
			continue
		}
		out[i] = deterministicVector(t, m.dim)
	}
	return out, nil
}

// deterministicVector maps text to a stable unit vector of length dim, then
// L2-normalises it so cosine similarity behaves.
func deterministicVector(text string, dim int) []float32 {
	v := make([]float32, dim)
	var sumSq float64
	for i := 0; i < dim; i++ {
		h := fnv.New64a()
		_, _ = h.Write([]byte(text))
		_, _ = h.Write([]byte{byte(i), byte(i >> 8)})
		val := (float64(h.Sum64()%2000) / 1000.0) - 1.0 // [-1, 1)
		v[i] = float32(val)
		sumSq += val * val
	}
	if norm := math.Sqrt(sumSq); norm > 0 {
		for i := range v {
			v[i] = float32(float64(v[i]) / norm)
		}
	}
	return v
}

// fit pads or truncates v to exactly dim elements.
func fit(v []float32, dim int) []float32 {
	if len(v) == dim {
		return v
	}
	out := make([]float32, dim)
	copy(out, v)
	return out
}
