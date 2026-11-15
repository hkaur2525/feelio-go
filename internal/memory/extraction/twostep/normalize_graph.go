package twostep

import (
	"slices"
	"sort"
	"strings"

	"github.com/hkaur2525/feelio/internal/memory/extraction"
	"github.com/hkaur2525/feelio/internal/memory/kg"
)

const (
	maxNameRunes     = 80
	maxDescRunes     = 200
	maxEvidenceRunes = 200
	maxFixpointPass  = 10
)

// entNode is an entity during normalisation.
type entNode struct {
	extraction.Entity
	key   string // canonical key (kg.Slug, or taxonomy key)
	pos   int    // first position in the model's output
	alive bool
	// aliases are the normalised names the model may use to refer to it.
	aliases []string
}

type relNode struct {
	extraction.Relationship
	src, tgt *entNode
	pos      int
	alive    bool
}

// weaker returns the level with the weaker evidence.
func weaker(a, b string) string {
	if kg.StrongerInference(a, b) == a && a != b {
		return b
	}
	return a
}

func cleanInference(s string) string {
	switch l := strings.ToLower(strings.TrimSpace(s)); l {
	case extraction.Stated, extraction.Observed:
		return l
	}
	return extraction.Inferred
}

func claimNum(key string) int {
	n := 0
	for _, r := range strings.TrimPrefix(key, "c") {
		if r < '0' || r > '9' {
			return 1 << 30
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func sortedClaims(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return claimNum(out[i]) < claimNum(out[j]) })
	return out
}

func unionClaims(a, b []string) []string {
	set := map[string]bool{}
	for _, k := range a {
		set[k] = true
	}
	for _, k := range b {
		set[k] = true
	}
	return sortedClaims(set)
}

// normalizeGraph validates the model's projection and enforces the ontology and
// the budgets. It returns entities and relationships that are consistent with
// each other and with the claim layer:
//
//   - labels, relations and the allowed label pairs come from the ontology;
//   - EMOTION, COPING_STRATEGY and NEED names are mapped onto their taxonomies
//     (anything outside is dropped);
//   - every entity and relationship cites at least one real claim;
//   - a relationship is never more certain than the best claim behind it;
//   - duplicates merge, entities in no relationship are dropped, and the caps are
//     applied with a fixpoint loop (capping relationships can orphan entities,
//     and dropping them can strand relationships).
func normalizeGraph(raw rawGraph, claims []extraction.Claim, in extraction.Input, entityCap, relCap int) ([]extraction.Entity, []extraction.Relationship, Discards) {
	dropped := Discards{}
	ix := indexTranscript(in.Turns)

	claimLevel := map[string]string{}
	for _, c := range claims {
		claimLevel[c.Key] = c.Inference
	}
	allKeys := make([]string, 0, len(claims))
	for _, c := range claims {
		allKeys = append(allKeys, c.Key)
	}
	filterClaims := func(in []string) []string {
		set := map[string]bool{}
		for _, k := range in {
			if k = strings.TrimSpace(k); claimLevel[k] != "" {
				set[k] = true
			}
		}
		return sortedClaims(set)
	}

	selfAliases := map[string]bool{"self": true, "me": true, "i": true, "myself": true, "the speaker": true}
	if f := normText(firstName(in.MemberName)); f != "" && f != "the speaker" {
		selfAliases[f] = true
	}

	// --- entities ---
	var ents []*entNode
	byIdentity := map[string]*entNode{} // label + "/" + key
	byAlias := map[string][]*entNode{}
	addAlias := func(e *entNode, name string) {
		n := normText(name)
		if n == "" || slices.Contains(e.aliases, n) {
			return
		}
		e.aliases = append(e.aliases, n)
		byAlias[n] = append(byAlias[n], e)
	}
	for pos, re := range raw.Entities {
		label := strings.ToUpper(strings.TrimSpace(re.Label))
		name := clipRunes(collapse(re.Name), maxNameRunes)
		if !kg.ValidLabel(label) || name == "" {
			dropped.add(dropBadEntity)
			continue
		}
		if (label == kg.LabelSelf || label == kg.LabelPerson) && selfAliases[normText(name)] {
			label = kg.LabelSelf
		}
		var key, display string
		switch {
		case label == kg.LabelSelf:
			key, display = kg.SelfKey, "self"
		case kg.TaxonomyFor(label) != nil:
			k, ok := kg.TaxonomyKey(label, name)
			if !ok {
				dropped.add(dropBadTaxonomy)
				continue
			}
			key, display = k, kg.DisplayName(k)
		default:
			key, display = kg.Slug(name), name
			if key == "" {
				dropped.add(dropBadEntity)
				continue
			}
		}
		cl := filterClaims(re.Claims)
		if label == kg.LabelSelf {
			cl = unionClaims(cl, allKeys) // the Speaker is behind every claim
		}
		if len(cl) == 0 {
			dropped.add(dropNoClaims)
			continue
		}
		id := label + "/" + key
		if e, ok := byIdentity[id]; ok {
			e.Claims = unionClaims(e.Claims, cl)
			addAlias(e, name)
			dropped.add(dropDuplicate)
			continue
		}
		e := &entNode{
			Entity: extraction.Entity{Name: display, Label: label, Description: clipRunes(collapse(re.Description), maxDescRunes), Claims: cl,
				Mentions: ix.mentions(name)},
			key: key, pos: pos, alive: true,
		}
		byIdentity[id] = e
		ents = append(ents, e)
		addAlias(e, name)
		addAlias(e, display)
		if label == kg.LabelSelf {
			for a := range selfAliases {
				addAlias(e, a)
			}
		}
	}

	// --- relationships ---
	var rels []*relNode
	byTriple := map[string]*relNode{}
	for pos, rr := range raw.Relationships {
		relation := strings.ToUpper(strings.TrimSpace(rr.Relation))
		if !kg.ValidRelation(relation) {
			dropped.add(dropBadRelation)
			continue
		}
		srcs, tgts := byAlias[normText(rr.Source)], byAlias[normText(rr.Target)]
		if len(srcs) == 0 || len(tgts) == 0 {
			dropped.add(dropBadEndpoints)
			continue
		}
		src, tgt := pickEndpoints(relation, srcs, tgts)
		if src == nil {
			dropped.add(dropRuleBreak)
			continue
		}
		if src == tgt {
			dropped.add(dropBadEndpoints)
			continue
		}
		cl := filterClaims(rr.Claims)
		if len(cl) == 0 {
			dropped.add(dropNoClaims)
			continue
		}
		level := cleanInference(rr.InferenceLevel)
		ceiling := extraction.Inferred
		for _, k := range cl {
			ceiling = kg.StrongerInference(ceiling, claimLevel[k])
		}
		level = weaker(level, ceiling)

		triple := src.Label + "/" + src.key + "|" + relation + "|" + tgt.Label + "/" + tgt.key
		if r, ok := byTriple[triple]; ok {
			r.Claims = unionClaims(r.Claims, cl)
			r.Inference = kg.StrongerInference(r.Inference, level)
			r.Confidence = max(r.Confidence, clamp01(rr.Confidence))
			if r.Evidence == "" {
				r.Evidence = clipRunes(collapse(rr.Evidence), maxEvidenceRunes)
			}
			dropped.add(dropDuplicate)
			continue
		}
		r := &relNode{
			Relationship: extraction.Relationship{
				Source: src.Name, Target: tgt.Name, Relation: relation, Inference: level,
				Confidence: clamp01(rr.Confidence), Evidence: clipRunes(collapse(rr.Evidence), maxEvidenceRunes), Claims: cl,
			},
			src: src, tgt: tgt, pos: pos, alive: true,
		}
		byTriple[triple] = r
		rels = append(rels, r)
	}

	// --- orphans and caps, to a fixpoint ---
	for pass := 0; pass < maxFixpointPass; pass++ {
		changed := false

		degree := map[*entNode]int{}
		for _, r := range rels {
			if r.alive {
				degree[r.src]++
				degree[r.tgt]++
			}
		}
		for _, e := range ents {
			if e.alive && degree[e] == 0 {
				e.alive = false
				dropped.add(dropOrphan)
				changed = true
			}
		}
		for _, r := range rels {
			if r.alive && (!r.src.alive || !r.tgt.alive) {
				r.alive = false
				dropped.add(dropBadEndpoints)
				changed = true
			}
		}

		if live := aliveRels(rels); relCap > 0 && len(live) > relCap {
			sort.SliceStable(live, func(i, j int) bool { return relBefore(live[i], live[j]) })
			for _, r := range live[relCap:] {
				r.alive = false
				dropped.add(dropOverCap)
			}
			changed = true
		}

		if live := aliveEnts(ents); entityCap > 0 && len(live) > entityCap {
			deg := map[*entNode]int{}
			for _, r := range rels {
				if r.alive {
					deg[r.src]++
					deg[r.tgt]++
				}
			}
			// Keep SELF and the best-connected, best-supported entities.
			sort.SliceStable(live, func(i, j int) bool {
				a, b := live[i], live[j]
				if (a.Label == kg.LabelSelf) != (b.Label == kg.LabelSelf) {
					return a.Label == kg.LabelSelf
				}
				if deg[a] != deg[b] {
					return deg[a] > deg[b]
				}
				if len(a.Claims) != len(b.Claims) {
					return len(a.Claims) > len(b.Claims)
				}
				return a.pos < b.pos
			})
			for _, e := range live[entityCap:] {
				e.alive = false
				dropped.add(dropOverCap)
			}
			changed = true
		}
		if !changed {
			break
		}
	}

	outE := make([]extraction.Entity, 0, len(ents))
	for _, e := range aliveEnts(ents) {
		outE = append(outE, e.Entity)
	}
	live := aliveRels(rels)
	sort.SliceStable(live, func(i, j int) bool { return live[i].pos < live[j].pos })
	outR := make([]extraction.Relationship, 0, len(live))
	for _, r := range live {
		outR = append(outR, r.Relationship)
	}
	return outE, outR, dropped
}

// pickEndpoints chooses, among entities that share a name, the pair of labels
// the relation allows. It returns nils when no pair is allowed.
func pickEndpoints(relation string, srcs, tgts []*entNode) (src, tgt *entNode) {
	for _, s := range srcs {
		for _, t := range tgts {
			if kg.RelationAllows(relation, s.Label, t.Label) {
				return s, t
			}
		}
	}
	return nil, nil
}

// relBefore orders relationships for the cap: stronger evidence first, then
// higher confidence, then the model's own order.
func relBefore(a, b *relNode) bool {
	if a.Inference != b.Inference {
		return kg.StrongerInference(a.Inference, b.Inference) == a.Inference
	}
	if a.Confidence != b.Confidence {
		return a.Confidence > b.Confidence
	}
	return a.pos < b.pos
}

func aliveRels(rels []*relNode) []*relNode {
	var out []*relNode
	for _, r := range rels {
		if r.alive {
			out = append(out, r)
		}
	}
	return out
}

func aliveEnts(ents []*entNode) []*entNode {
	var out []*entNode
	for _, e := range ents {
		if e.alive {
			out = append(out, e)
		}
	}
	return out
}
