package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/store"
	"github.com/hkaur2525/feelio/internal/testdb"
)

// Runs the real handlers against real PostgreSQL + the sqlc queries.
func TestAuthFlowAgainstPostgres(t *testing.T) {
	pool := testdb.New(t)
	a := New(store.New(pool), auth.NewTokens(testSecret), slog.New(slog.NewTextHandler(io.Discard, nil)), false)
	h := a.Routes(nil)

	sr := signUp(t, h, "Real.User@Example.com")
	if sr.User.Email != "real.user@example.com" {
		t.Fatalf("email not normalized: %s", sr.User.Email)
	}

	// Duplicate (case-insensitive via citext) -> 409 from a real unique violation.
	rec := do(t, h, "POST", "/auth/signup", "", map[string]string{"name": "X", "email": "REAL.USER@example.com", "password": "password123"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate signup: %d %s", rec.Code, rec.Body.String())
	}

	if rec := do(t, h, "POST", "/auth/signin", "", map[string]string{"email": "real.user@EXAMPLE.com", "password": "password123"}); rec.Code != 200 {
		t.Fatalf("signin: %d %s", rec.Code, rec.Body.String())
	}

	// Profile update with clearing semantics persisted in the database.
	rec = do(t, h, "PATCH", "/me", sr.Token, map[string]string{"phone": "+1 555 0100", "country": "US"})
	var u UserDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &u)
	if rec.Code != 200 || u.Phone == nil || *u.Phone != "+1 555 0100" {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(t, h, "PATCH", "/me", sr.Token, map[string]string{"phone": ""})
	_ = json.Unmarshal(rec.Body.Bytes(), &u)
	if u.Phone != nil || u.Country == nil || *u.Country != "US" {
		t.Fatalf("clear phone: %+v", u)
	}

	// Consent is recorded once.
	rec = do(t, h, "POST", "/me/consent", sr.Token, nil)
	var c1, c2 UserDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &c1)
	_ = json.Unmarshal(do(t, h, "POST", "/me/consent", sr.Token, nil).Body.Bytes(), &c2)
	if c1.CallConsentAt == nil || !c1.CallConsentAt.Equal(*c2.CallConsentAt) {
		t.Fatalf("consent not idempotent: %v %v", c1.CallConsentAt, c2.CallConsentAt)
	}

	// Logout revokes the token in the database.
	if rec := do(t, h, "POST", "/auth/logout", sr.Token, nil); rec.Code != 204 {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/me", sr.Token, nil); rec.Code != 401 {
		t.Fatalf("token should be revoked, got %d", rec.Code)
	}
}
