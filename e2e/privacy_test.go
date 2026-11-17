//go:build e2e

package e2e

import (
	"context"
	"strings"
	"testing"
)

// Product rule: audio is never stored, only text transcripts and summaries.
// This fails if someone adds an audio or binary column to any table.
func TestNoAudioStorageInSchema(t *testing.T) {
	s := newStack(t)
	rows, err := s.Pool.Query(context.Background(), `
		SELECT table_name, column_name, data_type
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name <> 'schema_migrations'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var table, col, typ string
		if err := rows.Scan(&table, &col, &typ); err != nil {
			t.Fatal(err)
		}
		n++
		low := strings.ToLower(col)
		if typ == "bytea" || strings.Contains(low, "audio") || strings.Contains(low, "recording") || strings.Contains(low, "wav") {
			t.Errorf("%s.%s (%s) looks like audio storage", table, col, typ)
		}
	}
	if n == 0 {
		t.Fatal("no columns found; the schema was not migrated")
	}
}

// The password hash and token version are server-only. They must not appear in
// any API response about the user.
func TestUserResponsesHideSecrets(t *testing.T) {
	s := newStack(t)
	p := s.signUp("Parent", "hide@example.com")
	r := s.want(s.api("GET", "/me", p.Token, nil), 200)
	body := strings.ToLower(string(r.Body))
	for _, banned := range []string{"password", "hash", "argon", "token_version"} {
		if strings.Contains(body, banned) {
			t.Errorf("/me response contains %q: %s", banned, r.Body)
		}
	}
}
