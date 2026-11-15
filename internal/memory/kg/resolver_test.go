package kg

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/memory/embedder"
	"github.com/hkaur2525/feelio/internal/memory/kg/kgtest"
	"github.com/hkaur2525/feelio/internal/testdb"
)

// craftedEmbedder returns hand-made vectors so similarity is predictable:
// anything mentioning a cafeteria or a lunch room points the same way, and every
// other text gets its own axis (so unrelated texts are orthogonal).
func craftedEmbedder() *embedder.Mock {
	m := embedder.NewMock(768)
	axis := map[string]int{}
	m.VectorFunc = func(text string) []float32 {
		low := strings.ToLower(text)
		v := make([]float32, 768)
		switch {
		case strings.Contains(low, "cafeteria"):
			v[0], v[1] = 1, 0.05
		case strings.Contains(low, "lunch room"):
			v[0], v[1] = 1, 0
		default:
			i, ok := axis[low]
			if !ok {
				i = 10 + len(axis)
				axis[low] = i
			}
			v[i] = 1
		}
		return v
	}
	return m
}

func newTestResolver(e embedder.Embedder) *Resolver {
	return NewResolver(e, func(string) float64 { return 0.9 }, nil)
}

func resolveOne(t *testing.T, pool *pgxpool.Pool, r *Resolver, memberID uuid.UUID, in ...EntityInput) []Decision {
	t.Helper()
	ctx := context.Background()
	prep, err := r.Prepare(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	var out []Decision
	if err := InTx(ctx, pool, func(tx pgx.Tx) error {
		var err error
		out, err = r.Resolve(ctx, tx, memberID, prep)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// persist applies decisions the way the ingest service does.
func persist(t *testing.T, pool *pgxpool.Pool, memberID uuid.UUID, ds []Decision) []uuid.UUID {
	t.Helper()
	ctx := context.Background()
	ids := make([]uuid.UUID, len(ds))
	for i, d := range ds {
		id := d.NodeID
		if id == uuid.Nil {
			var err error
			id, err = UpsertNode(ctx, pool, NodeUpsert{FamilyMemberID: memberID, Label: d.Label, Key: d.Key, Name: d.Name,
				Embedding: d.Embedding, EmbeddingModel: d.EmbeddingModel, SeenAt: day0})
			if err != nil {
				t.Fatal(err)
			}
		}
		if d.AliasKey != d.Key {
			if err := AddAlias(ctx, pool, memberID, d.Label, d.AliasKey, id); err != nil {
				t.Fatal(err)
			}
		}
		ids[i] = id
	}
	return ids
}

func TestPrepareEmbedsOnlySemanticLabels(t *testing.T) {
	r := newTestResolver(craftedEmbedder())
	prep, err := r.Prepare(context.Background(), []EntityInput{
		{Label: LabelPerson, Name: "Sam"},
		{Label: LabelEmotion, Name: "mad"},
		{Label: LabelSelf, Name: "Alex"},
		{Label: LabelPlace, Name: "Cafeteria"},
		{Label: LabelTheme, Name: "School pressure"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantVec := []bool{false, false, false, true, true}
	wantKey := []string{"sam", "angry", "self", "cafeteria", "school_pressure"}
	for i, p := range prep {
		if (len(p.Vector) > 0) != wantVec[i] || p.Key != wantKey[i] {
			t.Errorf("%d: key=%q hasVector=%v, want %q %v", i, p.Key, len(p.Vector) > 0, wantKey[i], wantVec[i])
		}
	}
}

func TestPrepareRejectsUnresolvable(t *testing.T) {
	r := newTestResolver(craftedEmbedder())
	for _, in := range []EntityInput{
		{Label: LabelEmotion, Name: "flibbertigibbet"},
		{Label: LabelPlace, Name: "???"},
		{Label: "NOPE", Name: "x"},
	} {
		if _, err := r.Prepare(context.Background(), []EntityInput{in}); !errors.Is(err, ErrUnresolvable) {
			t.Errorf("%+v: got %v, want ErrUnresolvable", in, err)
		}
	}
}

// countingEmbedder counts provider calls (not texts).
type countingEmbedder struct {
	*embedder.Mock
	calls, texts int
}

func (c *countingEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	c.calls++
	c.texts += len(texts)
	return c.Mock.Embed(ctx, texts)
}

func TestPrepareMakesOneEmbeddingCall(t *testing.T) {
	e := &countingEmbedder{Mock: craftedEmbedder()}
	r := newTestResolver(e)
	if _, err := r.Prepare(context.Background(), []EntityInput{{Label: LabelPlace, Name: "a"}, {Label: LabelPlace, Name: "b"}, {Label: LabelTheme, Name: "c"}, {Label: LabelPerson, Name: "Sam"}}); err != nil {
		t.Fatal(err)
	}
	if e.calls != 1 || e.texts != 3 {
		t.Errorf("embed calls=%d texts=%d, want 1 call with 3 texts", e.calls, e.texts)
	}
}

func TestResolveExactAliasVectorAndNew(t *testing.T) {
	pool := testdb.NewKG(t)
	m := kgtest.NewMember(t, pool, "Alex")
	r := newTestResolver(craftedEmbedder())

	// First sight: everything is new; the lunch room carries an embedding, Sam does not.
	ds := resolveOne(t, pool, r, m.ID,
		EntityInput{Label: LabelPlace, Name: "lunch room"},
		EntityInput{Label: LabelPerson, Name: "Sam"},
		EntityInput{Label: LabelEmotion, Name: "mad"})
	for _, d := range ds {
		if d.Match != MatchNew {
			t.Fatalf("first sight should be new: %+v", d)
		}
	}
	if len(ds[0].Embedding) == 0 || len(ds[1].Embedding) != 0 || len(ds[2].Embedding) != 0 {
		t.Errorf("embeddings only for semantic labels: %d %d %d", len(ds[0].Embedding), len(ds[1].Embedding), len(ds[2].Embedding))
	}
	if ds[2].Key != "angry" || ds[2].Name != "angry" {
		t.Errorf("closed taxonomy should canonicalise: %+v", ds[2])
	}
	ids := persist(t, pool, m.ID, ds)

	// Second sight.
	ds2 := resolveOne(t, pool, r, m.ID,
		EntityInput{Label: LabelPlace, Name: "Lunch Room"},    // exact (slug)
		EntityInput{Label: LabelPlace, Name: "the cafeteria"}, // vector
		EntityInput{Label: LabelPerson, Name: "Sara"},         // person: never vector-matched
		EntityInput{Label: LabelEmotion, Name: "furious"})     // synonym -> exact
	if ds2[0].Match != MatchExact || ds2[0].NodeID != ids[0] {
		t.Errorf("exact: %+v", ds2[0])
	}
	if ds2[1].Match != MatchVector || ds2[1].NodeID != ids[0] || ds2[1].Key != "lunch_room" || ds2[1].Score < 0.9 {
		t.Errorf("vector: %+v", ds2[1])
	}
	if ds2[2].Match != MatchNew {
		t.Errorf("Sara must not merge into Sam: %+v", ds2[2])
	}
	if ds2[3].Match != MatchExact || ds2[3].NodeID != ids[2] {
		t.Errorf("synonym: %+v", ds2[3])
	}

	// Recording the vector match as an alias makes the next sight an alias match.
	persist(t, pool, m.ID, ds2[1:2])
	ds3 := resolveOne(t, pool, r, m.ID, EntityInput{Label: LabelPlace, Name: "the cafeteria"})
	if ds3[0].Match != MatchAlias || ds3[0].NodeID != ids[0] {
		t.Errorf("alias: %+v", ds3[0])
	}
}

func TestResolveMergesNearDuplicatesWithinOneCall(t *testing.T) {
	pool := testdb.NewKG(t)
	m := kgtest.NewMember(t, pool, "Alex")
	r := newTestResolver(craftedEmbedder())
	ds := resolveOne(t, pool, r, m.ID,
		EntityInput{Label: LabelPlace, Name: "lunch room"},
		EntityInput{Label: LabelPlace, Name: "school cafeteria"})
	if ds[0].Match != MatchNew || ds[1].Match != MatchBatch || ds[1].Key != ds[0].Key {
		t.Fatalf("batch merge: %+v", ds)
	}
	ids := persist(t, pool, m.ID, ds)
	if ids[0] != ids[1] {
		t.Error("both entities must end on one node")
	}
}

func TestResolveIgnoresOtherEmbeddingModels(t *testing.T) {
	pool := testdb.NewKG(t)
	m := kgtest.NewMember(t, pool, "Alex")
	v := make([]float32, 768)
	v[0] = 1
	if _, err := UpsertNode(context.Background(), pool, NodeUpsert{FamilyMemberID: m.ID, Label: LabelPlace, Key: "lunch_room", Name: "lunch room",
		Embedding: v, EmbeddingModel: "some-older-model", SeenAt: day0}); err != nil {
		t.Fatal(err)
	}
	ds := resolveOne(t, pool, newTestResolver(craftedEmbedder()), m.ID, EntityInput{Label: LabelPlace, Name: "the cafeteria"})
	if ds[0].Match != MatchNew {
		t.Errorf("vectors from another model are not comparable: %+v", ds[0])
	}
}

// With many other children's nodes in the table, a child's own near-duplicate
// must still be found: the nearest-neighbour query is filtered by child, label and model.
func TestResolveFindsOwnNodeAmongManyTenants(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	owner := kgtest.NewMember(t, pool, "Alex")
	for i := 0; i < 20; i++ {
		other := kgtest.NewMemberFor(t, pool, owner.OwnerID, "Other")
		// 100 random-vector places per other child, closer to anything than a crafted vector is.
		if _, err := pool.Exec(ctx, `
INSERT INTO kg_nodes (family_member_id, label, canonical_key, name, embedding, embedding_model, first_seen, last_seen)
SELECT $1, 'PLACE', 'place_' || g, 'place ' || g,
       ('[' || array_to_string(ARRAY(SELECT random() FROM generate_series(1, 768)), ',') || ']')::vector,
       'mock', now(), now()
FROM generate_series(1, 100) g`, other.ID); err != nil {
			t.Fatal(err)
		}
	}
	r := newTestResolver(craftedEmbedder())
	persist(t, pool, owner.ID, resolveOne(t, pool, r, owner.ID, EntityInput{Label: LabelPlace, Name: "lunch room"}))
	ds := resolveOne(t, pool, r, owner.ID, EntityInput{Label: LabelPlace, Name: "the cafeteria"})
	if ds[0].Match != MatchVector || ds[0].Key != "lunch_room" {
		t.Errorf("own node not found among other tenants: %+v", ds[0])
	}
}

func TestVersionAtLeast(t *testing.T) {
	for v, want := range map[string]bool{"0.8.0": true, "0.8.1": true, "0.10.0": true, "1.0.0": true, "0.7.4": false, "0.5.1": false, "garbage": false, "": false} {
		if got := versionAtLeast(v, 0, 8); got != want {
			t.Errorf("versionAtLeast(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestCosine(t *testing.T) {
	if c := cosine([]float32{1, 0}, []float32{1, 0}); c < 0.999 {
		t.Errorf("identical = %v", c)
	}
	if c := cosine([]float32{1, 0}, []float32{0, 1}); c != 0 {
		t.Errorf("orthogonal = %v", c)
	}
	if cosine(nil, nil) != 0 || cosine([]float32{1}, []float32{1, 2}) != 0 {
		t.Error("degenerate input must be 0")
	}
}
