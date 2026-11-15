package profile

import (
	"encoding/json"
	"strings"
	"testing"
)

func validate(t *testing.T, store, raw string) (map[string]any, map[string]string) {
	t.Helper()
	out, errs := MustLoad().Validate(store, json.RawMessage(raw))
	if errs != nil {
		return nil, errs
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	return m, nil
}

func TestConfigLoads(t *testing.T) {
	c := MustLoad()
	seen := map[string]bool{}
	for _, s := range c.Sections {
		seen[s.Store] = true
		if len(s.Fields) == 0 {
			t.Errorf("section %s has no fields", s.ID)
		}
		for _, f := range s.Fields {
			if f.Type == "select" && len(f.Options) == 0 {
				t.Errorf("%s.%s: select without options", s.ID, f.Key)
			}
			if f.Type == "scale" && (f.Low == "" || f.High == "") {
				t.Errorf("%s.%s: scale without low/high labels", s.ID, f.Key)
			}
			if f.Prompt == "" {
				t.Errorf("%s.%s: missing prompt phrase", s.ID, f.Key)
			}
		}
	}
	for _, st := range Stores {
		if !seen[st] {
			t.Errorf("no section for store %s", st)
		}
	}
}

func TestEmptyInputGetsSchemaVersion(t *testing.T) {
	for _, in := range []string{"", "null", "{}"} {
		m, errs := validate(t, "interests", in)
		if errs != nil || m["schema_version"] != float64(1) || len(m) != 1 {
			t.Errorf("%q: %v %v", in, m, errs)
		}
	}
}

func TestValidProfileNormalised(t *testing.T) {
	m, errs := validate(t, "profile", `{"relationship":"Child","is_student":true,"grade":"  4th ","notes":"","language":"English"}`)
	if errs != nil {
		t.Fatal(errs)
	}
	if m["grade"] != "4th" || m["is_student"] != true {
		t.Fatalf("not normalised: %v", m)
	}
	if _, ok := m["notes"]; ok {
		t.Fatal("empty notes should be dropped")
	}
}

func TestNestedGroupsAndScales(t *testing.T) {
	m, errs := validate(t, "psychological_profile",
		`{"temperament":{"anger_frequency":4,"patience":2},"communication":{"conflict_style":"It varies"},"wellbeing":{"stressors":["exams","  ","move"]}}`)
	if errs != nil {
		t.Fatal(errs)
	}
	temp := m["temperament"].(map[string]any)
	if temp["anger_frequency"] != float64(4) {
		t.Fatalf("scale lost: %v", temp)
	}
	if got := m["wellbeing"].(map[string]any)["stressors"].([]any); len(got) != 2 {
		t.Fatalf("blank list items should be dropped: %v", got)
	}
}

func TestRejectsBadInput(t *testing.T) {
	cases := map[string]struct{ store, raw, key string }{
		"scale too high":   {"social_needs", `{"belonging":6}`, "social_needs.belonging"},
		"scale zero":       {"social_needs", `{"belonging":0}`, "social_needs.belonging"},
		"scale fractional": {"social_needs", `{"belonging":2.5}`, "social_needs.belonging"},
		"scale string":     {"social_needs", `{"belonging":"3"}`, "social_needs.belonging"},
		"bad option":       {"profile", `{"relationship":"Alien"}`, "profile.relationship"},
		"unknown top key":  {"profile", `{"hacker":1}`, "profile.hacker"},
		"unknown nested":   {"psychological_profile", `{"temperament":{"nope":1}}`, "psychological_profile.temperament.nope"},
		"bool as text":     {"profile", `{"is_student":"yes"}`, "profile.is_student"},
		"list of numbers":  {"interests", `{"hobbies":[1,2]}`, "interests.hobbies"},
		"too many items":   {"interests", `{"hobbies":[` + manyItems(25) + `]}`, "interests.hobbies"},
		"group not object": {"psychological_profile", `{"temperament":5}`, "psychological_profile.temperament"},
		"wrong version":    {"profile", `{"schema_version":2}`, "profile.schema_version"},
		"not an object":    {"profile", `[1]`, "profile"},
	}
	for name, c := range cases {
		_, errs := validate(t, c.store, c.raw)
		if _, ok := errs[c.key]; !ok {
			t.Errorf("%s: expected error at %s, got %v", name, c.key, errs)
		}
	}
}

func TestDescribe(t *testing.T) {
	c := MustLoad()
	raw := json.RawMessage(`{"schema_version":1,"temperament":{"anger_frequency":4,"calm_down_speed":2},"communication":{"conflict_style":"It varies"},"wellbeing":{"stressors":["new school","exams"]}}`)
	got := c.Describe("psychological_profile", raw)
	for _, want := range []string{
		"Temperament and emotions:",
		"gets angry or irritable: 4 out of 5 (rarely to very often)",
		"calms down after being upset: 2 out of 5",
		"in a disagreement they usually: It varies",
		"recent stressors: new school, exams",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "worries") {
		t.Errorf("unanswered questions must be skipped:\n%s", got)
	}
	if c.Describe("interests", nil) != "" || c.Describe("profile", json.RawMessage(`{"schema_version":1}`)) != "" {
		t.Error("empty profile should describe to the empty string")
	}
	if p := c.Describe("profile", json.RawMessage(`{"is_student":true,"grade":"4th"}`)); !strings.Contains(p, "is a student: yes") || !strings.Contains(p, "grade or year in school: 4th") {
		t.Errorf("profile description: %s", p)
	}
}

func TestTextLengthLimits(t *testing.T) {
	long := make([]byte, 0, 2100)
	for i := 0; i < 2100; i++ {
		long = append(long, 'a')
	}
	if _, errs := validate(t, "profile", `{"notes":"`+string(long)+`"}`); errs["profile.notes"] == "" {
		t.Fatal("expected notes length error")
	}
	if _, errs := validate(t, "profile", `{"language":"`+string(long[:201])+`"}`); errs["profile.language"] == "" {
		t.Fatal("expected language length error")
	}
}

func manyItems(n int) string {
	s := ""
	for i := 0; i < n; i++ {
		if i > 0 {
			s += ","
		}
		s += `"x"`
	}
	return s
}
