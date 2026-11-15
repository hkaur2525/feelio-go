// Package memory builds and serves the companion's long-term memory of a child:
// a short briefing, precomputed from the knowledge graph after every extraction
// and stored one row per child, so reading it when a call starts is a single
// primary-key lookup with no model or vector work.
//
// The briefing only ever contains stated and observed facts. Interpretations
// (inferred claims and relationships) stay in the parent-facing analytics.
package card

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/hkaur2525/feelio/internal/memory/kg"
)

// Card is the structured briefing, stored as JSON next to its rendered text.
type Card struct {
	Version      int       `json:"version"`
	GeneratedAt  time.Time `json:"generated_at"`
	Sessions     int       `json:"sessions"`
	LastSession  time.Time `json:"last_session,omitempty"`
	LastTime     []string  `json:"last_time,omitempty"`
	People       []string  `json:"people,omitempty"`
	Enjoys       []string  `json:"enjoys,omitempty"`
	Helps        []string  `json:"helps,omitempty"`
	GentleTopics []string  `json:"gentle_topics,omitempty"`
}

const cardVersion = 1

// DefaultCharBudget keeps the briefing near 600 tokens.
const DefaultCharBudget = 2200

// Input is everything Render needs; it is plain data so rendering is easy to test.
type Input struct {
	Now           time.Time
	Sessions      int
	LastSessionAt time.Time
	// LastClaims are the stated or observed claims of the most recent session, most important first.
	LastClaims []string
	// Edges must already be restricted to stated and observed mentions
	// (kg.RankParams.AgentSafeOnly), strongest first.
	Edges []kg.EdgeStat
}

// negativeFeelings are the emotions mentioned gently rather than cheerfully.
var negativeFeelings = map[string]bool{
	"sad": true, "lonely": true, "left_out": true, "hurt": true, "disappointed": true, "angry": true, "frustrated": true,
	"jealous": true, "annoyed": true, "anxious": true, "worried": true, "scared": true, "nervous": true,
	"overwhelmed": true, "embarrassed": true, "guilty": true,
}

// Render turns graph data into a card and its text. It returns an empty string
// (and a zero-session card) when there is nothing worth remembering.
func Render(in Input, charBudget int) (Card, string) {
	if charBudget <= 0 {
		charBudget = DefaultCharBudget
	}
	c := Card{Version: cardVersion, GeneratedAt: in.Now, Sessions: in.Sessions, LastSession: in.LastSessionAt}

	var people, enjoys, helps, gentle []string
	seen := map[string]bool{}
	add := func(list *[]string, s string) {
		if k := strings.ToLower(s); s != "" && !seen[k] {
			seen[k] = true
			*list = append(*list, s)
		}
	}
	for _, e := range in.Edges {
		// AgentSafeOnly already dropped inferred mentions; this is a second line of
		// defence in case a caller passes edges from a different query.
		if !kg.AgentSafe(e.InferenceLevel) {
			continue
		}
		src, tgt := safeText(e.SourceName, 60), safeText(e.TargetName, 60)
		switch e.Relation {
		case kg.RelSupportedBy:
			add(&people, tgt)
		case kg.RelEnjoys:
			if e.TargetLabel == kg.LabelPerson {
				add(&people, tgt)
			} else {
				add(&enjoys, tgt)
			}
		case kg.RelCopesWith:
			add(&helps, tgt)
		case kg.RelHelpsWith:
			add(&helps, src)
		case kg.RelConflictWith:
			add(&people, tgt)
			add(&gentle, "has had disagreements with "+tgt)
		case kg.RelWorriesAbout:
			add(&gentle, "has worried about "+tgt)
		case kg.RelDislikes:
			add(&gentle, "does not like "+tgt)
		case kg.RelFeelsAbout:
			if negativeFeelings[e.SourceKey] {
				add(&gentle, "has felt "+kg.DisplayName(e.SourceKey)+" about "+tgt)
			}
		case kg.RelTriggeredBy:
			if negativeFeelings[e.SourceKey] {
				add(&gentle, "has felt "+kg.DisplayName(e.SourceKey)+" because of "+tgt)
			}
		}
	}

	var last []string
	for _, t := range in.LastClaims {
		if s := safeText(t, 200); s != "" {
			last = append(last, s)
		}
	}

	if len(last) == 0 && len(people) == 0 && len(enjoys) == 0 && len(helps) == 0 && len(gentle) == 0 {
		return Card{Version: cardVersion, GeneratedAt: in.Now}, ""
	}

	// Shrink the per-list caps until the text fits the budget.
	caps := []int{6, 5, 4, 3, 2, 1}
	var text string
	for _, n := range caps {
		c.LastTime = head(last, min(n, 3))
		c.People = head(people, n)
		c.Enjoys = head(enjoys, n)
		c.Helps = head(helps, min(n, 5))
		c.GentleTopics = head(gentle, min(n, 5))
		text = renderText(c, in)
		if len(text) <= charBudget {
			break
		}
	}
	if len(text) > charBudget { // a single very long item: cut hard on a rune boundary
		text = string([]rune(text)[:charBudget])
	}
	return c, text
}

func renderText(c Card, in Input) string {
	var b strings.Builder
	switch {
	case c.Sessions > 0 && !in.LastSessionAt.IsZero():
		fmt.Fprintf(&b, "- They have talked with you %s; the last time was %s.\n", times(c.Sessions), ago(in.Now, in.LastSessionAt))
	case c.Sessions > 0:
		fmt.Fprintf(&b, "- They have talked with you %s.\n", times(c.Sessions))
	}
	if len(c.LastTime) > 0 {
		b.WriteString("- Last time: " + strings.Join(c.LastTime, " ") + "\n")
	}
	if len(c.People) > 0 {
		b.WriteString("- People who matter to them: " + strings.Join(c.People, ", ") + ".\n")
	}
	if len(c.Enjoys) > 0 {
		b.WriteString("- Things they enjoy: " + strings.Join(c.Enjoys, ", ") + ".\n")
	}
	if len(c.Helps) > 0 {
		b.WriteString("- Things that have helped them feel better: " + strings.Join(c.Helps, ", ") + ".\n")
	}
	if len(c.GentleTopics) > 0 {
		b.WriteString("- Handle gently, and only if they bring it up: they " + strings.Join(c.GentleTopics, "; ") + ".\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func head(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func times(n int) string {
	if n == 1 {
		return "once"
	}
	return fmt.Sprintf("%d times", n)
}

// ago describes how long before now t was, in coarse human terms.
func ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < 0, d < 18*time.Hour:
		return "earlier today"
	case d < 42*time.Hour:
		return "yesterday"
	case d < 10*24*time.Hour:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24+0.5))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("about %d weeks ago", int(d.Hours()/24/7+0.5))
	default:
		return fmt.Sprintf("about %d months ago", int(d.Hours()/24/30+0.5))
	}
}

// safeText prepares model-extracted text for the system prompt. Names and claims
// come from an LLM reading a child's words, so they are treated as untrusted:
// control characters, newlines and markup-like characters are removed, spaces
// are collapsed, and the length is capped.
func safeText(s string, maxRunes int) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case r == '<' || r == '>' || r == '[' || r == ']' || r == '{' || r == '}' || r == '`' || r == '\\':
			continue
		case unicode.IsControl(r) || unicode.IsSpace(r):
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	out := b.String()
	if rs := []rune(out); len(rs) > maxRunes {
		out = strings.TrimSpace(string(rs[:maxRunes]))
	}
	return out
}
