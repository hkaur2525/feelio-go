package kg

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The CHECK constraints in the migration must list exactly the labels and
// relations the Go code accepts, or inserts fail at runtime.
func TestOntologyMatchesMigration(t *testing.T) {
	b, err := os.ReadFile("../../../migrations/0005_kg_graph.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(b)
	inList := func(column string) map[string]bool {
		// CHECK (column IN ('A', 'B', ...)) possibly spanning several lines.
		m := regexp.MustCompile(`(?s)` + column + `\s+IN\s*\((.*?)\)`).FindStringSubmatch(sql)
		if m == nil {
			t.Fatalf("no %s IN (...) check found in migration 0005", column)
		}
		got := map[string]bool{}
		for _, w := range regexp.MustCompile(`'([A-Z_]+)'`).FindAllStringSubmatch(m[1], -1) {
			got[w[1]] = true
		}
		return got
	}
	check := func(what string, want []string, got map[string]bool) {
		for _, w := range want {
			if !got[w] {
				t.Errorf("%s %s is missing from migration 0005", what, w)
			}
			delete(got, w)
		}
		for w := range got {
			t.Errorf("migration 0005 lists %s %q which Go does not know", what, w)
		}
	}
	check("label", Labels, inList("label"))
	check("relation", Relations, inList("relation"))
}

func TestRelationRulesReferenceKnownLabels(t *testing.T) {
	for _, r := range Relations {
		src, tgt := RelationRule(r)
		for _, l := range append(append([]string{}, src...), tgt...) {
			if !ValidLabel(l) {
				t.Errorf("relation %s refers to unknown label %s", r, l)
			}
		}
	}
	if !RelationAllows(RelExperiences, LabelSelf, LabelEmotion) || RelationAllows(RelExperiences, LabelEmotion, LabelSelf) {
		t.Error("EXPERIENCES direction rule wrong")
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Sam":               "sam",
		"  the Lunch  Room": "the_lunch_room",
		"left-out!!":        "left_out",
		"Zoë's cat":         "zoë_s_cat",
		"???":               "",
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTaxonomyKey(t *testing.T) {
	for _, c := range []struct {
		label, in, want string
		ok              bool
	}{
		{LabelEmotion, "Sad", "sad", true},
		{LabelEmotion, "really angry", "angry", true},
		{LabelEmotion, "mad", "angry", true},
		{LabelEmotion, "Left out", "left_out", true},
		{LabelEmotion, "sad and angry", "", false}, // ambiguous
		{LabelEmotion, "flibbertigibbet", "", false},
		{LabelCoping, "taking deep breaths", "deep_breathing", true},
		{LabelNeed, "Autonomy", "independence", true},
		{LabelPerson, "Sam", "", false}, // open label
	} {
		got, ok := TaxonomyKey(c.label, c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("TaxonomyKey(%s, %q) = %q,%v want %q,%v", c.label, c.in, got, ok, c.want, c.ok)
		}
	}
	for _, label := range []string{LabelEmotion, LabelCoping, LabelNeed} {
		for _, k := range TaxonomyFor(label) {
			if got, ok := TaxonomyKey(label, DisplayName(k)); !ok || got != k {
				t.Errorf("%s taxonomy key %q does not map to itself (got %q)", label, k, got)
			}
		}
	}
}

func TestStrongerInferenceAndAgentSafe(t *testing.T) {
	if StrongerInference(InferInferred, InferStated) != InferStated || StrongerInference(InferObserved, InferInferred) != InferObserved {
		t.Error("StrongerInference wrong")
	}
	if !AgentSafe(InferStated) || !AgentSafe(InferObserved) || AgentSafe(InferInferred) || AgentSafe("") {
		t.Error("AgentSafe wrong")
	}
}

func TestVectorLiteral(t *testing.T) {
	if got := vectorLiteral([]float32{1, 0.5, -0.25}); got != "[1,0.5,-0.25]" {
		t.Errorf("vectorLiteral = %q", got)
	}
	if strings.ContainsAny(vectorLiteral([]float32{1e-7}), " ") {
		t.Error("vector literal must not contain spaces")
	}
}
