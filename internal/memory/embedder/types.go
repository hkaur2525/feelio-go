// Package embedder defines the pluggable embedding backend used for entity
// resolution (pgvector nearest-neighbour lookup). Implementations hide vendor
// APIs behind a small interface; a deterministic mock supports offline tests and
// local development.
package embedder

import (
	"context"
	"fmt"
)

// Embedder produces fixed-dimension vector embeddings for text.
type Embedder interface {
	// Embed returns one vector per input text, in the same order. All returned
	// vectors have length Dimension().
	Embed(ctx context.Context, texts []string) ([][]float32, error)

	// Dimension returns the fixed vector length produced by this embedder. It
	// must match the database column width (vector(768)).
	Dimension() int

	// Name returns a short provider identifier for logs.
	Name() string

	// Model returns the model identifier stored next to each vector
	// (kg_nodes.embedding_model). Vectors from different models live in different
	// spaces, so the resolver only compares vectors with the same model.
	Model() string
}

// EmbedOne is a convenience wrapper for embedding a single string.
func EmbedOne(ctx context.Context, e Embedder, text string) ([]float32, error) {
	vecs, err := e.Embed(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	if len(vecs) != 1 {
		return nil, fmt.Errorf("embedder %s returned %d vectors for 1 input", e.Name(), len(vecs))
	}
	return vecs[0], nil
}

// ValidateDimension returns an error when the embedder's dimension does not
// match want. Wiring code calls it at startup so a misconfiguration fails fast
// instead of surfacing as a database error on the first insert.
func ValidateDimension(e Embedder, want int) error {
	if got := e.Dimension(); got != want {
		return fmt.Errorf("embedder %s dimension %d does not match database dimension %d", e.Name(), got, want)
	}
	return nil
}
