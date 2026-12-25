package auth

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestPassword(t *testing.T) {
	h := HashPassword("correct horse")
	if h == HashPassword("correct horse") {
		t.Error("hashes are not salted")
	}
	if !CheckPassword(h, "correct horse") || CheckPassword(h, "wrong") || CheckPassword("", "") || CheckPassword("junk", "junk") {
		t.Error("password check is wrong")
	}
}

func TestRoles(t *testing.T) {
	order := []Role{Viewer, Developer, Admin, Owner}
	for i, have := range order {
		for j, need := range order {
			if have.Allows(need) != (i >= j) {
				t.Errorf("%s allows %s = %v", have, need, have.Allows(need))
			}
		}
	}
	if Role("").Allows(Viewer) || Role("x").Allows("y") {
		t.Error("an unknown role was allowed")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(2, time.Minute)
	if !l.Allow("a") || !l.Allow("a") || l.Allow("a") || !l.Allow("b") {
		t.Error("limit is not applied per key")
	}
	l.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if !l.Allow("a") {
		t.Error("the limit never resets")
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", "1.1.1.1, 2.2.2.2")
	if got := ClientIP(r, ""); got != "10.0.0.1" {
		t.Errorf("without a trusted header: %s", got)
	}
	if got := ClientIP(r, "X-Forwarded-For"); got != "2.2.2.2" {
		t.Errorf("with a trusted header: %s", got)
	}
}
