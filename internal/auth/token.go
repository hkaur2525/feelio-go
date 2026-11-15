package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	issuer = "feelio"
	// AccessTTL is the lifetime of an access token (single long-lived token, no refresh).
	AccessTTL = 7 * 24 * time.Hour
	// TicketTTL is the lifetime of a WebSocket call ticket.
	TicketTTL = 30 * time.Second

	audAccess = "access"
	audTicket = "ws-ticket"
)

// ErrInvalidToken is returned for any token that fails validation.
var ErrInvalidToken = errors.New("invalid token")

// Claims are the custom JWT claims.
type Claims struct {
	// TokenVersion must match users.token_version; bumping it revokes tokens.
	TokenVersion int32 `json:"tv"`
	// CallID / MemberID are set only on WebSocket tickets.
	CallID   string `json:"call,omitempty"`
	MemberID string `json:"member,omitempty"`
	jwt.RegisteredClaims
}

// Tokens issues and validates HS256 JWTs.
type Tokens struct {
	secret []byte
	now    func() time.Time
}

// NewTokens creates a Tokens using secret (>= 32 bytes recommended).
func NewTokens(secret string) *Tokens {
	return &Tokens{secret: []byte(secret), now: time.Now}
}

// WithClock returns a copy using now as the clock (tests).
func (t *Tokens) WithClock(now func() time.Time) *Tokens {
	c := *t
	c.now = now
	return &c
}

// IssueAccess returns a signed access token for the user.
func (t *Tokens) IssueAccess(userID uuid.UUID, tokenVersion int32) (string, time.Time, error) {
	exp := t.now().Add(AccessTTL)
	s, err := t.sign(Claims{
		TokenVersion:     tokenVersion,
		RegisteredClaims: t.registered(userID, audAccess, exp),
	})
	return s, exp, err
}

// ParseAccess validates an access token and returns the user id and token version.
func (t *Tokens) ParseAccess(raw string) (uuid.UUID, int32, error) {
	c, err := t.parse(raw, audAccess)
	if err != nil {
		return uuid.Nil, 0, err
	}
	id, err := uuid.Parse(c.Subject)
	if err != nil {
		return uuid.Nil, 0, ErrInvalidToken
	}
	return id, c.TokenVersion, nil
}

// IssueTicket returns a short-lived, stateless ticket authorising one WebSocket
// connection for the given call.
func (t *Tokens) IssueTicket(userID, callID, memberID uuid.UUID, tokenVersion int32) (string, error) {
	return t.sign(Claims{
		TokenVersion:     tokenVersion,
		CallID:           callID.String(),
		MemberID:         memberID.String(),
		RegisteredClaims: t.registered(userID, audTicket, t.now().Add(TicketTTL)),
	})
}

// Ticket is a parsed WebSocket ticket.
type Ticket struct {
	UserID, CallID, MemberID uuid.UUID
	TokenVersion             int32
}

// ParseTicket validates a WebSocket ticket.
func (t *Tokens) ParseTicket(raw string) (Ticket, error) {
	c, err := t.parse(raw, audTicket)
	if err != nil {
		return Ticket{}, err
	}
	uid, e1 := uuid.Parse(c.Subject)
	cid, e2 := uuid.Parse(c.CallID)
	mid, e3 := uuid.Parse(c.MemberID)
	if err := errors.Join(e1, e2, e3); err != nil {
		return Ticket{}, ErrInvalidToken
	}
	return Ticket{UserID: uid, CallID: cid, MemberID: mid, TokenVersion: c.TokenVersion}, nil
}

func (t *Tokens) registered(userID uuid.UUID, aud string, exp time.Time) jwt.RegisteredClaims {
	now := t.now()
	return jwt.RegisteredClaims{
		Issuer:    issuer,
		Subject:   userID.String(),
		Audience:  jwt.ClaimStrings{aud},
		IssuedAt:  jwt.NewNumericDate(now),
		NotBefore: jwt.NewNumericDate(now.Add(-5 * time.Second)),
		ExpiresAt: jwt.NewNumericDate(exp),
		ID:        uuid.NewString(),
	}
}

func (t *Tokens) sign(c Claims) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(t.secret)
}

func (t *Tokens) parse(raw, aud string) (*Claims, error) {
	var c Claims
	tok, err := jwt.ParseWithClaims(raw, &c, func(*jwt.Token) (any, error) { return t.secret, nil },
		jwt.WithValidMethods([]string{"HS256"}),
		jwt.WithIssuer(issuer),
		jwt.WithAudience(aud),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(t.now),
	)
	if err != nil || !tok.Valid {
		return nil, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	return &c, nil
}
