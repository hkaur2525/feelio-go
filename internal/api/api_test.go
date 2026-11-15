package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/store"
)

// fakeUsers is an in-memory UserStore.
type fakeUsers struct {
	mu    sync.Mutex
	byID  map[uuid.UUID]*store.User
	email map[string]uuid.UUID
}

func newFakeUsers() *fakeUsers {
	return &fakeUsers{byID: map[uuid.UUID]*store.User{}, email: map[string]uuid.UUID{}}
}

func (f *fakeUsers) CreateUser(_ context.Context, a store.CreateUserParams) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.email[a.Email]; ok {
		return store.User{}, &pgconn.PgError{Code: "23505"}
	}
	u := &store.User{ID: uuid.New(), Email: a.Email, PasswordHash: a.PasswordHash, Name: a.Name, CreatedAt: time.Now()}
	f.byID[u.ID], f.email[a.Email] = u, u.ID
	return *u, nil
}
func (f *fakeUsers) GetUserByEmail(_ context.Context, e string) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.email[e]; ok {
		return *f.byID[id], nil
	}
	return store.User{}, pgx.ErrNoRows
}
func (f *fakeUsers) GetUserByID(_ context.Context, id uuid.UUID) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.byID[id]; ok {
		return *u, nil
	}
	return store.User{}, pgx.ErrNoRows
}
func (f *fakeUsers) UpdateUserProfile(_ context.Context, a store.UpdateUserProfileParams) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := f.byID[a.ID]
	u.Name, u.Phone, u.Country, u.Address = a.Name, a.Phone, a.Country, a.Address
	return *u, nil
}
func (f *fakeUsers) UpdateUserPassword(_ context.Context, a store.UpdateUserPasswordParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := f.byID[a.ID]
	u.PasswordHash = a.PasswordHash
	u.TokenVersion++
	return nil
}
func (f *fakeUsers) BumpTokenVersion(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byID[id].TokenVersion++
	return nil
}
func (f *fakeUsers) SetCallConsent(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u := f.byID[id]; u.CallConsentAt == nil {
		now := time.Now()
		u.CallConsentAt = &now
	}
	return nil
}

const testSecret = "0123456789abcdef0123456789abcdef"

func newTestServer(t *testing.T) (http.Handler, *fakeUsers, *auth.Tokens) {
	t.Helper()
	fu := newFakeUsers()
	tokens := auth.NewTokens(testSecret)
	a := New(fu, tokens, slog.New(slog.NewTextHandler(io.Discard, nil)), false)
	return a.Routes(nil), fu, tokens
}

