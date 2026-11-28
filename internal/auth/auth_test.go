package auth

import (
	"testing"
	"time"
)

func TestTokenRoundTrip(t *testing.T) {
	m := NewTokenManager("0123456789abcdef0123456789abcdef", time.Hour)
	tok, _, err := m.Issue(42, "alice", true)
	if err != nil {
		t.Fatal(err)
	}
	c, err := m.Parse(tok)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := c.UserID(); id != 42 || c.Username != "alice" || !c.IsAdmin {
		t.Fatalf("unexpected claims: %+v", c)
	}
	if _, err := NewTokenManager("another-secret-another-secret-xx", time.Hour).Parse(tok); err == nil {
		t.Fatal("token accepted with wrong secret")
	}
	if _, err := NewTokenManager("0123456789abcdef0123456789abcdef", -time.Minute).Parse(mustIssue(t)); err == nil {
		t.Fatal("expired token accepted")
	}
}

func mustIssue(t *testing.T) string {
	tok, _, err := NewTokenManager("0123456789abcdef0123456789abcdef", -time.Minute).Issue(1, "x", false)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestPassword(t *testing.T) {
	h, err := HashPassword("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "s3cret") || CheckPassword(h, "nope") {
		t.Fatal("password check mismatch")
	}
}
