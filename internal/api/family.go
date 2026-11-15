package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hkaur2525/feelio/internal/httpx"
	"github.com/hkaur2525/feelio/internal/profile"
	"github.com/hkaur2525/feelio/internal/store"
)

// MaxFamilyMembers bounds how many profiles one account can hold.
const MaxFamilyMembers = 20

// FamilyStore is the persistence the family handlers need (satisfied by *store.Queries).
type FamilyStore interface {
	CreateFamilyMember(ctx context.Context, arg store.CreateFamilyMemberParams) (store.FamilyMember, error)
	ListFamilyMembers(ctx context.Context, ownerID uuid.UUID) ([]store.FamilyMember, error)
	GetFamilyMember(ctx context.Context, arg store.GetFamilyMemberParams) (store.FamilyMember, error)
	UpdateFamilyMember(ctx context.Context, arg store.UpdateFamilyMemberParams) (store.FamilyMember, error)
	DeleteFamilyMember(ctx context.Context, arg store.DeleteFamilyMemberParams) (int64, error)
	CountFamilyMembers(ctx context.Context, ownerID uuid.UUID) (int64, error)
}

// WithFamily enables the /family-members routes.
func (a *API) WithFamily(fs FamilyStore, cfg *profile.Config) *API {
	a.Family, a.Profile = fs, cfg
	return a
}

// FamilyMemberDTO is the API shape of a family member.
type FamilyMemberDTO struct {
	ID                   string          `json:"id"`
	Name                 string          `json:"name"`
	DateOfBirth          string          `json:"date_of_birth"` // YYYY-MM-DD
	Age                  int             `json:"age"`
	Profile              json.RawMessage `json:"profile"`
	Interests            json.RawMessage `json:"interests"`
	PsychologicalProfile json.RawMessage `json:"psychological_profile"`
	SocialNeeds          json.RawMessage `json:"social_needs"`
	CreatedAt            time.Time       `json:"created_at"`
	UpdatedAt            time.Time       `json:"updated_at"`
}

const dateLayout = "2006-01-02"

// AgeOn returns the whole-year age of someone born on dob, as of now.
func AgeOn(dob, now time.Time) int {
	age := now.Year() - dob.Year()
	if now.Month() < dob.Month() || (now.Month() == dob.Month() && now.Day() < dob.Day()) {
		age--
	}
	return age
}

