// Package ingest turns one finished call into rows of the child's knowledge
// graph. It runs the two extraction calls, resolves entities, and writes nodes,
// edges and mention logs, always scoped to the call's family member.
//
// The order is chosen so that no database transaction is ever open across a
// network call, and so that a failure loses as little as possible:
//
//	extract claims (LLM)  ->  store claims  ->  project graph (LLM)  ->  embed
//	->  one transaction: resolve, write graph, recompute counters, finish the run
//
// The claim layer is committed before the second LLM call, so a projection
// failure never discards the analytical work. Re-extracting a call replaces what
// that call previously contributed to the graph.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/memory/extraction"
	"github.com/hkaur2525/feelio/internal/memory/kg"
)

// Errors the worker maps to job outcomes.
var (
	// ErrCallNotFound: the call (or its family member) no longer exists. Not retryable.
	ErrCallNotFound = errors.New("ingest: call not found")
	// ErrCallActive: the call has not finished yet. Retryable later.
	ErrCallActive = errors.New("ingest: call still in progress")
)

// CardBuilder rebuilds a child's memory briefing after the graph changed.
type CardBuilder interface {
	Rebuild(ctx context.Context, memberID, sourceRunID uuid.UUID) error
}

// Models are recorded on each run for attribution.
type Models struct {
	Claim, Graph, Embedding string
}

// Options configures a Service.
type Options struct {
	Models Models
	// KnownNodes is how many existing nodes are offered to the model as wording hints.
	KnownNodes int
	Log        *slog.Logger
}

// Service ingests calls.
type Service struct {
	pool     *pgxpool.Pool
	strategy extraction.Strategy
	resolver *kg.Resolver
	cards    CardBuilder // optional
	opts     Options
	log      *slog.Logger
	now      func() time.Time
}

// New builds the service. cards may be nil.
func New(pool *pgxpool.Pool, s extraction.Strategy, r *kg.Resolver, cards CardBuilder, opts Options) *Service {
	if opts.KnownNodes <= 0 {
		opts.KnownNodes = 40
	}
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, strategy: s, resolver: r, cards: cards, opts: opts, log: log, now: time.Now}
}

// Result summarises one ingestion.
type Result struct {
	RunID    uuid.UUID
	Skipped  string // non-empty: why nothing was extracted (for example "no speech")
	Claims   int
	Entities int
	Edges    int
	Usage    extraction.Usage
}

// callInfo is what extraction needs to know about a call.
type callInfo struct {
	MemberID  uuid.UUID
	Status    string
	StartedAt time.Time
	Turns     []extraction.Turn
	Name      string
	Age       int
}

