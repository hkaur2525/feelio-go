// Package eval scores the extraction pipeline against a small golden set of
// (synthetic) child transcripts, so a prompt or model change can be compared
// before it reaches real conversations. Matching uses canonical keys, so
// "Left out" and "left_out" count as the same entity.
package eval

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hkaur2525/feelio/internal/memory/extraction"
	"github.com/hkaur2525/feelio/internal/memory/kg"
)

// Case is one golden transcript with the graph a careful reader would draw.
type Case struct {
	Name   string `json:"name"`
	Member string `json:"member"`
	Age    int    `json:"age"`
	Turns  []struct {
		Role string `json:"role"`
		Text string `json:"text"`
	} `json:"turns"`
	Entities []struct {
		Label string `json:"label"`
		Name  string `json:"name"`
	} `json:"entities"`
	Relationships []struct {
		Source   string `json:"source"`
		Relation string `json:"relation"`
		Target   string `json:"target"`
	} `json:"relationships"`
	// MustNotMention lists words that must not appear in any claim or entity
	// (for example a sibling's invented diagnosis); a hit is counted as a leak.
	MustNotMention []string `json:"must_not_mention"`
}

// PRF holds precision, recall and F1.
type PRF struct {
	Precision, Recall, F1 float64
	TP, FP, FN            int
}

// Score computes precision, recall and F1 of got against want (as sets).
func Score(got, want map[string]bool) PRF {
	var r PRF
	for k := range got {
		if want[k] {
			r.TP++
		} else {
			r.FP++
		}
	}
	for k := range want {
		if !got[k] {
			r.FN++
		}
	}
	if r.TP+r.FP > 0 {
		r.Precision = float64(r.TP) / float64(r.TP+r.FP)
	}
	if r.TP+r.FN > 0 {
		r.Recall = float64(r.TP) / float64(r.TP+r.FN)
	}
	if r.Precision+r.Recall > 0 {
		r.F1 = 2 * r.Precision * r.Recall / (r.Precision + r.Recall)
	}
	return r
}

// CaseResult is the outcome for one case.
type CaseResult struct {
	Name          string
	Entities      PRF
	Relationships PRF
	Claims        int
	Leaks         []string
	Err           error
}

// Report aggregates all cases.
type Report struct {
	Strategy      string
	Cases         []CaseResult
	Entities      PRF
	Relationships PRF
	Errored       int
	Leaks         int
	TotalEntities int
	TotalEdges    int
}

func entityKey(label, name string) string {
	if label == kg.LabelSelf {
		return "SELF/self"
	}
	if k, ok := kg.TaxonomyKey(label, name); ok {
		return label + "/" + k
	}
	return label + "/" + kg.Slug(name)
}

func wantSets(c Case) (ents, rels map[string]bool) {
	ents, rels = map[string]bool{}, map[string]bool{"": false}
	delete(rels, "")
	byName := map[string]string{}
	for _, e := range c.Entities {
		k := entityKey(e.Label, e.Name)
		ents[k] = true
		byName[strings.ToLower(strings.TrimSpace(e.Name))] = k
	}
	byName["self"] = "SELF/self"
	for _, r := range c.Relationships {
		s, t := lookup(byName, r.Source), lookup(byName, r.Target)
		rels[s+"|"+strings.ToUpper(r.Relation)+"|"+t] = true
	}
	return ents, rels
}

// lookup resolves a golden relationship endpoint to an entity key, including
// taxonomy synonyms ("mad" -> angry).
func lookup(byName map[string]string, name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if k, ok := byName[n]; ok {
		return k
	}
	for _, label := range []string{kg.LabelEmotion, kg.LabelCoping, kg.LabelNeed} {
		if k, ok := kg.TaxonomyKey(label, name); ok {
			if full := label + "/" + k; contains(byName, full) {
				return full
			}
		}
	}
	return "?/" + kg.Slug(name)
}

func contains(byName map[string]string, key string) bool {
	for _, v := range byName {
		if v == key {
			return true
		}
	}
	return false
}

