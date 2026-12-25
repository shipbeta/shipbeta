package auth

import (
	"context"
	"errors"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestPassword(t *testing.T) {
	h := HashPassword("correct horse")
	if h == HashPassword("correct horse") {
		t.Error("hashes are not salted")
	}
	check := func(hash, password string) bool {
		ok, err := CheckPassword(t.Context(), hash, password)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !check(h, "correct horse") || check(h, "wrong") || check("", "") || check("junk", "junk") {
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

func TestClientIPWithSeparateHeaderLines(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Add("X-Forwarded-For", "6.6.6.6") // sent by the visitor
	r.Header.Add("X-Forwarded-For", "2.2.2.2") // added by the proxy
	if got := ClientIP(r, "X-Forwarded-For"); got != "2.2.2.2" {
		t.Errorf("a visitor chose their own address: %s", got)
	}
	r.Header.Set("X-Forwarded-For", "2001:db8:1:2:3::4")
	if got := ClientIP(r, "X-Forwarded-For"); got != "2001:db8:1:2::/64" {
		t.Errorf("IPv6 = %s", got)
	}
}

func TestDoesNotWorkForPeopleWhoLeft(t *testing.T) {
	for range cap(hashing) { // everyone is busy
		hashing <- struct{}{}
	}
	defer func() {
		for range cap(hashing) {
			<-hashing
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Hash(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestLimiterStaysSmall(t *testing.T) {
	l := NewLimiter(1, time.Hour)
	for i := range maxKeys + 5000 {
		l.Allow(strconv.Itoa(i))
	}
	if len(l.hits) > maxKeys {
		t.Errorf("%d keys", len(l.hits))
	}
}