// IngestCall extracts a finished call and writes its graph. It is safe to run
// again for the same call: the new run replaces the old contribution.
func (s *Service) IngestCall(ctx context.Context, callID uuid.UUID) (Result, error) {
	call, err := s.loadCall(ctx, callID)
	if err != nil {
		return Result{}, err
	}
	log := s.log.With("call_id", callID.String(), "family_member_id", call.MemberID.String())

	if !hasSpeech(call.Turns) {
		log.Info("ingest skipped: nothing the speaker said")
		return Result{Skipped: "no speech"}, nil
	}

	if cleared, err := s.clearedAt(ctx, s.pool, call.MemberID); err != nil {
		return Result{}, err
	} else if cleared != nil && !call.StartedAt.After(*cleared) {
		log.Info("ingest skipped: memory was cleared after this call")
		return Result{Skipped: "memory cleared"}, nil
	}
	suppressed, err := s.suppressions(ctx, s.pool, call.MemberID)
	if err != nil {
		return Result{}, err
	}

	runID, err := s.createRun(ctx, callID, call.MemberID)
	if err != nil {
		return Result{}, err
	}
	res := Result{RunID: runID}
	fail := func(stage string, err error) (Result, error) {
		s.failRun(runID, stage, err)
		log.Error("ingest failed", "run_id", runID.String(), "stage", stage, "error", errText(err))
		return res, fmt.Errorf("%s: %w", stage, err)
	}

	in := extraction.Input{MemberName: call.Name, Age: call.Age, CallDate: call.StartedAt, Turns: call.Turns}
	if in.Known, err = s.knownNodes(ctx, call.MemberID); err != nil {
		log.Warn("could not load known nodes; continuing without hints", "error", errText(err))
	}

	// 1. Claims (LLM call 1), then store them.
	claims, err := s.strategy.ExtractClaims(ctx, in)
	if err != nil {
		return fail("extract_claims", err)
	}
	claims.Claims = dropSuppressedClaims(claims.Claims, suppressed)
	res.Claims, res.Usage = len(claims.Claims), claims.Usage
	if err := s.saveClaims(ctx, runID, callID, call.MemberID, claims); err != nil {
		return fail("store_claims", err)
	}

	// 2. Graph projection (LLM call 2), from the stored claims only.
	var graph extraction.GraphProjection
	if len(claims.Claims) > 0 {
		if graph, err = s.strategy.ProjectGraph(ctx, in, claims); err != nil {
			return fail("project_graph", err)
		}
		res.Usage = res.Usage.Add(graph.Usage)
	}

	// 3. Canonical keys and embeddings (network), then the transaction.
	inputs, index := s.entityInputs(call, graph)
	prepared, err := s.resolver.Prepare(ctx, inputs)
	if err != nil {
		return fail("prepare_entities", err)
	}
	if err := s.write(ctx, call, callID, runID, claims, graph, prepared, index, &res); err != nil {
		return fail("write_graph", err)
	}
	log.Info("ingest complete", "run_id", runID.String(), "claims", res.Claims, "entities", res.Entities, "edges", res.Edges)

	if s.cards != nil {
		if err := s.cards.Rebuild(ctx, call.MemberID, runID); err != nil {
			// The graph is correct; the briefing will catch up on the next ingest.
			log.Warn("memory card rebuild failed", "error", errText(err))
		}
	}
	return res, nil
}

// entityInputs turns the projection's entities into resolver inputs. The SELF
// entity is given the child's first name as its display name. index[i] is the
// projection entity that inputs[i] came from.
func (s *Service) entityInputs(call callInfo, g extraction.GraphProjection) ([]kg.EntityInput, []int) {
	inputs := make([]kg.EntityInput, 0, len(g.Entities))
	index := make([]int, 0, len(g.Entities))
	for i, e := range g.Entities {
		name := e.Name
		if e.Label == kg.LabelSelf {
			name = firstName(call.Name)
		}
		inputs = append(inputs, kg.EntityInput{Label: e.Label, Name: name, Description: e.Description})
		index = append(index, i)
	}
	return inputs, index
}

