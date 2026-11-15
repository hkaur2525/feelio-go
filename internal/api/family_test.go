package api

import (
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/profile"
	"github.com/hkaur2525/feelio/internal/store"
	"github.com/hkaur2525/feelio/internal/testdb"
)

func newFamilyServer(t *testing.T) (http.Handler, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	q := store.New(pool)
	a := New(q, auth.NewTokens(testSecret), slog.New(slog.NewTextHandler(io.Discard, nil)), false).
		WithFamily(q, profile.MustLoad())
	return a.Routes(nil), pool
}

func validMember(name string) map[string]any {
	return map[string]any{
		"name":          name,
		"date_of_birth": "2016-04-12",
		"profile":       map[string]any{"relationship": "Child", "is_student": true, "grade": "4th", "language": "English"},
		"interests":     map[string]any{"hobbies": []string{"Lego", "swimming"}, "favorite_food": "pasta"},
		"psychological_profile": map[string]any{
			"temperament":   map[string]any{"anger_frequency": 4, "calm_down_speed": 2},
			"communication": map[string]any{"talkativeness": 5, "conflict_style": "Withdraw or go quiet"},
			"wellbeing":     map[string]any{"stressors": []string{"new school"}},
		},
		"social_needs": map[string]any{"belonging": 5, "one_on_one": 4},
	}
}

func TestFamilyMemberCRUDAgainstPostgres(t *testing.T) {
	h, _ := newFamilyServer(t)
	owner := signUp(t, h, "owner@example.com")

	rec := do(t, h, "POST", "/family-members/", owner.Token, validMember("Mia"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created FamilyMemberDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Name != "Mia" || created.DateOfBirth != "2016-04-12" || created.ID == "" {
		t.Fatalf("unexpected: %+v", created)
	}
	if want := AgeOn(time.Date(2016, 4, 12, 0, 0, 0, 0, time.UTC), time.Now().UTC()); created.Age != want {
		t.Fatalf("age = %d, want %d", created.Age, want)
	}
	// JSONB sections round-trip with schema_version.
	var temp struct {
		Temperament map[string]int `json:"temperament"`
		Version     int            `json:"schema_version"`
	}
	_ = json.Unmarshal(created.PsychologicalProfile, &temp)
	if temp.Version != 1 || temp.Temperament["anger_frequency"] != 4 {
		t.Fatalf("psychological_profile = %s", created.PsychologicalProfile)
	}

	// List + get.
	rec = do(t, h, "GET", "/family-members/", owner.Token, nil)
	var list struct {
		Items []FamilyMemberDTO `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if rec.Code != 200 || len(list.Items) != 1 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, "GET", "/family-members/"+created.ID, owner.Token, nil); rec.Code != 200 {
		t.Fatalf("get: %d", rec.Code)
	}

	// Update (full replace).
	upd := validMember("Mia R.")
	upd["social_needs"] = map[string]any{"autonomy": 5}
	rec = do(t, h, "PUT", "/family-members/"+created.ID, owner.Token, upd)
	var updated FamilyMemberDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if rec.Code != 200 || updated.Name != "Mia R." || strings.Contains(string(updated.SocialNeeds), "belonging") {
		t.Fatalf("update: %d %s", rec.Code, rec.Body.String())
	}

	// Another account can neither see, change nor delete it: always 404.
	other := signUp(t, h, "other@example.com")
	for _, c := range []struct{ method, body string }{{"GET", ""}, {"PUT", "x"}, {"DELETE", ""}} {
		var body any
		if c.body != "" {
			body = validMember("Hacked")
		}
		if rec := do(t, h, c.method, "/family-members/"+created.ID, other.Token, body); rec.Code != 404 {
			t.Errorf("%s by other user: %d, want 404", c.method, rec.Code)
		}
	}
	rec = do(t, h, "GET", "/family-members/", other.Token, nil)
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("other user's list should be empty: %s", rec.Body.String())
	}

	// Delete.
	if rec := do(t, h, "DELETE", "/family-members/"+created.ID, owner.Token, nil); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/family-members/"+created.ID, owner.Token, nil); rec.Code != 404 {
		t.Fatalf("get after delete: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/family-members/not-a-uuid", owner.Token, nil); rec.Code != 404 {
		t.Fatalf("bad id: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/family-members/", "", nil); rec.Code != 401 {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}
}

func TestFamilyMemberValidation(t *testing.T) {
	h, _ := newFamilyServer(t)
	owner := signUp(t, h, "v@example.com")

	future := time.Now().UTC().AddDate(0, 0, 2).Format("2006-01-02")
	cases := map[string]struct {
		mut func(m map[string]any)
		key string
	}{
		"blank name":    {func(m map[string]any) { m["name"] = "  " }, "name"},
		"bad dob":       {func(m map[string]any) { m["date_of_birth"] = "12/04/2016" }, "date_of_birth"},
		"future dob":    {func(m map[string]any) { m["date_of_birth"] = future }, "date_of_birth"},
		"ancient dob":   {func(m map[string]any) { m["date_of_birth"] = "1850-01-01" }, "date_of_birth"},
		"bad scale":     {func(m map[string]any) { m["social_needs"] = map[string]any{"belonging": 9} }, "social_needs.belonging"},
		"unknown field": {func(m map[string]any) { m["profile"] = map[string]any{"ssn": "123"} }, "profile.ssn"},
		"bad enum":      {func(m map[string]any) { m["profile"] = map[string]any{"relationship": "Robot"} }, "profile.relationship"},
		"nested unknown": {func(m map[string]any) {
			m["psychological_profile"] = map[string]any{"wellbeing": map[string]any{"x": 1}}
		}, "psychological_profile.wellbeing.x"},
	}
	for name, c := range cases {
		m := validMember("Kid")
		c.mut(m)
		rec := do(t, h, "POST", "/family-members/", owner.Token, m)
		if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"`+c.key+`"`) {
			t.Errorf("%s: got %d %s, want 422 with %s", name, rec.Code, rec.Body.String(), c.key)
		}
	}
	// Unknown top-level request field is rejected too.
	m := validMember("Kid")
	m["admin"] = true
	if rec := do(t, h, "POST", "/family-members/", owner.Token, m); rec.Code != 400 {
		t.Errorf("unknown top-level field: %d", rec.Code)
	}
	// Minimal member (only required columns) is fine.
	if rec := do(t, h, "POST", "/family-members/", owner.Token, map[string]any{"name": "Min", "date_of_birth": "2010-01-01"}); rec.Code != 201 {
		t.Errorf("minimal member: %d %s", rec.Code, rec.Body.String())
	}
}

func TestFamilyMemberLimitAndCascade(t *testing.T) {
	h, pool := newFamilyServer(t)
	owner := signUp(t, h, "limit@example.com")
	for i := 0; i < MaxFamilyMembers; i++ {
		rec := do(t, h, "POST", "/family-members/", owner.Token, map[string]any{"name": fmt.Sprintf("P%d", i), "date_of_birth": "2000-01-01"})
		if rec.Code != 201 {
			t.Fatalf("create %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := do(t, h, "POST", "/family-members/", owner.Token, map[string]any{"name": "Over", "date_of_birth": "2000-01-01"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "limit_reached") {
		t.Fatalf("over limit: %d %s", rec.Code, rec.Body.String())
	}

	// Deleting the user cascades to their family members.
	if _, err := pool.Exec(t.Context(), `DELETE FROM users WHERE id = $1`, uuid.MustParse(owner.User.ID)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM family_members`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("family_members should be empty after user delete: n=%d err=%v", n, err)
	}
}
