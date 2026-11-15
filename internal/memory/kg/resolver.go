package kg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hkaur2525/feelio/internal/memory/embedder"
)

// MatchType says how an entity was resolved.
type MatchType string

const (
	// MatchExact: a node with the same label and canonical key exists.
	MatchExact MatchType = "exact"
	// MatchAlias: the name was seen before and recorded as an alias of a node.
	MatchAlias MatchType = "alias"
	// MatchVector: an existing node of the same label is semantically close enough.
	MatchVector MatchType = "vector"
	// MatchBatch: another entity extracted from the same call is close enough.
	MatchBatch MatchType = "batch"
	// MatchNew: nothing matched; the caller creates a node.
	MatchNew MatchType = "new"
)

// ErrUnresolvable marks an entity that cannot be given a canonical key: an empty
// name, or a name outside a closed taxonomy.
var ErrUnresolvable = errors.New("kg: entity cannot be resolved")

// EntityInput is an extracted entity to resolve.
type EntityInput struct {
	Label       string
	Name        string
	Description string
}

// Prepared is an entity with its canonical key and, for labels that may be
// matched semantically, its embedding. Prepare does the network work so Resolve
// can run inside a database transaction.
type Prepared struct {
	EntityInput
	// Key is the entity's own canonical key (slug, or taxonomy key for closed labels).
	Key string
	// Vector is nil for labels resolved by key only (closed taxonomies, PERSON).
	Vector []float32
}

// Decision is the outcome of resolving one entity.
type Decision struct {
	Label string
	// Key is the canonical key to use: the matched node's key, or the new key.
	Key string
	// Name is the display name to create the node with when NodeID is Nil.
	Name        string
	Description string
	Match       MatchType
	// NodeID is the matched node, or uuid.Nil when the caller must create one.
	NodeID uuid.UUID
	// AliasKey is the entity's own key. When it differs from Key, the caller
	// records it as an alias so the next mention resolves by exact match.
	AliasKey string
	// Score is the cosine similarity for vector and batch matches.
	Score float64
	// Embedding and EmbeddingModel are set for new nodes of semantically matched labels.
	Embedding      []float32
	EmbeddingModel string
}

// Resolver maps extracted entities onto a child's canonical nodes.
type Resolver struct {
	emb       embedder.Embedder
	threshold func(label string) float64
	log       *slog.Logger

	versionOnce sync.Once
	iterative   bool
}

// NewResolver builds a resolver. threshold returns the minimum cosine similarity
// (0..1) for merging into an existing node of a label; config.KGConfig.SimilarityFor fits.
func NewResolver(e embedder.Embedder, threshold func(label string) float64, log *slog.Logger) *Resolver {
	if log == nil {
		log = slog.Default()
	}
	return &Resolver{emb: e, threshold: threshold, log: log}
}

// EmbedText is the string embedded for an entity. The label biases similarity
// toward entities of the same kind.
func EmbedText(label, name string) string { return label + ": " + strings.TrimSpace(name) }

// usesVector reports whether entities of a label may be matched by embedding.
func usesVector(label string) bool { return !IsClosed(label) && !UsesAliasOnly(label) }

// Prepare computes canonical keys and batch-embeds, in one provider call, every
// entity that may be matched semantically. It touches no database.
func (r *Resolver) Prepare(ctx context.Context, in []EntityInput) ([]Prepared, error) {
	out := make([]Prepared, len(in))
	var texts []string
	var idx []int
	for i, e := range in {
		if !ValidLabel(e.Label) {
			return nil, fmt.Errorf("%w: unknown label %q", ErrUnresolvable, e.Label)
		}
		key, err := canonicalKey(e)
		if err != nil {
			return nil, err
		}
		out[i] = Prepared{EntityInput: e, Key: key}
		if usesVector(e.Label) {
			texts = append(texts, EmbedText(e.Label, e.Name))
			idx = append(idx, i)
		}
	}
	if len(texts) == 0 {
		return out, nil
	}
	vecs, err := r.emb.Embed(ctx, texts)
	if err != nil {
		return nil, fmt.Errorf("embed entities: %w", err)
	}
	if len(vecs) != len(texts) {
		return nil, fmt.Errorf("embedder returned %d vectors for %d entities", len(vecs), len(texts))
	}
	for j, i := range idx {
		out[i].Vector = vecs[j]
	}
	return out, nil
}

func canonicalKey(e EntityInput) (string, error) {
	switch {
	case e.Label == LabelSelf:
		return SelfKey, nil
	case TaxonomyFor(e.Label) != nil:
		k, ok := TaxonomyKey(e.Label, e.Name)
		if !ok {
			return "", fmt.Errorf("%w: %q is not a known %s", ErrUnresolvable, e.Name, e.Label)
		}
		return k, nil
	}
	k := Slug(e.Name)
	if k == "" {
		return "", fmt.Errorf("%w: empty %s name", ErrUnresolvable, e.Label)
	}
	return k, nil
}