// write is the single graph transaction.
func (s *Service) write(ctx context.Context, call callInfo, callID, runID uuid.UUID, claims extraction.ClaimLayer,
	g extraction.GraphProjection, prepared []kg.Prepared, index []int, res *Result) error {

	return kg.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		// Serialise concurrent ingests of the same call.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, callID.String()); err != nil {
			return fmt.Errorf("lock call: %w", err)
		}
		memberID := call.MemberID

		// A clear can land while the models were working: honour it.
		if cleared, err := s.clearedAt(ctx, tx, memberID); err != nil {
			return err
		} else if cleared != nil && !call.StartedAt.After(*cleared) {
			_, err := tx.Exec(ctx, `UPDATE extraction_runs SET status = 'completed', error = 'memory cleared', finished_at = now() WHERE id = $1`, runID)
			return err
		}
		suppressed, err := s.suppressions(ctx, tx, memberID)
		if err != nil {
			return err
		}

		oldNodes, oldEdges, err := kg.ClearCall(ctx, tx, memberID, callID)
		if err != nil {
			return err
		}
		decisions, err := s.resolver.Resolve(ctx, tx, memberID, prepared)
		if err != nil {
			return err
		}

		// Nodes.
		entityNode := make([]uuid.UUID, len(g.Entities))
		touchedNodes := map[uuid.UUID]bool{}
		for j, d := range decisions {
			if suppressed[d.Label+"/"+d.Key] || suppressed[d.Label+"/"+d.AliasKey] {
				continue // the parent asked to forget this; entityNode stays uuid.Nil
			}
			id := d.NodeID
			if id == uuid.Nil {
				if id, err = kg.UpsertNode(ctx, tx, kg.NodeUpsert{
					FamilyMemberID: memberID, Label: d.Label, Key: d.Key, Name: d.Name, Description: d.Description,
					Embedding: d.Embedding, EmbeddingModel: d.EmbeddingModel, SeenAt: call.StartedAt,
				}); err != nil {
					return err
				}
			}
			if d.AliasKey != "" && d.AliasKey != d.Key {
				if err := kg.AddAlias(ctx, tx, memberID, d.Label, d.AliasKey, id); err != nil {
					return err
				}
			}
			ei := index[j]
			entityNode[ei] = id
			touchedNodes[id] = true
			if err := kg.AddNodeMention(ctx, tx, kg.NodeMention{
				FamilyMemberID: memberID, NodeID: id, CallID: callID, RunID: runID,
				MentionedAt: call.StartedAt, Count: g.Entities[ei].Mentions,
			}); err != nil {
				return err
			}
		}

		// Edges. Relationships name their endpoints by entity name; when two
		// entities share a name the relation's allowed labels pick the right pair.
		byName := map[string][]int{}
		for i, e := range g.Entities {
			byName[strings.ToLower(e.Name)] = append(byName[strings.ToLower(e.Name)], i)
		}
		touchedEdges := map[uuid.UUID]bool{}
		for _, r := range g.Relationships {
			si, ti := pickEndpoints(r.Relation, g.Entities, byName[strings.ToLower(r.Source)], byName[strings.ToLower(r.Target)])
			if si < 0 || entityNode[si] == uuid.Nil || entityNode[ti] == uuid.Nil || entityNode[si] == entityNode[ti] {
				continue // unresolved, forgotten, or two entities that resolved to one node
			}
			edgeID, err := kg.UpsertEdge(ctx, tx, kg.EdgeUpsert{
				FamilyMemberID: memberID, SourceID: entityNode[si], TargetID: entityNode[ti], Relation: r.Relation,
				InferenceLevel: r.Inference, Confidence: r.Confidence, SeenAt: call.StartedAt,
			})
			if err != nil {
				return err
			}
			touchedEdges[edgeID] = true
			if err := kg.AddEdgeMention(ctx, tx, kg.EdgeMention{
				FamilyMemberID: memberID, EdgeID: edgeID, CallID: callID, RunID: runID, MentionedAt: call.StartedAt,
				Count: 1, Evidence: r.Evidence, ClaimKeys: r.Claims, InferenceLevel: r.Inference, Confidence: r.Confidence,
			}); err != nil {
				return err
			}
		}

		// Counters and clean-up for everything this call touched, before or now.
		allNodes := union(oldNodes, touchedNodes)
		allEdges := union(oldEdges, touchedEdges)
		if err := kg.RecomputeNodes(ctx, tx, memberID, allNodes); err != nil {
			return err
		}
		if err := kg.RecomputeEdges(ctx, tx, memberID, allEdges); err != nil {
			return err
		}
		if err := kg.PruneOrphans(ctx, tx, memberID, allNodes, allEdges); err != nil {
			return err
		}

		// This run's claims replace those of earlier runs for the call.
		if _, err := tx.Exec(ctx, `
UPDATE kg_claims SET status = 'superseded'
WHERE call_id = $1 AND extraction_run_id <> $2 AND status = 'active'`, callID, runID); err != nil {
			return fmt.Errorf("supersede claims: %w", err)
		}
		res.Entities, res.Edges = len(touchedNodes), len(touchedEdges)
		_, err = tx.Exec(ctx, `
UPDATE extraction_runs SET status = 'completed', error = NULL, finished_at = now(), claim_count = $2,
    entity_count = $3, edge_count = $4, prompt_tokens = $5, completion_tokens = $6, graph_model = $7
WHERE id = $1`, runID, res.Claims, res.Entities, res.Edges, res.Usage.PromptTokens, res.Usage.CompletionTokens,
			firstNonEmpty(g.Model, s.opts.Models.Graph))
		if err != nil {
			return fmt.Errorf("complete run: %w", err)
		}
		return nil
	})
}