func do(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = "203.0.113.7:1234"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func signUp(t *testing.T, h http.Handler, email string) AuthResponse {
	t.Helper()
	rec := do(t, h, "POST", "/auth/signup", "", map[string]string{"name": "Pat", "email": email, "password": "password123"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("signup: %d %s", rec.Code, rec.Body.String())
	}
	var out AuthResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func TestSignUpSignInMe(t *testing.T) {
	h, _, _ := newTestServer(t)
	sr := signUp(t, h, "Pat@Example.com")
	if sr.User.Email != "pat@example.com" || sr.Token == "" {
		t.Fatalf("bad signup response: %+v", sr)
	}
	if strings.Contains(do(t, h, "GET", "/me", sr.Token, nil).Body.String(), "password") {
		t.Fatal("password leaked in /me")
	}

	rec := do(t, h, "POST", "/auth/signin", "", map[string]string{"email": "pat@example.com", "password": "password123"})
	if rec.Code != 200 {
		t.Fatalf("signin: %d %s", rec.Code, rec.Body.String())
	}
	var si AuthResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &si)
	if me := do(t, h, "GET", "/me", si.Token, nil); me.Code != 200 {
		t.Fatalf("me: %d", me.Code)
	}
}

func TestSignUpValidationAndDuplicate(t *testing.T) {
	h, _, _ := newTestServer(t)
	rec := do(t, h, "POST", "/auth/signup", "", map[string]string{"name": "", "email": "nope", "password": "short"})
	if rec.Code != 422 {
		t.Fatalf("expected 422, got %d", rec.Code)
	}
	for _, f := range []string{`"name"`, `"email"`, `"password"`} {
		if !strings.Contains(rec.Body.String(), f) {
			t.Errorf("missing field error %s in %s", f, rec.Body.String())
		}
	}
	signUp(t, h, "dup@example.com")
	rec = do(t, h, "POST", "/auth/signup", "", map[string]string{"name": "X", "email": "DUP@example.com", "password": "password123"})
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "email_taken") {
		t.Fatalf("expected 409 email_taken, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestSignInWrongPasswordAndUnknownUser(t *testing.T) {
	h, _, _ := newTestServer(t)
	signUp(t, h, "a@example.com")
	for _, c := range []map[string]string{
		{"email": "a@example.com", "password": "wrongpassword"},
		{"email": "ghost@example.com", "password": "password123"},
	} {
		rec := do(t, h, "POST", "/auth/signin", "", c)
		if rec.Code != 401 || !strings.Contains(rec.Body.String(), "invalid_credentials") {
			t.Fatalf("expected 401 for %v, got %d %s", c, rec.Code, rec.Body.String())
		}
	}
}

func TestMeRequiresValidToken(t *testing.T) {
	h, _, tokens := newTestServer(t)
	if rec := do(t, h, "GET", "/me", "", nil); rec.Code != 401 {
		t.Fatalf("no token: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/me", "garbage", nil); rec.Code != 401 {
		t.Fatalf("garbage token: %d", rec.Code)
	}
	// Expired token.
	old := tokens.WithClock(func() time.Time { return time.Now().Add(-8 * 24 * time.Hour) })
	sr := signUp(t, h, "e@example.com")
	uid := uuid.MustParse(sr.User.ID)
	expired, _, _ := old.IssueAccess(uid, 0)
	if rec := do(t, h, "GET", "/me", expired, nil); rec.Code != 401 {
		t.Fatalf("expired token: %d", rec.Code)
	}
}

func TestLogoutRevokesTokens(t *testing.T) {
	h, _, _ := newTestServer(t)
	sr := signUp(t, h, "l@example.com")
	if rec := do(t, h, "POST", "/auth/logout", sr.Token, nil); rec.Code != 204 {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/me", sr.Token, nil); rec.Code != 401 {
		t.Fatalf("revoked token still works: %d", rec.Code)
	}
}

func TestChangePasswordRevokesOldTokenAndReturnsNew(t *testing.T) {
	h, _, _ := newTestServer(t)
	sr := signUp(t, h, "c@example.com")

	bad := do(t, h, "POST", "/auth/change-password", sr.Token, map[string]string{"current_password": "nope", "new_password": "newpassword1"})
	if bad.Code != 422 {
		t.Fatalf("wrong current password: %d", bad.Code)
	}
	rec := do(t, h, "POST", "/auth/change-password", sr.Token, map[string]string{"current_password": "password123", "new_password": "newpassword1"})
	if rec.Code != 200 {
		t.Fatalf("change password: %d %s", rec.Code, rec.Body.String())
	}
	var nr AuthResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &nr)
	if do(t, h, "GET", "/me", sr.Token, nil).Code != 401 {
		t.Fatal("old token should be revoked")
	}
	if do(t, h, "GET", "/me", nr.Token, nil).Code != 200 {
		t.Fatal("new token should work")
	}
	if do(t, h, "POST", "/auth/signin", "", map[string]string{"email": "c@example.com", "password": "newpassword1"}).Code != 200 {
		t.Fatal("signin with new password failed")
	}
}

func TestPatchMe(t *testing.T) {
	h, _, _ := newTestServer(t)
	sr := signUp(t, h, "p@example.com")
	rec := do(t, h, "PATCH", "/me", sr.Token, map[string]string{"phone": " +1 555 0100 ", "country": "US", "address": "1 Main St"})
	if rec.Code != 200 {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	var u UserDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &u)
	if u.Phone == nil || *u.Phone != "+1 555 0100" || u.Name != "Pat" {
		t.Fatalf("unexpected user: %+v", u)
	}
	// Empty string clears; omitted fields untouched.
	rec = do(t, h, "PATCH", "/me", sr.Token, map[string]string{"phone": ""})
	_ = json.Unmarshal(rec.Body.Bytes(), &u)
	if u.Phone != nil || u.Country == nil {
		t.Fatalf("clear semantics wrong: %+v", u)
	}
	if rec := do(t, h, "PATCH", "/me", sr.Token, map[string]string{"name": "  "}); rec.Code != 422 {
		t.Fatalf("blank name: %d", rec.Code)
	}
}

func TestConsentIsIdempotent(t *testing.T) {
	h, _, _ := newTestServer(t)
	sr := signUp(t, h, "k@example.com")
	var first, second UserDTO
	_ = json.Unmarshal(do(t, h, "POST", "/me/consent", sr.Token, nil).Body.Bytes(), &first)
	_ = json.Unmarshal(do(t, h, "POST", "/me/consent", sr.Token, nil).Body.Bytes(), &second)
	if first.CallConsentAt == nil || !first.CallConsentAt.Equal(*second.CallConsentAt) {
		t.Fatalf("consent timestamp changed: %v vs %v", first.CallConsentAt, second.CallConsentAt)
	}
}

func TestAuthRateLimit(t *testing.T) {
	h, _, _ := newTestServer(t)
	var last int
	for i := 0; i < 15; i++ {
		last = do(t, h, "POST", "/auth/signin", "", map[string]string{"email": "x@example.com", "password": "password123"}).Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after burst, got %d", last)
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.1:99"
	r.Header.Set("X-Forwarded-For", "1.1.1.1, 2.2.2.2")
	if got := clientIP(r, false); got != "10.0.0.1" {
		t.Fatalf("untrusted: %s", got)
	}
	if got := clientIP(r, true); got != "2.2.2.2" {
		t.Fatalf("trusted should use rightmost: %s", got)
	}
}
