package twostep

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/hkaur2525/feelio/internal/memory/extraction"
)

// Limits applied to model output regardless of what the prompt asked for.
const (
	maxClaimRunes    = 300
	maxQuoteRunes    = 200
	maxEvidencePerCl = 3
)

// Discard reasons, counted for debug logs so a model-quality regression is easy to diagnose.
const (
	dropBlankText    = "blank_text"
	dropNoEvidence   = "no_grounded_evidence"
	dropOverCap      = "over_cap"
	dropBadEntity    = "bad_entity"
	dropBadTaxonomy  = "unknown_taxonomy_name"
	dropNoClaims     = "no_valid_claims"
	dropBadRelation  = "bad_relation"
	dropBadEndpoints = "unresolved_endpoints"
	dropRuleBreak    = "relation_not_allowed"
	dropOrphan       = "orphan_entity"
	dropDuplicate    = "duplicate"
)

// Discards counts discarded items by reason.
type Discards map[string]int

func (d Discards) add(reason string) { d[reason]++ }

// String lists the counts in a stable order for logs.
func (d Discards) String() string {
	if len(d) == 0 {
		return "none"
	}
	var parts []string
	for _, k := range []string{dropBlankText, dropNoEvidence, dropOverCap, dropBadEntity, dropBadTaxonomy, dropNoClaims,
		dropBadRelation, dropBadEndpoints, dropRuleBreak, dropOrphan, dropDuplicate} {
		if n := d[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s=%d", k, n))
		}
	}
	return strings.Join(parts, " ")
}

// normText lowercases s, replaces everything that is not a letter or digit with
// a space, and collapses runs of spaces. Quote grounding compares these forms,
// so punctuation and capitalisation differences from speech-to-text do not matter.
func normText(s string) string {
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

// transcriptIndex holds the normalised text of every turn.
type transcriptIndex struct {
	member    []string
	companion []string
}

func indexTranscript(turns []extraction.Turn) transcriptIndex {
	var ix transcriptIndex
	for _, t := range turns {
		n := normText(t.Text)
		if n == "" {
			continue
		}
		if t.Role == extraction.RoleMember {
			ix.member = append(ix.member, n)
		} else {
			ix.companion = append(ix.companion, n)
		}
	}
	return ix
}

func containsPhrase(haystacks []string, needle string) bool {
	if needle == "" {
		return false
	}
	for _, h := range haystacks {
		if strings.Contains(" "+h+" ", " "+needle+" ") {
			return true
		}
	}
	return false
}

// grounded reports whether a quote appears in the transcript, and whether it
// appears in something the Speaker said.
func (ix transcriptIndex) grounded(quote string) (anywhere, bySpeaker bool) {
	q := normText(quote)
	if bySpeaker = containsPhrase(ix.member, q); bySpeaker {
		return true, true
	}
	return containsPhrase(ix.companion, q), false
}

// mentions counts how many times the Speaker's turns say a name (at least 1).
func (ix transcriptIndex) mentions(name string) int {
	n := normText(name)
	if n == "" {
		return 1
	}
	count := 0
	for _, h := range ix.member {
		padded := " " + h + " "
		needle := " " + n + " "
		for from := 0; ; {
			i := strings.Index(padded[from:], needle)
			if i < 0 {
				break
			}
			count++
			from += i + len(n) // overlapping boundary spaces are shared between matches
		}
	}
	return max(count, 1)
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

func clamp01(f float64) float64 {
	if math.IsNaN(f) {
		return 0.5
	}
	return math.Min(1, math.Max(0, f))
}

// normalizeClaims validates the model's claims and returns at most claimCap of
// them, numbered c1, c2, ... in the order the model gave (most important first).
//
// A claim is kept only if at least one of its quotes really occurs in the
// transcript, so an invented claim cannot reach the graph. A "stated" claim whose
// quotes are only from the Companion's lines is demoted to "inferred".
func normalizeClaims(raw []rawClaim, turns []extraction.Turn, claimCap int) ([]extraction.Claim, Discards) {
	ix := indexTranscript(turns)
	dropped := Discards{}
	var out []extraction.Claim
	for _, rc := range raw {
		text := clipRunes(collapse(rc.Text), maxClaimRunes)
		if text == "" {
			dropped.add(dropBlankText)
			continue
		}
		level := strings.ToLower(strings.TrimSpace(rc.InferenceLevel))
		if level != extraction.Stated && level != extraction.Observed {
			level = extraction.Inferred
		}
		var ev []extraction.Evidence
		bySpeaker := false
		for _, e := range rc.Evidence {
			quote := collapse(e.Quote)
			if quote == "" {
				continue
			}
			anywhere, speaker := ix.grounded(quote)
			if !anywhere {
				continue
			}
			role := "supports"
			if e.Role == "context" {
				role = "context"
			}
			if len(ev) < maxEvidencePerCl {
				ev = append(ev, extraction.Evidence{Quote: clipRunes(quote, maxQuoteRunes), Role: role})
			}
			bySpeaker = bySpeaker || speaker
		}
		if len(ev) == 0 {
			dropped.add(dropNoEvidence)
			continue
		}
		if level == extraction.Stated && !bySpeaker {
			level = extraction.Inferred
		}
		out = append(out, extraction.Claim{Text: text, Inference: level, Confidence: clamp01(rc.Confidence), Evidence: ev})
	}
	if claimCap > 0 && len(out) > claimCap {
		for range out[claimCap:] {
			dropped.add(dropOverCap)
		}
		out = out[:claimCap]
	}
	for i := range out {
		out[i].Rank = i + 1
		out[i].Key = fmt.Sprintf("c%d", i+1)
	}
	return out, dropped
}