// pickEndpoints finds the entity pair a relationship connects. It returns -1
// when the names do not resolve to a pair the relation allows.
func pickEndpoints(relation string, ents []extraction.Entity, srcs, tgts []int) (int, int) {
	for _, s := range srcs {
		for _, t := range tgts {
			if s != t && kg.RelationAllows(relation, ents[s].Label, ents[t].Label) {
				return s, t
			}
		}
	}
	return -1, -1
}

func union(ids []uuid.UUID, more map[uuid.UUID]bool) []uuid.UUID {
	set := map[uuid.UUID]bool{}
	for _, id := range ids {
		set[id] = true
	}
	for id := range more {
		set[id] = true
	}
	out := make([]uuid.UUID, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	return out
}

// --- reads and run bookkeeping -------------------------------------------------

func (s *Service) loadCall(ctx context.Context, callID uuid.UUID) (callInfo, error) {
	var (
		c          callInfo
		transcript json.RawMessage
		dob        time.Time
	)
	err := s.pool.QueryRow(ctx, `
SELECT c.family_member_id, c.status, c.started_at, c.transcript, m.name, m.date_of_birth
FROM calls c JOIN family_members m ON m.id = c.family_member_id
WHERE c.id = $1`, callID).Scan(&c.MemberID, &c.Status, &c.StartedAt, &transcript, &c.Name, &dob)
	if errors.Is(err, pgx.ErrNoRows) {
		return callInfo{}, ErrCallNotFound
	}
	if err != nil {
		return callInfo{}, fmt.Errorf("load call: %w", err)
	}
	if c.Status == "in_progress" {
		return callInfo{}, ErrCallActive
	}
	var raw []struct {
		Role string `json:"role"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(transcript, &raw); err != nil {
		return callInfo{}, fmt.Errorf("parse transcript: %w", err)
	}
	for _, t := range raw {
		if strings.TrimSpace(t.Text) != "" {
			c.Turns = append(c.Turns, extraction.Turn{Role: t.Role, Text: t.Text})
		}
	}
	c.Age = ageOn(dob, c.StartedAt)
	return c, nil
}

func (s *Service) knownNodes(ctx context.Context, memberID uuid.UUID) ([]extraction.KnownNode, error) {
	var open []string
	for _, l := range kg.Labels {
		if !kg.IsClosed(l) {
			open = append(open, l)
		}
	}
	top, err := kg.TopNodes(ctx, s.pool, memberID, kg.RankParams{Labels: open, Limit: s.opts.KnownNodes, Now: s.now()})
	if err != nil {
		return nil, err
	}
	out := make([]extraction.KnownNode, 0, len(top))
	for _, n := range top {
		out = append(out, extraction.KnownNode{Label: n.Label, Name: n.Name})
	}
	return out, nil
}

func (s *Service) createRun(ctx context.Context, callID, memberID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `
INSERT INTO extraction_runs (call_id, family_member_id, pipeline_version, claim_model, graph_model,
                             claim_prompt_version, graph_prompt_version, embedding_model)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		callID, memberID, s.strategy.Name(), s.opts.Models.Claim, s.opts.Models.Graph,
		extraction.ClaimPromptVersion, extraction.GraphPromptVersion, s.opts.Models.Embedding).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("create run: %w", err)
	}
	return id, nil
}

