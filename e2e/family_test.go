//go:build e2e

package e2e

import (
	"fmt"
	"testing"
)

func TestFamilyMembersCRUD(t *testing.T) {
	s := newStack(t)
	p := s.signUp("Parent", "family@example.com")

	t.Run("requires sign-in", func(t *testing.T) {
		if r := s.api("GET", "/family-members/", "", nil); r.Status != 401 {
			t.Fatalf("status %d", r.Status)
		}
	})

	var created struct {
		ID  string `json:"id"`
		Age int    `json:"age"`
	}
	t.Run("create", func(t *testing.T) {
		s.want(s.api("POST", "/family-members/", p.Token, childBody("Mina")), 201).decode(t, &created)
		if created.ID == "" || created.Age < 1 {
			t.Fatalf("unexpected member: %+v", created)
		}
	})

	t.Run("validation errors name the field", func(t *testing.T) {
		cases := map[string]struct {
			mut   func(m map[string]any)
			field string
		}{
			"empty name":  {func(m map[string]any) { m["name"] = " " }, "name"},
			"bad dob":     {func(m map[string]any) { m["date_of_birth"] = "12/04/2016" }, "date_of_birth"},
			"future dob":  {func(m map[string]any) { m["date_of_birth"] = "2999-01-01" }, "date_of_birth"},
			"unknown key": {func(m map[string]any) { m["profile"] = map[string]any{"ssn": "123"} }, "profile.ssn"},
			"bad enum":    {func(m map[string]any) { m["profile"] = map[string]any{"relationship": "Robot"} }, "profile.relationship"},
		}
		for name, c := range cases {
			body := childBody("Valid")
			c.mut(body)
			r := s.api("POST", "/family-members/", p.Token, body)
			if r.Status != 422 || r.errFields()[c.field] == "" {
				t.Errorf("%s: status %d fields %v", name, r.Status, r.errFields())
			}
		}
	})

	t.Run("read, update, list", func(t *testing.T) {
		s.want(s.api("GET", "/family-members/"+created.ID, p.Token, nil), 200)
		upd := childBody("Mina R.")
		var got struct {
			Name string `json:"name"`
		}
		s.want(s.api("PUT", "/family-members/"+created.ID, p.Token, upd), 200).decode(t, &got)
		if got.Name != "Mina R." {
			t.Fatalf("name after update: %q", got.Name)
		}
		var list struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		s.want(s.api("GET", "/family-members/", p.Token, nil), 200).decode(t, &list)
		if len(list.Items) != 1 || list.Items[0].ID != created.ID {
			t.Fatalf("list: %+v", list)
		}
	})

	t.Run("member limit is enforced", func(t *testing.T) {
		var n struct {
			Items []struct{} `json:"items"`
			Limit int        `json:"limit"`
		}
		s.want(s.api("GET", "/family-members/", p.Token, nil), 200).decode(t, &n)
		for i := len(n.Items); i < n.Limit; i++ {
			s.addChild(p.Token, fmt.Sprintf("Kid%d", i))
		}
		if r := s.api("POST", "/family-members/", p.Token, childBody("One too many")); r.Status < 400 || r.Status >= 500 {
			t.Fatalf("over the limit: status %d %s", r.Status, r.Body)
		}
	})

	t.Run("delete", func(t *testing.T) {
		s.want(s.api("DELETE", "/family-members/"+created.ID, p.Token, nil), 204)
		if r := s.api("GET", "/family-members/"+created.ID, p.Token, nil); r.Status != 404 {
			t.Fatalf("after delete: %d", r.Status)
		}
		if r := s.api("DELETE", "/family-members/"+created.ID, p.Token, nil); r.Status != 404 {
			t.Fatalf("second delete: %d", r.Status)
		}
	})
}

// One parent must never be able to see or change another parent's child.
func TestFamilyIsolationBetweenParents(t *testing.T) {
	s := newStack(t)
	owner := s.signUp("Owner", "owner@example.com")
	other := s.signUp("Other", "other@example.com")
	child := s.addChild(owner.Token, "Private Child")

	for name, r := range map[string]resp{
		"get":    s.api("GET", "/family-members/"+child, other.Token, nil),
		"update": s.api("PUT", "/family-members/"+child, other.Token, childBody("Hijacked")),
		"delete": s.api("DELETE", "/family-members/"+child, other.Token, nil),
	} {
		if r.Status != 404 {
			t.Errorf("%s by another parent: status %d, want 404 (%s)", name, r.Status, r.Body)
		}
	}

	var list struct {
		Items []struct{} `json:"items"`
	}
	s.want(s.api("GET", "/family-members/", other.Token, nil), 200).decode(t, &list)
	if len(list.Items) != 0 {
		t.Errorf("other parent sees %d members", len(list.Items))
	}

	var got struct {
		Name string `json:"name"`
	}
	s.want(s.api("GET", "/family-members/"+child, owner.Token, nil), 200).decode(t, &got)
	if got.Name != "Private Child" {
		t.Errorf("owner's child was changed: %q", got.Name)
	}
}
