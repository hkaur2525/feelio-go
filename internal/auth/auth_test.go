package auth

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const secret = "0123456789abcdef0123456789abcdef"

func TestPasswordHashVerify(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword("correct horse battery", h); err != nil || !ok {
		t.Fatalf("expected match, ok=%v err=%v", ok, err)
	}
	if ok, _ := VerifyPassword("wrong", h); ok {
		t.Fatal("wrong password matched")
	}
	h2, _ := HashPassword("correct horse battery")
	if h == h2 {
		t.Fatal("hashes must be salted")
	}
	if _, err := VerifyPassword("x", "not-a-hash"); err == nil {
		t.Fatal("expected error for malformed hash")
	}
}

func TestAccessTokenRoundTrip(t *testing.T) {
	tk := NewTokens(secret)
	id := uuid.New()
	s, exp, err := tk.IssueAccess(id, 3)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(exp); d < 6*24*time.Hour || d > AccessTTL {
		t.Fatalf("unexpected ttl %v", d)
	}
	gotID, tv, err := tk.ParseAccess(s)
	if err != nil || gotID != id || tv != 3 {
		t.Fatalf("got %v %v %v", gotID, tv, err)
	}
}

func TestAccessTokenExpired(t *testing.T) {
	now := time.Now()
	issuer := NewTokens(secret).WithClock(func() time.Time { return now.Add(-8 * 24 * time.Hour) })
	s, _, _ := issuer.IssueAccess(uuid.New(), 0)
	if _, _, err := NewTokens(secret).ParseAccess(s); err == nil {
		t.Fatal("expected expired token to be rejected")
	}
}

func TestWrongSecretAndAlgorithm(t *testing.T) {
	s, _, _ := NewTokens(secret).IssueAccess(uuid.New(), 0)
	if _, _, err := NewTokens("ffffffffffffffffffffffffffffffff").ParseAccess(s); err == nil {
		t.Fatal("expected signature failure")
	}
	// alg=none must be rejected.
	none := jwt.NewWithClaims(jwt.SigningMethodNone, Claims{RegisteredClaims: jwt.RegisteredClaims{
		Issuer: issuer, Subject: uuid.NewString(), Audience: jwt.ClaimStrings{audAccess},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}})
	raw, _ := none.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if _, _, err := NewTokens(secret).ParseAccess(raw); err == nil {
		t.Fatal("alg=none accepted")
	}
}

func TestTicketAndAccessAreNotInterchangeable(t *testing.T) {
	tk := NewTokens(secret)
	uid, cid, mid := uuid.New(), uuid.New(), uuid.New()
	ticket, err := tk.IssueTicket(uid, cid, mid, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := tk.ParseAccess(ticket); err == nil {
		t.Fatal("ticket accepted as access token")
	}
	access, _, _ := tk.IssueAccess(uid, 1)
	if _, err := tk.ParseTicket(access); err == nil {
		t.Fatal("access token accepted as ticket")
	}
	got, err := tk.ParseTicket(ticket)
	if err != nil || got.UserID != uid || got.CallID != cid || got.MemberID != mid || got.TokenVersion != 1 {
		t.Fatalf("bad ticket: %+v %v", got, err)
	}
}

func TestTicketExpiresQuickly(t *testing.T) {
	now := time.Now()
	old := NewTokens(secret).WithClock(func() time.Time { return now.Add(-time.Minute) })
	s, _ := old.IssueTicket(uuid.New(), uuid.New(), uuid.New(), 0)
	if _, err := NewTokens(secret).ParseTicket(s); err == nil {
		t.Fatal("expired ticket accepted")
	}
}