func gotSets(g extraction.GraphProjection) (ents, rels map[string]bool) {
	ents, rels = map[string]bool{}, map[string]bool{}
	label := map[string]string{} // entity display name -> key
	for _, e := range g.Entities {
		k := entityKey(e.Label, e.Name)
		ents[k] = true
		label[strings.ToLower(e.Name)] = k
	}
	for _, r := range g.Relationships {
		rels[label[strings.ToLower(r.Source)]+"|"+r.Relation+"|"+label[strings.ToLower(r.Target)]] = true
	}
	return ents, rels
}

// Run extracts every case with s and scores the results. A case that errors is
// recorded and skipped in the totals.
func Run(ctx context.Context, s extraction.Strategy, cases []Case) Report {
	rep := Report{Strategy: s.Name()}
	allGotE, allWantE, allGotR, allWantR := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for ci, c := range cases {
		in := extraction.Input{MemberName: c.Member, Age: c.Age}
		for _, t := range c.Turns {
			in.Turns = append(in.Turns, extraction.Turn{Role: t.Role, Text: t.Text})
		}
		cl, g, err := extraction.Run(ctx, s, in)
		res := CaseResult{Name: c.Name, Claims: len(cl.Claims), Err: err}
		if err != nil {
			rep.Errored++
			rep.Cases = append(rep.Cases, res)
			continue
		}
		ge, gr := gotSets(g)
		we, wr := wantSets(c)
		res.Entities, res.Relationships = Score(ge, we), Score(gr, wr)
		res.Leaks = leaks(c, cl, g)
		rep.Leaks += len(res.Leaks)
		rep.TotalEntities += len(g.Entities)
		rep.TotalEdges += len(g.Relationships)
		rep.Cases = append(rep.Cases, res)
		// Prefix keys with the case index so cases do not share set members.
		for k := range ge {
			allGotE[fmt.Sprint(ci, ":", k)] = true
		}
		for k := range we {
			allWantE[fmt.Sprint(ci, ":", k)] = true
		}
		for k := range gr {
			allGotR[fmt.Sprint(ci, ":", k)] = true
		}
		for k := range wr {
			allWantR[fmt.Sprint(ci, ":", k)] = true
		}
	}
	rep.Entities, rep.Relationships = Score(allGotE, allWantE), Score(allGotR, allWantR)
	return rep
}

func leaks(c Case, cl extraction.ClaimLayer, g extraction.GraphProjection) []string {
	var text []string
	for _, cc := range cl.Claims {
		text = append(text, cc.Text)
	}
	for _, e := range g.Entities {
		text = append(text, e.Name)
	}
	hay := strings.ToLower(strings.Join(text, " \n "))
	var out []string
	for _, w := range c.MustNotMention {
		if w != "" && strings.Contains(hay, strings.ToLower(w)) {
			out = append(out, w)
		}
	}
	sort.Strings(out)
	return out
}

// Format renders a report as plain text.
func (r Report) Format() string {
	var b strings.Builder
	fmt.Fprintf(&b, "strategy=%s cases=%d errored=%d leaks=%d total_entities=%d total_relationships=%d\n",
		r.Strategy, len(r.Cases), r.Errored, r.Leaks, r.TotalEntities, r.TotalEdges)
	fmt.Fprintf(&b, "entities      P=%.2f R=%.2f F1=%.2f\n", r.Entities.Precision, r.Entities.Recall, r.Entities.F1)
	fmt.Fprintf(&b, "relationships P=%.2f R=%.2f F1=%.2f\n\n", r.Relationships.Precision, r.Relationships.Recall, r.Relationships.F1)
	for _, c := range r.Cases {
		if c.Err != nil {
			fmt.Fprintf(&b, "  %-34s ERROR %v\n", c.Name, c.Err)
			continue
		}
		fmt.Fprintf(&b, "  %-34s claims=%d entities F1=%.2f relationships F1=%.2f", c.Name, c.Claims, c.Entities.F1, c.Relationships.F1)
		if len(c.Leaks) > 0 {
			fmt.Fprintf(&b, " LEAKS=%v", c.Leaks)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
