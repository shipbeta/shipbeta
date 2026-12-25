// Package mail sends email through an SMTP server.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Host     string // empty turns email off
	Port     int
	User     string
	Password string
	From     string // "ShipBeta <builds@example.com>" or just the address
	Name     string // how to introduce this server; the domain of From if empty
	Insecure bool   // allows sending without encryption, for a mail server on this machine
}

func (c Config) Enabled() bool { return c.Host != "" }

type Message struct {
	To, Subject, Text, HTML string
	Unsubscribe             string // a URL that also accepts the one-click POST of mail apps
}

// ParseAddress accepts "Name <user@example.com>" or a plain address.
func ParseAddress(s string) (name, address string, err error) {
	a, err := mail.ParseAddress(strings.TrimSpace(s))
	if err != nil || len(a.Address) > 254 || strings.ContainsAny(a.Address, " \t\r\n\"") {
		return "", "", errors.New("not an email address")
	}
	if _, domain, _ := strings.Cut(a.Address, "@"); !strings.Contains(domain, ".") && domain != "localhost" {
		return "", "", errors.New("not an email address")
	}
	return a.Name, a.Address, nil
}

// recipientError is the mail server's answer about one address.
type recipientError struct{ error }

func (e recipientError) Unwrap() error { return e.error }

// Permanent reports whether the address will never work, such as an unknown
// mailbox. Everything else can be fixed on our side, like a wrong password or a
// daily limit, so those emails are tried again.
func Permanent(err error) bool {
	var r recipientError
	var e *textproto.Error
	if !errors.As(err, &r) || !errors.As(err, &e) {
		return false
	}
	// 5.7 means a policy of the server, such as not accepting mail from us.
	return (e.Code == 550 || e.Code == 551 || e.Code == 553) && !strings.HasPrefix(e.Msg, "5.7")
}

// loginAuth is the older sign-in that some servers, such as Microsoft 365,
// offer instead of PLAIN.
type loginAuth struct {
	user, password string
	plain          smtp.Auth // for its check that the connection is encrypted
}

func (a loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if _, _, err := a.plain.Start(server); err != nil {
		return "", nil, err
	}
	return "LOGIN", nil, nil
}

func (a loginAuth) Next(prompt []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch p := strings.ToLower(string(prompt)); {
	case strings.HasPrefix(p, "user"):
		return []byte(a.user), nil
	case strings.HasPrefix(p, "pass"):
		return []byte(a.password), nil
	}
	return nil, errors.New("the mail server asked for something unexpected")
}

const timeout = 30 * time.Second

func (c Config) Send(ctx context.Context, m Message) error {
	fromName, from, err := ParseAddress(c.From)
	if err != nil {
		return fmt.Errorf("SHIPBETA_SMTP_FROM: %w", err)
	}
	_, to, err := ParseAddress(m.To)
	if err != nil {
		return err
	}
	body, err := build(m, mail.Address{Name: fromName, Address: from}, to)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var conn net.Conn
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	tlsConfig := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	if c.Port == 465 {
		conn, err = (&tls.Dialer{Config: tlsConfig}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connecting to the mail server: %w", err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	name := c.Name // some servers refuse "localhost"
	if name == "" {
		_, name, _ = strings.Cut(from, "@")
	}
	s, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Hello(name); err != nil {
		return err
	}
	if c.Port != 465 {
		if ok, _ := s.Extension("STARTTLS"); ok {
			if err := s.StartTLS(tlsConfig); err != nil {
				return fmt.Errorf("encrypting the connection to the mail server: %w", err)
			}
		} else if !c.Insecure {
			return errors.New("the mail server doesn't offer encryption. Use port 465, or set SHIPBETA_SMTP_INSECURE=true if it runs on this machine")
		}
	}
	if c.User != "" {
		signIn := smtp.PlainAuth("", c.User, c.Password, c.Host)
		if _, offered := s.Extension("AUTH"); !slices.Contains(strings.Fields(offered), "PLAIN") && slices.Contains(strings.Fields(offered), "LOGIN") {
			signIn = loginAuth{c.User, c.Password, signIn}
		}
		if err := s.Auth(signIn); err != nil {
			return fmt.Errorf("signing in to the mail server: %w", err)
		}
	}
	if err := s.Mail(from); err != nil {
		return err
	}
	if err := s.Rcpt(to); err != nil {
		return recipientError{err}
	}
	w, err := s.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(body); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	s.Quit() // the message is accepted, so a failure here doesn't matter
	return nil
}

func build(m Message, from mail.Address, to string) ([]byte, error) {
	var buf bytes.Buffer
	_, domain, _ := strings.Cut(from.Address, "@")
	mw := multipart.NewWriter(&buf)
	header := func(k, v string) {
		// Values come from app names, so a line break must not add a header.
		fmt.Fprintf(&buf, "%s: %s\r\n", k, strings.NewReplacer("\r", " ", "\n", " ").Replace(v))
	}
	header("From", from.String())
	header("To", (&mail.Address{Address: to}).String())
	header("Subject", mime.QEncoding.Encode("utf-8", strings.Join(strings.Fields(m.Subject), " ")))
	header("Date", time.Now().Format(time.RFC1123Z))
	header("Message-ID", "<"+strings.ToLower(rand.Text())+"@"+domain+">")
	header("Auto-Submitted", "auto-generated") // stops out-of-office replies
	if m.Unsubscribe != "" {
		header("List-Unsubscribe", "<"+m.Unsubscribe+">")
		header("List-Unsubscribe-Post", "List-Unsubscribe=One-Click")
	}
	header("MIME-Version", "1.0")
	header("Content-Type", `multipart/alternative; boundary="`+mw.Boundary()+`"`)
	buf.WriteString("\r\n")
	for _, p := range []struct{ kind, text string }{{"text/plain", m.Text}, {"text/html", m.HTML}} {
		part, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type": {p.kind + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
		if err != nil {
			return nil, err
		}
		qp := quotedprintable.NewWriter(part)
		if _, err := qp.Write([]byte(p.text)); err != nil {
			return nil, err
		}
		if err := qp.Close(); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
