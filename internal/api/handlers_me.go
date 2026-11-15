package api

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/hkaur2525/feelio/internal/httpx"
	"github.com/hkaur2525/feelio/internal/store"
)

func (a *API) getMe(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	httpx.JSON(w, http.StatusOK, toUserDTO(u))
}

// optionalText trims s; empty becomes nil (NULL).
func optionalText(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

// patchMe updates the profile. Omitted fields are unchanged; an empty string clears an optional field.
func (a *API) patchMe(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	var in struct {
		Name    *string `json:"name"`
		Phone   *string `json:"phone"`
		Country *string `json:"country"`
		Address *string `json:"address"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "Invalid request body.")
		return
	}

	p := store.UpdateUserProfileParams{ID: u.ID, Name: u.Name, Phone: u.Phone, Country: u.Country, Address: u.Address}
	fields := map[string]string{}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if c := utf8.RuneCountInString(n); c < 1 || c > 100 {
			fields["name"] = "Enter your name (up to 100 characters)."
		}
		p.Name = n
	}
	check := func(key string, v *string, max int, dst **string) {
		if v == nil {
			return
		}
		t := optionalText(v)
		if t != nil && utf8.RuneCountInString(*t) > max {
			fields[key] = "Too long."
		}
		*dst = t
	}
	check("phone", in.Phone, 40, &p.Phone)
	check("country", in.Country, 80, &p.Country)
	check("address", in.Address, 500, &p.Address)
	if len(fields) > 0 {
		httpx.FieldError(w, fields)
		return
	}

	updated, err := a.Users.UpdateUserProfile(r.Context(), p)
	if err != nil {
		a.internalError(w, r, "update profile", err)
		return
	}
	httpx.JSON(w, http.StatusOK, toUserDTO(updated))
}

// postConsent records that the account holder accepted the AI call notice (idempotent).
func (a *API) postConsent(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	if err := a.Users.SetCallConsent(r.Context(), u.ID); err != nil {
		a.internalError(w, r, "set consent", err)
		return
	}
	fresh, err := a.Users.GetUserByID(r.Context(), u.ID)
	if err != nil {
		a.internalError(w, r, "reload user", err)
		return
	}
	httpx.JSON(w, http.StatusOK, toUserDTO(fresh))
}