func toFamilyDTO(m store.FamilyMember) FamilyMemberDTO {
	return FamilyMemberDTO{
		ID: m.ID.String(), Name: m.Name, DateOfBirth: m.DateOfBirth.Format(dateLayout),
		Age: AgeOn(m.DateOfBirth, time.Now().UTC()), Profile: m.Profile, Interests: m.Interests,
		PsychologicalProfile: m.PsychologicalProfile, SocialNeeds: m.SocialNeeds,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

type familyInput struct {
	Name                 string          `json:"name"`
	DateOfBirth          string          `json:"date_of_birth"`
	Profile              json.RawMessage `json:"profile"`
	Interests            json.RawMessage `json:"interests"`
	PsychologicalProfile json.RawMessage `json:"psychological_profile"`
	SocialNeeds          json.RawMessage `json:"social_needs"`
}

// validated is a familyInput after validation, ready to store.
type validated struct {
	name                                         string
	dob                                          time.Time
	profile, interests, psychological, socialNds json.RawMessage
}

func (a *API) validateFamilyInput(in familyInput) (validated, map[string]string) {
	fields := map[string]string{}
	var v validated

	v.name = strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(v.name); n < 1 || n > 100 {
		fields["name"] = "Enter a first name (up to 100 characters)."
	}

	dob, err := time.Parse(dateLayout, in.DateOfBirth)
	now := time.Now().UTC()
	switch {
	case err != nil:
		fields["date_of_birth"] = "Enter a valid date of birth."
	case dob.After(now):
		fields["date_of_birth"] = "Date of birth can't be in the future."
	case AgeOn(dob, now) > 120:
		fields["date_of_birth"] = "Enter a valid date of birth."
	default:
		v.dob = dob
	}

	check := func(storeName string, raw json.RawMessage, dst *json.RawMessage) {
		out, errs := a.Profile.Validate(storeName, raw)
		for k, msg := range errs {
			fields[k] = msg
		}
		*dst = out
	}
	check("profile", in.Profile, &v.profile)
	check("interests", in.Interests, &v.interests)
	check("psychological_profile", in.PsychologicalProfile, &v.psychological)
	check("social_needs", in.SocialNeeds, &v.socialNds)
	return v, fields
}

func (a *API) familyRoutes(r chi.Router) {
	r.Get("/", a.listFamily)
	r.Post("/", a.createFamily)
	r.Get("/{id}", a.getFamily)
	r.Put("/{id}", a.updateFamily)
	r.Delete("/{id}", a.deleteFamily)
}

func (a *API) listFamily(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	rows, err := a.Family.ListFamilyMembers(r.Context(), u.ID)
	if err != nil {
		a.internalError(w, r, "list family", err)
		return
	}
	out := make([]FamilyMemberDTO, 0, len(rows))
	for _, m := range rows {
		out = append(out, toFamilyDTO(m))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": out, "limit": MaxFamilyMembers})
}

func (a *API) createFamily(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	var in familyInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "Invalid request body.")
		return
	}
	v, fields := a.validateFamilyInput(in)
	if len(fields) > 0 {
		httpx.FieldError(w, fields)
		return
	}
	n, err := a.Family.CountFamilyMembers(r.Context(), u.ID)
	if err != nil {
		a.internalError(w, r, "count family", err)
		return
	}
	if n >= MaxFamilyMembers {
		httpx.Error(w, http.StatusConflict, "limit_reached", "You've reached the limit of 20 family members.")
		return
	}
	m, err := a.Family.CreateFamilyMember(r.Context(), store.CreateFamilyMemberParams{
		OwnerID: u.ID, Name: v.name, DateOfBirth: v.dob, Profile: v.profile, Interests: v.interests,
		PsychologicalProfile: v.psychological, SocialNeeds: v.socialNds,
	})
	if err != nil {
		a.internalError(w, r, "create family member", err)
		return
	}
	httpx.JSON(w, http.StatusCreated, toFamilyDTO(m))
}

func memberID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "not_found", "Family member not found.")
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) getFamily(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	id, ok := memberID(w, r)
	if !ok {
		return
	}
	m, err := a.Family.GetFamilyMember(r.Context(), store.GetFamilyMemberParams{ID: id, OwnerID: u.ID})
	if err != nil {
		a.familyErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, toFamilyDTO(m))
}

func (a *API) updateFamily(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	id, ok := memberID(w, r)
	if !ok {
		return
	}
	var in familyInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "Invalid request body.")
		return
	}
	v, fields := a.validateFamilyInput(in)
	if len(fields) > 0 {
		httpx.FieldError(w, fields)
		return
	}
	m, err := a.Family.UpdateFamilyMember(r.Context(), store.UpdateFamilyMemberParams{
		ID: id, OwnerID: u.ID, Name: v.name, DateOfBirth: v.dob, Profile: v.profile, Interests: v.interests,
		PsychologicalProfile: v.psychological, SocialNeeds: v.socialNds,
	})
	if err != nil {
		a.familyErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, toFamilyDTO(m))
}

func (a *API) deleteFamily(w http.ResponseWriter, r *http.Request) {
	u, _ := CurrentUser(r.Context())
	id, ok := memberID(w, r)
	if !ok {
		return
	}
	n, err := a.Family.DeleteFamilyMember(r.Context(), store.DeleteFamilyMemberParams{ID: id, OwnerID: u.ID})
	if err != nil {
		a.internalError(w, r, "delete family member", err)
		return
	}
	if n == 0 {
		httpx.Error(w, http.StatusNotFound, "not_found", "Family member not found.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// familyErr maps "no rows" (missing or owned by someone else) to 404, so a
// caller can't tell the difference.
func (a *API) familyErr(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "not_found", "Family member not found.")
		return
	}
	a.internalError(w, r, "family member query", err)
}
