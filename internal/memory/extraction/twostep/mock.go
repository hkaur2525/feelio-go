package twostep

import (
	"encoding/json"
	"strings"

	"github.com/hkaur2525/feelio/internal/memory/kg"
	"github.com/hkaur2525/feelio/internal/memory/llm"
)

// NewMock returns a deterministic llm.Mock for offline runs, local development
// and tests. It needs no credentials.
//
//   - Claim layer: up to three claims, one per Speaker line that is long enough,
//     each quoting the start of that line as "stated".
//   - Graph projection: SELF, plus an EMOTION for each feeling word found in a
//     claim and a PERSON for each capitalised name, linked to SELF and to each other.
//
// It is crude by design: it exists so the pipeline can be exercised end to end.
func NewMock() *llm.Mock { return llm.NewMock(mockResponse) }

// mockFeelings is ordered so the mock's output is identical on every run.
var mockFeelings = []struct{ word, emotion string }{
	{"sad", "sad"}, {"angry", "angry"}, {"mad", "angry"}, {"happy", "happy"}, {"scared", "scared"},
	{"worried", "worried"}, {"lonely", "lonely"}, {"nervous", "nervous"}, {"excited", "excited"},
	{"left out", "left_out"}, {"proud", "proud"},
}

// mockNotNames are capitalised sentence starters the mock must not mistake for people.
var mockNotNames = map[string]bool{
	"Then": true, "The": true, "And": true, "But": true, "When": true, "Today": true, "Yesterday": true, "Not": true,
	"Well": true, "Yes": true, "Yeah": true, "Okay": true, "Maybe": true, "Because": true, "Also": true, "After": true,
	"Before": true, "Now": true, "This": true, "That": true, "There": true, "They": true, "She": true, "He": true,
	"We": true, "My": true, "It": true, "Its": true, "Some": true, "Just": true, "Speaker": true,
}

// Scripted gives the offline mock its deterministic responses. The llm factory
// returns an unscripted *llm.Mock for KG_LLM_PROVIDER=mock; any other completer
// (or an already scripted mock) is returned unchanged.
func Scripted(c llm.JSONCompleter) llm.JSONCompleter {
	if m, ok := c.(*llm.Mock); ok && m.ResponseFunc == nil {
		m.ResponseFunc = mockResponse
	}
	return c
}

func mockResponse(req llm.JSONRequest) (string, error) {
	switch req.Kind {
	case llm.CallKindClaimLayer:
		return mockClaims(req.User), nil
	case llm.CallKindGraphProjection:
		return mockGraph(req.User), nil
	}
	return "{}", nil
}

func mockClaims(user string) string {
	var out rawClaims
	for _, line := range strings.Split(user, "\n") {
		text, ok := strings.CutPrefix(line, "Speaker: ")
		if !ok || len(strings.Fields(text)) < 4 {
			continue
		}
		words := strings.Fields(text)
		quote := strings.Join(words[:min(len(words), 12)], " ")
		out.Claims = append(out.Claims, rawClaim{
			Text:           "The Speaker said: " + clipRunes(text, 250),
			InferenceLevel: "stated",
			Confidence:     0.8,
			Evidence:       []rawEvidence{{Quote: quote, Role: "supports"}},
		})
		if len(out.Claims) == 3 {
			break
		}
	}
	if out.Claims == nil {
		out.Claims = []rawClaim{}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func mockGraph(user string) string {
	var claims []claimLine
	inBlock := false
	for _, line := range strings.Split(user, "\n") {
		switch {
		case line == graphOpen:
			inBlock = true
		case line == graphClose:
			inBlock = false
		case inBlock:
			var c claimLine
			if json.Unmarshal([]byte(line), &c) == nil && c.Key != "" {
				claims = append(claims, c)
			}
		}
	}

	g := rawGraph{Entities: []rawEntity{}, Relationships: []rawRelationship{}}
	var allKeys []string
	for _, c := range claims {
		allKeys = append(allKeys, c.Key)
	}
	g.Entities = append(g.Entities, rawEntity{Name: "self", Label: kg.LabelSelf, Claims: allKeys})

	seen := map[string]bool{}
	var lastPerson string
	for _, c := range claims {
		low := strings.ToLower(c.Text)
		for _, f := range mockFeelings {
			emotion := f.emotion
			if strings.Contains(low, f.word) && !seen["e:"+emotion] {
				seen["e:"+emotion] = true
				g.Entities = append(g.Entities, rawEntity{Name: emotion, Label: kg.LabelEmotion, Claims: []string{c.Key}})
				g.Relationships = append(g.Relationships, rawRelationship{
					Source: "self", Target: emotion, Relation: kg.RelExperiences, InferenceLevel: c.InferenceLevel,
					Confidence: c.Confidence, Evidence: clipRunes(c.Text, 80), Claims: []string{c.Key}})
				if lastPerson != "" {
					g.Relationships = append(g.Relationships, rawRelationship{
						Source: emotion, Target: lastPerson, Relation: kg.RelFeelsAbout, InferenceLevel: c.InferenceLevel,
						Confidence: c.Confidence, Evidence: clipRunes(c.Text, 80), Claims: []string{c.Key}})
				}
			}
		}
		// Capitalised words after the first are treated as people's names.
		words := strings.Fields(strings.TrimPrefix(c.Text, "The Speaker said:"))
		for i, w := range words {
			w = strings.Trim(w, ".,!?;:'\"")
			if i == 0 || len(w) < 3 || w[0] < 'A' || w[0] > 'Z' || mockNotNames[w] || seen["p:"+w] {
				continue
			}
			seen["p:"+w] = true
			lastPerson = w
			g.Entities = append(g.Entities, rawEntity{Name: w, Label: kg.LabelPerson, Claims: []string{c.Key}})
			g.Relationships = append(g.Relationships, rawRelationship{
				Source: "self", Target: w, Relation: kg.RelSupportedBy, InferenceLevel: c.InferenceLevel,
				Confidence: c.Confidence, Evidence: clipRunes(c.Text, 80), Claims: []string{c.Key}})
		}
	}
	b, _ := json.Marshal(g)
	return string(b)
}
