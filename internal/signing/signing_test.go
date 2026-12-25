package signing

import (
	"errors"
	"testing"
	"time"
)

func TestSigner(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	s := New(secret, "a")
	tok, err := s.Sign("hello", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := s.Verify(tok, &got); err != nil || got != "hello" {
		t.Fatalf("got %q, %v", got, err)
	}
	other, _ := New([]byte("ffffffffffffffffffffffffffffffff"), "a").Sign("hello", time.Minute)
	otherPurpose, _ := New(secret, "b").Sign("hello", time.Minute)
	for name, bad := range map[string]string{
		"empty": "", "no signature": "abc", "changed": "x" + tok[1:],
		"other secret": other, "other purpose": otherPurpose,
	} {
		if err := s.Verify(bad, &got); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	s.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if err := s.Verify(tok, &got); !errors.Is(err, ErrExpired) {
		t.Errorf("err = %v, want expired", err)
	}
}