// saveClaims stores the claim layer in its own transaction, so it survives a
// later failure.
func (s *Service) saveClaims(ctx context.Context, runID, callID, memberID uuid.UUID, cl extraction.ClaimLayer) error {
	return kg.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		for _, c := range cl.Claims {
			ev, err := json.Marshal(evidenceJSON(c.Evidence))
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO kg_claims (extraction_run_id, call_id, family_member_id, claim_key, claim_text, inference_level, confidence, priority_rank, evidence)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb)`,
				runID, callID, memberID, c.Key, c.Text, c.Inference, c.Confidence, c.Rank, string(ev)); err != nil {
				return fmt.Errorf("insert claim %s: %w", c.Key, err)
			}
		}
		_, err := tx.Exec(ctx, `
UPDATE extraction_runs SET claim_count = $2, prompt_tokens = $3, completion_tokens = $4,
    claim_model = $5 WHERE id = $1`, runID, len(cl.Claims), cl.Usage.PromptTokens, cl.Usage.CompletionTokens,
			firstNonEmpty(cl.Model, s.opts.Models.Claim))
		return err
	})
}

func evidenceJSON(ev []extraction.Evidence) []map[string]string {
	out := make([]map[string]string, 0, len(ev))
	for _, e := range ev {
		out = append(out, map[string]string{"quote": e.Quote, "role": e.Role})
	}
	return out
}

// failRun records a failure. It runs on a fresh context so a cancelled request
// does not leave the run stuck in 'running'.
func (s *Service) failRun(runID uuid.UUID, stage string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	msg := stage + ": " + errText(err)
	if _, e := s.pool.Exec(ctx, `UPDATE extraction_runs SET status = 'failed', error = $2, finished_at = now() WHERE id = $1`, runID, msg); e != nil {
		s.log.Error("could not record run failure", "run_id", runID.String(), "error", e)
	}
	// The failed run's claims stay for inspection but must not count as the
	// call's current claims next to an earlier successful run's.
	if _, e := s.pool.Exec(ctx, `UPDATE kg_claims SET status = 'superseded' WHERE extraction_run_id = $1`, runID); e != nil {
		s.log.Error("could not retire failed run claims", "run_id", runID.String(), "error", e)
	}
}

// errText is a short, single-line error description. Provider errors can carry
// response bodies, so it is clipped; transcript text is never added to errors.
func errText(err error) string {
	msg := strings.Join(strings.Fields(err.Error()), " ")
	if r := []rune(msg); len(r) > 240 {
		msg = string(r[:240]) + "..."
	}
	return msg
}

func hasSpeech(turns []extraction.Turn) bool {
	for _, t := range turns {
		if t.Role == extraction.RoleMember && strings.TrimSpace(t.Text) != "" {
			return true
		}
	}
	return false
}

func firstName(name string) string {
	if f := strings.Fields(name); len(f) > 0 {
		return f[0]
	}
	return "Speaker"
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

func ageOn(dob, now time.Time) int {
	age := now.Year() - dob.Year()
	if now.Month() < dob.Month() || (now.Month() == dob.Month() && now.Day() < dob.Day()) {
		age--
	}
	return max(age, 0)
}

// clearedAt returns when the parent last cleared the child's memory, or nil.
func (s *Service) clearedAt(ctx context.Context, q kg.DBTX, memberID uuid.UUID) (*time.Time, error) {
	var t *time.Time
	err := q.QueryRow(ctx, `SELECT cleared_at FROM kg_memory_state WHERE family_member_id = $1`, memberID).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read memory state: %w", err)
	}
	return t, nil
}

// suppressions returns the things the parent asked to forget, keyed "LABEL/key".
func (s *Service) suppressions(ctx context.Context, q kg.DBTX, memberID uuid.UUID) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT label, canonical_key FROM kg_suppressions WHERE family_member_id = $1`, memberID)
	if err != nil {
		return nil, fmt.Errorf("read suppressions: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var label, key string
		if err := rows.Scan(&label, &key); err != nil {
			return nil, err
		}
		out[label+"/"+key] = true
	}
	return out, rows.Err()
}

// dropSuppressedClaims removes claims that mention something the parent asked to
// forget, so the claim text cannot bring it back (for example in the memory
// briefing's "last time" note). Matching is on whole words of the normalised text.
func dropSuppressedClaims(claims []extraction.Claim, suppressed map[string]bool) []extraction.Claim {
	if len(suppressed) == 0 || len(claims) == 0 {
		return claims
	}
	var phrases []string
	for k := range suppressed {
		if _, key, ok := strings.Cut(k, "/"); ok && key != "" {
			phrases = append(phrases, " "+strings.ReplaceAll(key, "_", " ")+" ")
		}
	}
	out := claims[:0:0]
	for _, c := range claims {
		text := " " + normalizeWords(c.Text) + " "
		hit := false
		for _, p := range phrases {
			if strings.Contains(text, p) {
				hit = true
				break
			}
		}
		if !hit {
			out = append(out, c)
		}
	}
	// Keep keys contiguous (c1, c2, ...) for the graph call.
	for i := range out {
		out[i].Key, out[i].Rank = fmt.Sprintf("c%d", i+1), i+1
	}
	return out
}

func normalizeWords(s string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}
