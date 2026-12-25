package mail

import (
	"strings"
	"testing"

	"github.com/shipbeta/shipbeta/internal/testfiles"
)

func TestSend(t *testing.T) {
	box := testfiles.NewMailbox()
	defer box.Close()
	box.Refuse("gone@example.com")
	c := Config{Host: "127.0.0.1", Port: box.Port, From: "Shïp <a@example.com>", Insecure: true}
	m := Message{To: "Ben <ben@example.com>", Subject: "Hi é\r\nBcc: evil@example.com", Text: "a\n.\nb " + strings.Repeat("ü", 100), HTML: "<b>x</b>", Unsubscribe: "https://x.example/u"}
	if err := c.Send(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	got := box.All()[0]
	if got.To != "ben@example.com" || got.Subject != "Hi é Bcc: evil@example.com" || got.Header.Get("Bcc") != "" ||
		got.HTML != "<b>x</b>" || got.Unsubscribe != "https://x.example/u" || strings.ReplaceAll(got.Text, "\r\n", "\n") != m.Text {
		t.Errorf("mail = %+v", got)
	}
	m.To = "gone@example.com"
	if err := c.Send(t.Context(), m); !Permanent(err) {
		t.Errorf("unknown mailbox: %v", err)
	}
	c.Insecure = false
	if err := c.Send(t.Context(), m); err == nil || Permanent(err) || !strings.Contains(err.Error(), "encryption") {
		t.Errorf("sent without encryption: %v", err)
	}
}

func TestParseAddress(t *testing.T) {
	for _, in := range []string{"ben@example.com", " Ben B <ben@example.com> ", `"B, en" <ben@example.com>`} {
		if _, a, err := ParseAddress(in); err != nil || a != "ben@example.com" {
			t.Errorf("%q = %q, %v", in, a, err)
		}
	}
	for _, in := range []string{"", "ben", "ben@", "ben@host", "a@b.c, d@e.f", "a@b.c\r\nBcc: x@y.z"} {
		if _, a, err := ParseAddress(in); err == nil {
			t.Errorf("%q was accepted as %q", in, a)
		}
	}
}

func TestSignIn(t *testing.T) {
	m := Message{To: "ben@example.com", Subject: "x", Text: "x", HTML: "x"}
	for _, mechanism := range []string{"PLAIN", "LOGIN"} { // Microsoft 365 only offers LOGIN
		box := testfiles.NewMailbox()
		defer box.Close()
		box.RequireSignIn(mechanism, "right")
		c := Config{Host: "127.0.0.1", Port: box.Port, User: "u", Password: "right", From: "a@example.com", Insecure: true, Name: "builds.example.com"}
		if err := c.Send(t.Context(), m); err != nil {
			t.Errorf("%s: %v", mechanism, err)
		}
		if box.Hello() != "builds.example.com" {
			t.Errorf("introduced itself as %q", box.Hello())
		}
		c.Password = "expired"
		if err := c.Send(t.Context(), m); err == nil || Permanent(err) {
			t.Errorf("%s: a wrong password can be fixed, so it isn't permanent: %v", mechanism, err)
		}
		c.Name = ""
		c.Send(t.Context(), m)
		if box.Hello() != "example.com" {
			t.Errorf("without a name, introduced itself as %q", box.Hello())
		}
	}
}
