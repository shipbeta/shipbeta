package testfiles

import (
	"bufio"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"net/textproto"
	"slices"
	"strings"
	"sync"
	"time"
)

// Mailbox is a mail server that keeps what it receives.
type Mailbox struct {
	Port           int
	l              net.Listener
	mu             sync.Mutex
	got            []Mail
	bad            []string
	auth, password string
	hello          string
}

type Mail struct {
	To, Subject, Text, HTML, Unsubscribe string
	Header                               mail.Header `json:"-"`
}

func NewMailbox() *Mailbox {
	l := must(net.Listen("tcp", "127.0.0.1:0"))
	m := &Mailbox{Port: l.Addr().(*net.TCPAddr).Port, l: l}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go m.serve(c)
		}
	}()
	return m
}

// Refuse makes an address answer with a permanent error.
func (m *Mailbox) Refuse(address string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bad = append(m.bad, address)
}

// RequireSignIn makes the server ask for a password with one mechanism, PLAIN or LOGIN.
func (m *Mailbox) RequireSignIn(mechanism, password string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.auth, m.password = mechanism, password
}

// Hello returns the name the last client introduced itself with.
func (m *Mailbox) Hello() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hello
}

func (m *Mailbox) refuses(address string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Contains(m.bad, address)
}

func (m *Mailbox) Close() { m.l.Close() }

func (m *Mailbox) All() []Mail {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.got)
}

func (m *Mailbox) serve(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	r := textproto.NewReader(bufio.NewReader(c))
	say := func(s string) { io.WriteString(c, s+"\r\n") }
	say("220 test")
	to := ""
	m.mu.Lock()
	auth, password := m.auth, m.password
	m.mu.Unlock()
	signedIn := auth == ""
	secret := func(s string) string { b, _ := base64.StdEncoding.DecodeString(s); return string(b) }
	for {
		line, err := r.ReadLine()
		if err != nil {
			return
		}
		switch verb, rest, _ := strings.Cut(line, " "); strings.ToUpper(verb) {
		case "EHLO":
			m.mu.Lock()
			m.hello = rest
			m.mu.Unlock()
			say("250-test")
			if auth != "" {
				say("250-AUTH " + auth)
			}
			say("250 8BITMIME")
		case "AUTH":
			got := ""
			mech, first, _ := strings.Cut(rest, " ")
			switch {
			case mech != auth:
				say("504 mechanism not supported")
				continue
			case mech == "PLAIN":
				got = secret(first)[strings.LastIndex(secret(first), "\x00")+1:]
			default:
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
				r.ReadLine()
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
				line, _ := r.ReadLine()
				got = secret(line)
			}
			if signedIn = got == password; signedIn {
				say("235 ok")
			} else {
				say("535 wrong password")
			}
		case "MAIL":
			if !signedIn {
				say("530 sign in first")
				continue
			}
			say("250 ok")
		case "RCPT":
			to = strings.Trim(strings.TrimPrefix(rest, "TO:"), "<>")
			if m.refuses(to) {
				say("550 no such user")
				continue
			}
			say("250 ok")
		case "DATA":
			say("354 go")
			raw, err := r.ReadDotBytes()
			if err != nil {
				return
			}
			m.keep(to, string(raw))
			say("250 ok")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (m *Mailbox) keep(to, raw string) {
	msg := must(mail.ReadMessage(strings.NewReader(raw)))
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		panic(err)
	}
	out := Mail{To: to, Header: msg.Header, Subject: must(new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))),
		Unsubscribe: strings.Trim(msg.Header.Get("List-Unsubscribe"), "<>")}
	parts := multipart.NewReader(msg.Body, params["boundary"])
	for i := range 2 {
		b := string(must(io.ReadAll(must(parts.NextPart()))))
		if i == 0 {
			out.Text = b
		} else {
			out.HTML = b
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.got = append(m.got, out)
}
