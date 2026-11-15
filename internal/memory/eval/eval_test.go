package eval

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/hkaur2525/feelio/internal/memory/extraction/twostep"
)

func set(keys ...string) map[string]bool {
	m := map[string]bool{}
	for _, k := range keys {
		m[k] = true
	}
	return m
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestScore(t *testing.T) {
	r := Score(set("a", "b", "c"), set("b", "c", "d", "e"))
	if r.TP != 2 || r.FP != 1 || r.FN != 2 {
		t.Fatalf("counts: %+v", r)
	}
	if !near(r.Precision, 2.0/3) || !near(r.Recall, 0.5) || !near(r.F1, 2*(2.0/3)*0.5/((2.0/3)+0.5)) {
		t.Errorf("scores: %+v", r)
	}
	if z := Score(set(), set()); z.F1 != 0 || z.Precision != 0 {
		t.Errorf("empty sets must not divide by zero: %+v", z)
	}
}

func loadGolden(t *testing.T) []Case {
	t.Helper()
	b, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []Case
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func TestGoldenFileIsWellFormed(t *testing.T) {
	cases := loadGolden(t)
	if len(cases) < 3 {
		t.Fatalf("only %d golden cases", len(cases))
	}
	for _, c := range cases {
		if c.Name == "" || len(c.Turns) == 0 || len(c.Entities) == 0 {
			t.Errorf("incomplete case %q", c.Name)
		}
		_, rels := wantSets(c)
		if len(rels) != len(c.Relationships) {
			t.Errorf("%s: %d golden relationships collapse to %d keys", c.Name, len(c.Relationships), len(rels))
		}
		for k := range rels {
			if strings.Contains(k, "?/") {
				t.Errorf("%s: a relationship endpoint is not in the entity list: %s", c.Name, k)
			}
		}
	}
}

// With the offline mock this is a smoke test of the harness, not a quality bar.
func TestRunWithMock(t *testing.T) {
	rep := Run(context.Background(), twostep.New(twostep.NewMock(), twostep.Config{}), loadGolden(t))
	if rep.Errored != 0 || len(rep.Cases) != 4 {
		t.Fatalf("report: %+v", rep)
	}
	if rep.Entities.TP == 0 || rep.TotalEntities == 0 {
		t.Errorf("the mock should find something: %+v", rep.Entities)
	}
	out := rep.Format()
	for _, want := range []string{"strategy=two_step/v1", "entities", "relationships", "left out at lunch"} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q:\n%s", want, out)
		}
	}
}

func TestEntityKeyMatchesAcrossWordings(t *testing.T) {
	if entityKey("EMOTION", "Left out") != entityKey("EMOTION", "left_out") || entityKey("EMOTION", "mad") != "EMOTION/angry" {
		t.Error("emotion keys should be canonical")
	}
	if entityKey("PERSON", "Sam") != "PERSON/sam" || entityKey("SELF", "Alex") != "SELF/self" {
		t.Error("person and self keys")
	}
}
