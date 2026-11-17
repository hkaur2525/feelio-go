//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
)

func TestAuthLifecycle(t *testing.T) {
	s := newStack(t)

	t.Run("signup validates input", func(t *testing.T) {
		r := s.api("POST", "/auth/signup", "", map[string]string{"name": "", "email": "not-an-email", "password": "short"})
		if r.Status != http.StatusUnprocessableEntity {
			t.Fatalf("status %d: %s", r.Status, r.Body)
		}
		f := r.errFields()
		for _, k := range []string{"name", "email", "password"} {
			if f[k] == "" {
				t.Errorf("no field error for %q: %v", k, f)
			}
		}
	})

	parent := s.signUp("Pat Parent", "Pat.Parent@Example.com")
	if parent.Email != "pat.parent@example.com" {
		t.Fatalf("email not normalised: %q", parent.Email)
	}

	t.Run("me needs a valid token", func(t *testing.T) {
		s.want(s.api("GET", "/me", parent.Token, nil), 200)
		if r := s.api("GET", "/me", "", nil); r.Status != 401 {
			t.Errorf("no token: %d", r.Status)
		}
		if r := s.api("GET", "/me", "garbage.token.value", nil); r.Status != 401 {
			t.Errorf("bad token: %d", r.Status)
		}
	})

	t.Run("duplicate email is rejected case-insensitively", func(t *testing.T) {
		r := s.api("POST", "/auth/signup", "", map[string]string{"name": "X", "email": "PAT.PARENT@example.com", "password": testPassword})
		if r.Status != http.StatusConflict || r.errCode() != "email_taken" {
			t.Fatalf("got %d %s", r.Status, r.Body)
		}
	})

	t.Run("bad credentials do not reveal whether the account exists", func(t *testing.T) {
		wrongPw := s.api("POST", "/auth/signin", "", map[string]string{"email": parent.Email, "password": "wrong-password"})
		noUser := s.api("POST", "/auth/signin", "", map[string]string{"email": "nobody@example.com", "password": "wrong-password"})
		if wrongPw.Status != 401 || noUser.Status != 401 {
			t.Fatalf("statuses %d / %d", wrongPw.Status, noUser.Status)
		}
		if string(wrongPw.Body) != string(noUser.Body) {
			t.Errorf("responses differ:\n%s\n%s", wrongPw.Body, noUser.Body)
		}
	})

	t.Run("profile update and consent", func(t *testing.T) {
		var u struct {
			Phone         *string `json:"phone"`
			CallConsentAt *string `json:"call_consent_at"`
		}
		s.want(s.api("PATCH", "/me", parent.Token, map[string]string{"phone": "+1 555 0100"}), 200).decode(t, &u)
		if u.Phone == nil || *u.Phone != "+1 555 0100" {
			t.Fatalf("phone not saved: %+v", u)
		}
		if u.CallConsentAt != nil {
			t.Fatal("consent must start empty")
		}
		var c1, c2 struct {
			CallConsentAt *string `json:"call_consent_at"`
		}
		s.want(s.api("POST", "/me/consent", parent.Token, nil), 200).decode(t, &c1)
		s.want(s.api("POST", "/me/consent", parent.Token, nil), 200).decode(t, &c2)
		if c1.CallConsentAt == nil || c2.CallConsentAt == nil || *c1.CallConsentAt != *c2.CallConsentAt {
			t.Fatalf("consent should be recorded once: %v %v", c1.CallConsentAt, c2.CallConsentAt)
		}
	})

	t.Run("change password signs out old tokens", func(t *testing.T) {
		const newPw = "a brand new passphrase"
		bad := s.api("POST", "/auth/change-password", parent.Token, map[string]string{"current_password": "nope", "new_password": newPw})
		if bad.Status != 422 || bad.errFields()["current_password"] == "" {
			t.Fatalf("wrong current password: %d %s", bad.Status, bad.Body)
		}
		var out struct {
			Token string `json:"token"`
		}
		s.want(s.api("POST", "/auth/change-password", parent.Token, map[string]string{"current_password": testPassword, "new_password": newPw}), 200).decode(t, &out)

		if r := s.api("GET", "/me", parent.Token, nil); r.Status != 401 {
			t.Errorf("old token still works: %d", r.Status)
		}
		s.want(s.api("GET", "/me", out.Token, nil), 200)
		if r := s.api("POST", "/auth/signin", "", map[string]string{"email": parent.Email, "password": testPassword}); r.Status != 401 {
			t.Errorf("old password still works: %d", r.Status)
		}
		var in struct {
			Token string `json:"token"`
		}
		s.want(s.api("POST", "/auth/signin", "", map[string]string{"email": parent.Email, "password": newPw}), 200).decode(t, &in)

		t.Run("logout revokes the token", func(t *testing.T) {
			s.want(s.api("POST", "/auth/logout", in.Token, nil), 204)
			if r := s.api("GET", "/me", in.Token, nil); r.Status != 401 {
				t.Errorf("token still works after logout: %d", r.Status)
			}
		})
	})
}

func TestAuthRateLimit(t *testing.T) {
	s := newStack(t)
	limited := false
	for range 40 {
		r := s.raw("POST", "/api/v1/auth/signin", "", map[string]string{"email": "brute@example.com", "password": "guess-guess"})
		if r.Status == http.StatusTooManyRequests {
			limited = true
			if r.errCode() != "rate_limited" || r.Header.Get("Retry-After") == "" {
				t.Fatalf("429 without code or Retry-After: %v %s", r.Header, r.Body)
			}
			break
		}
		if r.Status != 401 {
			t.Fatalf("unexpected status %d: %s", r.Status, r.Body)
		}
	}
	if !limited {
		t.Fatal("40 rapid failed sign-ins were never rate limited")
	}
}

func TestMalformedBodiesAreRejected(t *testing.T) {
	s := newStack(t)
	p := s.signUp("Parent", "bodies@example.com")
	for name, path := range map[string]string{"signup": "/auth/signup", "signin": "/auth/signin"} {
		r := s.raw("POST", "/api/v1"+path, "", nil) // no body
		if r.Status != 400 && r.Status != 422 {
			t.Errorf("%s with no body: %d %s", name, r.Status, r.Body)
		}
	}
	huge := strings.Repeat("a", 2<<20)
	if r := s.api("PATCH", "/me", p.Token, map[string]string{"address": huge}); r.Status < 400 || r.Status >= 500 {
		t.Errorf("oversized body: status %d, want a 4xx", r.Status)
	}
}
