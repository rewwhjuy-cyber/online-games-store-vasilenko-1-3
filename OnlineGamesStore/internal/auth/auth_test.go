package auth

import (
	"testing"
	"time"
)

func TestPasswordHashAndCheck(t *testing.T) {
	h, e := HashPassword("CorrectHorse9!")
	if e != nil {
		t.Fatal(e)
	}
	if !CheckPassword(h, "CorrectHorse9!") {
		t.Fatal("password should match")
	}
	if CheckPassword(h, "wrong") {
		t.Fatal("wrong password accepted")
	}
}
func TestJWTClaims(t *testing.T) {
	token, e := NewAccess("test-secret-long-enough", time.Minute, 42, "CUSTOMER")
	if e != nil {
		t.Fatal(e)
	}
	c, e := ParseAccess("test-secret-long-enough", token)
	if e != nil {
		t.Fatal(e)
	}
	if c.UserID != 42 || c.Role != "CUSTOMER" {
		t.Fatalf("unexpected claims: %+v", c)
	}
	if _, e = ParseAccess("wrong-secret", token); e == nil {
		t.Fatal("wrong secret accepted")
	}
}
func TestRefreshHash(t *testing.T) {
	raw, h, e := NewRefresh()
	if e != nil {
		t.Fatal(e)
	}
	if raw == "" || h == "" || h == raw {
		t.Fatal("refresh token/hash invalid")
	}
	if HashToken(raw) != h {
		t.Fatal("hash is not deterministic")
	}
}

func TestExpiredJWTRejected(t *testing.T) {
	token, err := NewAccess("test-secret-long-enough", -time.Minute, 7, "CUSTOMER")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseAccess("test-secret-long-enough", token); err == nil {
		t.Fatal("expired JWT accepted")
	}
}

func TestBearerParsing(t *testing.T) {
	if got := Bearer("Bearer abc.def"); got != "abc.def" {
		t.Fatalf("got %q", got)
	}
	if got := Bearer("Basic abc"); got != "" {
		t.Fatalf("unexpected token %q", got)
	}
}