// Resolve decides, for each prepared entity of one child, which node it is. Order:
// exact key, then alias, then (for open labels) the nearest embedding of the same
// label and model above the label's threshold, then entities of the same call,
// then new. q should be a transaction so the iterative-scan setting applies.
func (r *Resolver) Resolve(ctx context.Context, q DBTX, memberID uuid.UUID, in []Prepared) ([]Decision, error) {
	out := make([]Decision, len(in))
	model := r.emb.Model()
	iterative := r.supportsIterativeScan(ctx, q)
	if iterative {
		if _, err := q.Exec(ctx, `SELECT set_config('hnsw.iterative_scan', 'relaxed_order', true)`); err != nil {
			return nil, fmt.Errorf("enable iterative scan: %w", err)
		}
	}

	type newEntity struct {
		decision int
		vec      []float32
	}
	created := map[string][]newEntity{} // label -> new entities of this call so far

	for i, p := range in {
		d := Decision{Label: p.Label, Key: p.Key, Name: displayName(p), Description: p.Description, AliasKey: p.Key, Match: MatchNew}

		// 1. Exact key.
		if n, err := FindNodeByKey(ctx, q, memberID, p.Label, p.Key); err == nil {
			d.Match, d.NodeID, d.Name = MatchExact, n.ID, n.Name
			out[i] = d
			continue
		} else if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		// 2. Alias.
		if n, err := FindNodeByAlias(ctx, q, memberID, p.Label, p.Key); err == nil {
			d.Match, d.NodeID, d.Key, d.Name = MatchAlias, n.ID, n.Key, n.Name
			out[i] = d
			continue
		} else if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		if usesVector(p.Label) && len(p.Vector) > 0 {
			th := r.threshold(p.Label)
			// 3. Existing nodes.
			id, key, name, sim, found, err := nearest(ctx, q, memberID, p.Label, model, p.Vector)
			if err != nil {
				return nil, err
			}
			if found && sim >= th {
				d.Match, d.NodeID, d.Key, d.Name, d.Score = MatchVector, id, key, name, sim
				r.log.Debug("resolve: vector match", "label", p.Label, "similarity", sim, "threshold", th)
				out[i] = d
				continue
			}
			// 4. Earlier new entities in this same call (not in the database yet).
			merged := false
			for _, prev := range created[p.Label] {
				if sim := cosine(p.Vector, prev.vec); sim >= th {
					first := out[prev.decision]
					d.Match, d.Key, d.Name, d.Score = MatchBatch, first.Key, first.Name, sim
					merged = true
					break
				}
			}
			if merged {
				out[i] = d
				continue
			}
			d.Embedding, d.EmbeddingModel = p.Vector, model
			created[p.Label] = append(created[p.Label], newEntity{decision: i, vec: p.Vector})
		}
		out[i] = d // MatchNew
	}
	return out, nil
}

func displayName(p Prepared) string {
	if TaxonomyFor(p.Label) != nil {
		return DisplayName(p.Key)
	}
	return strings.TrimSpace(p.Name)
}

// nearest returns the closest embedded node of the same child, label and model.
func nearest(ctx context.Context, q DBTX, memberID uuid.UUID, label, model string, vec []float32) (id uuid.UUID, key, name string, sim float64, found bool, err error) {
	err = q.QueryRow(ctx, `
SELECT id, canonical_key, name, 1 - (embedding <=> $1::text::vector) AS similarity
FROM kg_nodes
WHERE family_member_id = $2 AND label = $3 AND embedding_model = $4 AND embedding IS NOT NULL
ORDER BY embedding <=> $1::text::vector
LIMIT 1`, vectorLiteral(vec), memberID, label, model).Scan(&id, &key, &name, &sim)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", "", 0, false, nil
	}
	if err != nil {
		return uuid.Nil, "", "", 0, false, fmt.Errorf("nearest node: %w", err)
	}
	return id, key, name, sim, true, nil
}

// supportsIterativeScan reports whether the installed pgvector is 0.8 or newer,
// which added hnsw.iterative_scan. The answer is cached. Without it, a filtered
// HNSW scan can return too few rows, so on older versions the query still runs
// but may miss a match (the entity is then created as new rather than merged).
func (r *Resolver) supportsIterativeScan(ctx context.Context, q DBTX) bool {
	r.versionOnce.Do(func() {
		var v string
		if err := q.QueryRow(ctx, `SELECT extversion FROM pg_extension WHERE extname = 'vector'`).Scan(&v); err != nil {
			r.log.Warn("could not read pgvector version", "error", err)
			return
		}
		r.iterative = versionAtLeast(v, 0, 8)
		if !r.iterative {
			r.log.Warn("pgvector older than 0.8: filtered HNSW lookups may miss matches", "version", v)
		}
	})
	return r.iterative
}

func versionAtLeast(v string, major, minor int) bool {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return false
	}
	ma, err1 := strconv.Atoi(parts[0])
	mi, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return ma > major || (ma == major && mi >= minor)
}

func cosine(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
