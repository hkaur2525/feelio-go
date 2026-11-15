package api

import (
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/httpx"
	"github.com/hkaur2525/feelio/internal/store"
)

const (
	minPasswordLen = 8
	maxPasswordLen = 128
)

// UserDTO is the user shape returned to clients (never includes the password hash).
type UserDTO struct {
	ID            string     `json:"id"`
	Email         string     `json:"email"`
	Name          string     `json:"name"`
	Phone         *string    `json:"phone"`
	Country       *string    `json:"country"`
	Address       *string    `json:"address"`
	CallConsentAt *time.Time `json:"call_consent_at"`
	CreatedAt     time.Time  `json:"created_at"`
}

func toUserDTO(u store.User) UserDTO {
	return UserDTO{
		ID: u.ID.String(), Email: u.Email, Name: u.Name, Phone: u.Phone, Country: u.Country,
		Address: u.Address, CallConsentAt: u.CallConsentAt, CreatedAt: u.CreatedAt,
	}
}

// AuthResponse is returned by sign-up, sign-in and change-password.
type AuthResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	User      UserDTO   `json:"user"`
}

func (a *API) authResponse(w http.ResponseWriter, r *http.Request, status int, u store.User) {
	tok, exp, err := a.Tokens.IssueAccess(u.ID, u.TokenVersion)
	if err != nil {
		a.internalError(w, r, "issue token", err)
		return
	}
	httpx.JSON(w, status, AuthResponse{Token: tok, ExpiresAt: exp, User: toUserDTO(u)})
}

func normalizeEmail(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || len(s) > 254 {
		return "", false
	}
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s || !strings.Contains(s[strings.LastIndex(s, "@"):], ".") {
		return "", false
	}
	return s, true
}

func validatePassword(p string) string {
	switch {
	case len(p) < minPasswordLen:
		return "Password must be at least 8 characters."
	case len(p) > maxPasswordLen:
		return "Password must be at most 128 characters."
	}
	return ""
}

func (a *API) signUp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "Invalid request body.")
		return
	}
	fields := map[string]string{}
	name := strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		fields["name"] = "Enter your name (up to 100 characters)."
	}
	email, ok := normalizeEmail(in.Email)
	if !ok {
		fields["email"] = "Enter a valid email address."
	}
	if msg := validatePassword(in.Password); msg != "" {
		fields["password"] = msg
	}
	if len(fields) > 0 {
		httpx.FieldError(w, fields)
		return
	}

	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		a.internalError(w, r, "hash password", err)
		return
	}
	u, err := a.Users.CreateUser(r.Context(), store.CreateUserParams{Email: email, PasswordHash: hash, Name: name})
	if err != nil {
		if isUniqueViolation(err) {
			httpx.JSON(w, http.StatusConflict, httpx.ErrorBody{Error: httpx.ErrorDetail{
				Code: "email_taken", Message: "An account with this email already exists.",
				Fields: map[string]string{"email": "An account with this email already exists."},
			}})
			return
		}
		a.internalError(w, r, "create user", err)
		return
	}
	a.authResponse(w, r, http.StatusCreated, u)
}

func (a *API) signIn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "Invalid request body.")
		return
	}
	const invalid = "Incorrect email or password."
	email, ok := normalizeEmail(in.Email)
	if !ok || in.Password == "" || len(in.Password) > maxPasswordLen {
		auth.DummyVerify(in.Password)
		httpx.Error(w, http.StatusUnauthorized, "invalid_credentials", invalid)
		return
	}
	u, err := a.Users.GetUserByEmail(r.Context(), email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			auth.DummyVerify(in.Password)
			httpx.Error(w, http.StatusUnauthorized, "invalid_credentials", invalid)
			return
		}
		a.internalError(w, r, "get user", err)
		return
	}
	match, err := auth.VerifyPassword(in.Password, u.PasswordHash)
	if err != nil {
		a.internalError(w, r, "verify password", err)
		return
	}
	if !match {
		httpx.Error(w, http.StatusUnauthorized, "invalid_credentials", invalid)
		return
	}
	a.authResponse(w, r, http.StatusOK, u)
}

// logout revokes every token issued to the user (all devices) by bumping token_version.
func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	if err := a.Users.BumpTokenVersion(r.Context(), u.ID); err != nil {
		a.internalError(w, r, "bump token version", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	var in struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "Invalid request body.")
		return
	}
	if msg := validatePassword(in.NewPassword); msg != "" {
		httpx.FieldError(w, map[string]string{"new_password": msg})
		return
	}
	match, err := auth.VerifyPassword(in.CurrentPassword, u.PasswordHash)
	if err != nil {
		a.internalError(w, r, "verify password", err)
		return
	}
	if !match {
		httpx.FieldError(w, map[string]string{"current_password": "Current password is incorrect."})
		return
	}
	hash, err := auth.HashPassword(in.NewPassword)
	if err != nil {
		a.internalError(w, r, "hash password", err)
		return
	}
	if err := a.Users.UpdateUserPassword(r.Context(), store.UpdateUserPasswordParams{ID: u.ID, PasswordHash: hash}); err != nil {
		a.internalError(w, r, "update password", err)
		return
	}
	// Reload so the new token carries the bumped token_version; other devices are signed out.
	fresh, err := a.Users.GetUserByID(r.Context(), u.ID)
	if err != nil {
		a.internalError(w, r, "reload user", err)
		return
	}
	a.authResponse(w, r, http.StatusOK, fresh)
}
