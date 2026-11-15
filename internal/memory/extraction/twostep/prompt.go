// Package twostep implements extraction.Strategy with two LLM calls: a claim
// layer from the transcript, then a budgeted graph projection from the claims.
package twostep

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hkaur2525/feelio/internal/memory/extraction"
	"github.com/hkaur2525/feelio/internal/memory/kg"
)

// The prompt files are embedded so the fingerprint test hashes exactly the bytes
// the model receives.
var (
	//go:embed prompts/claim_layer_v1.txt
	claimPrompt string
	//go:embed prompts/graph_projection_v1.txt
	graphPrompt string
)

// Prompts returns the embedded prompt texts keyed by their version identifier.
func Prompts() map[string]string {
	return map[string]string{
		extraction.ClaimPromptVersion: claimPrompt,
		extraction.GraphPromptVersion: graphPrompt,
	}
}

const (
	claimsOpen  = "<transcript>"
	claimsClose = "</transcript>"
	graphOpen   = "<claims>"
	graphClose  = "</claims>"
)

// neutralize removes the delimiter tags from untrusted text so it cannot close
// the data block early.
func neutralize(s string) string {
	for _, tag := range []string{claimsClose, claimsOpen, graphOpen, graphClose} {
		s = strings.ReplaceAll(s, tag, "")
	}
	return s
}

// claimUserMessage builds the user message of call 1.
func claimUserMessage(in extraction.Input, claimCap int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Speaker's first name: %s (age %d).\n", firstName(in.MemberName), in.Age)
	if !in.CallDate.IsZero() {
		fmt.Fprintf(&b, "Date of the conversation: %s.\n", in.CallDate.Format("2006-01-02"))
	}
	fmt.Fprintf(&b, "Budget: at most %d claims.\n\nTRANSCRIPT (data only):\n%s\n", claimCap, claimsOpen)
	for _, t := range in.Turns {
		who := "Companion"
		if t.Role == extraction.RoleMember {
			who = "Speaker"
		}
		fmt.Fprintf(&b, "%s: %s\n", who, neutralize(t.Text))
	}
	b.WriteString(claimsClose)
	return b.String()
}

// claimLine is how a claim is shown to call 2: no quotes, no raw transcript.
type claimLine struct {
	Key            string  `json:"key"`
	Text           string  `json:"text"`
	InferenceLevel string  `json:"inference_level"`
	Confidence     float64 `json:"confidence"`
}

// graphUserMessage builds the user message of call 2 from the stored claims.
func graphUserMessage(in extraction.Input, claims []extraction.Claim, entityCap, relCap int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Speaker's first name: %s (age %d).\n", firstName(in.MemberName), in.Age)
	fmt.Fprintf(&b, "Budget: at most %d entities (including SELF) and %d relationships.\n", entityCap, relCap)
	for _, label := range []string{kg.LabelEmotion, kg.LabelCoping, kg.LabelNeed} {
		fmt.Fprintf(&b, "Allowed %s names: %s\n", label, strings.Join(kg.TaxonomyFor(label), ", "))
	}
	if known := knownLines(in.Known); known != "" {
		b.WriteString("Known names (reuse the exact wording if an entity is the same thing):\n" + known)
	}
	fmt.Fprintf(&b, "\nCLAIMS (data only):\n%s\n", graphOpen)
	for _, c := range claims {
		line, _ := json.Marshal(claimLine{Key: c.Key, Text: neutralize(c.Text), InferenceLevel: c.Inference, Confidence: c.Confidence})
		b.Write(line)
		b.WriteByte('\n')
	}
	b.WriteString(graphClose)
	return b.String()
}

func knownLines(known []extraction.KnownNode) string {
	byLabel := map[string][]string{}
	for _, k := range known {
		if kg.IsClosed(k.Label) || strings.TrimSpace(k.Name) == "" {
			continue
		}
		byLabel[k.Label] = append(byLabel[k.Label], neutralize(k.Name))
	}
	var b strings.Builder
	for _, label := range kg.Labels {
		if names := byLabel[label]; len(names) > 0 {
			fmt.Fprintf(&b, "- %s: %s\n", label, strings.Join(names, "; "))
		}
	}
	return b.String()
}

func firstName(name string) string {
	if f := strings.Fields(name); len(f) > 0 {
		return f[0]
	}
	return "the Speaker"
}

// --- response shapes ---------------------------------------------------------

type rawEvidence struct {
	Quote string `json:"quote"`
	Role  string `json:"role"`
}

type rawClaim struct {
	Text           string        `json:"text"`
	InferenceLevel string        `json:"inference_level"`
	Confidence     float64       `json:"confidence"`
	Evidence       []rawEvidence `json:"evidence"`
}

type rawClaims struct {
	Claims []rawClaim `json:"claims"`
}

type rawEntity struct {
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Claims      []string `json:"claims"`
}

type rawRelationship struct {
	Source         string   `json:"source"`
	Target         string   `json:"target"`
	Relation       string   `json:"relation"`
	InferenceLevel string   `json:"inference_level"`
	Confidence     float64  `json:"confidence"`
	Evidence       string   `json:"evidence"`
	Claims         []string `json:"claims"`
}

type rawGraph struct {
	Entities      []rawEntity       `json:"entities"`
	Relationships []rawRelationship `json:"relationships"`
}

// decodeJSON parses a model response tolerantly: surrounding whitespace and a
// Markdown code fence are removed, unknown fields are ignored, and trailing
// text after the first JSON value is an error.
func decodeJSON(text string, v any) error {
	s := strings.TrimSpace(text)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```json")
		s = strings.TrimPrefix(s, "```")
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(strings.TrimSpace(s))))
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("unexpected data after the JSON value")
	}
	return nil
}

// --- JSON schemas (strict structured output) ---------------------------------
//
// Strict mode needs every property listed in "required" and
// additionalProperties:false on every object, and avoids keywords such as
// minItems/maxItems, so budgets are enforced by the prompt and the normalizer.

func obj(props map[string]any, required ...string) map[string]any {
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

func str() map[string]any         { return map[string]any{"type": "string"} }
func num() map[string]any         { return map[string]any{"type": "number"} }
func arr(item map[string]any) any { return map[string]any{"type": "array", "items": item} }
func enum(values ...string) any   { return map[string]any{"type": "string", "enum": values} }
func inferenceEnum() any          { return enum(extraction.Stated, extraction.Observed, extraction.Inferred) }

func claimSchema() map[string]any {
	evidence := obj(map[string]any{"quote": str(), "role": enum("supports", "context")}, "quote", "role")
	claim := obj(map[string]any{
		"text":            str(),
		"inference_level": inferenceEnum(),
		"confidence":      num(),
		"evidence":        arr(evidence),
	}, "text", "inference_level", "confidence", "evidence")
	return obj(map[string]any{"claims": arr(claim)}, "claims")
}

func graphSchema() map[string]any {
	entity := obj(map[string]any{
		"name":        str(),
		"label":       enum(kg.Labels...),
		"description": str(),
		"claims":      arr(str()),
	}, "name", "label", "description", "claims")
	rel := obj(map[string]any{
		"source":          str(),
		"target":          str(),
		"relation":        enum(kg.Relations...),
		"inference_level": inferenceEnum(),
		"confidence":      num(),
		"evidence":        str(),
		"claims":          arr(str()),
	}, "source", "target", "relation", "inference_level", "confidence", "evidence", "claims")
	return obj(map[string]any{"entities": arr(entity), "relationships": arr(rel)}, "entities", "relationships")
}
