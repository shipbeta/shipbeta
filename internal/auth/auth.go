// Package auth hashes passwords, creates session tokens and slows down guessing.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

type Role string

const (
	Owner     Role = "owner"
	Admin     Role = "admin"
	Developer Role = "developer"
	Viewer    Role = "viewer"
)

var rank = map[Role]int{Viewer: 1, Developer: 2, Admin: 3, Owner: 4}

// Allows reports whether r may do something that needs at least the given role.
func (r Role) Allows(needed Role) bool { return rank[r] > 0 && rank[r] >= rank[needed] }

const (
	argonTime    = 2
	argonMemory  = 19 * 1024 // KiB, the OWASP recommendation for these settings
	argonThreads = 1
)

// Hashing uses a lot of memory on purpose, so only a few may run at once.
var hashing = make(chan struct{}, 4)

func derive(password string, salt []byte, t, m uint32, p uint8, n uint32) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(password), salt, t, m, p, n)
}

func HashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key := derive(password, salt, argonTime, argonMemory, argonThreads, 32)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		enc.EncodeToString(salt), enc.EncodeToString(key))
}

// dummyHash makes unknown accounts take as long to check as real ones.
var dummyHash = sync.OnceValue(func() string { return HashPassword(rand.Text()) })

// CheckPassword compares in constant time. An empty hash never matches.
func CheckPassword(hash, password string) bool {
	known := hash != ""
	if !known {
		hash = dummyHash()
	}
	var v int
	var m, t uint32
	var p uint8
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got := derive(password, salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1 && known
}

// NewSessionToken returns the cookie value and the hash to store.
func NewSessionToken() (token string, hash []byte) {
	token = rand.Text() + rand.Text()
	return token, HashToken(token)
}

// NewAPIToken returns a token for scripts and the hash to store. The prefix lets
// people and secret scanners recognize it.
func NewAPIToken() (token string, hash []byte) {
	token = "shipbeta_" + rand.Text() + rand.Text()
	return token, HashToken(token)
}

func HashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Limiter allows a number of failed attempts per key within a time window. It
// is kept in memory: a restart clears it, which is fine for slowing guesses.
type Limiter struct {
	max    int
	window time.Duration
	now    func() time.Time

	mu   sync.Mutex
	hits map[string]*window
}

type window struct {
	count int
	until time.Time
}

func NewLimiter(max int, per time.Duration) *Limiter {
	return &Limiter{max: max, window: per, now: time.Now, hits: map[string]*window{}}
}

// Allow records an attempt and reports whether it may go ahead. Counting before
// checking the password means parallel guesses can't slip through.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.hits) > 10_000 {
		for k, w := range l.hits {
			if now.After(w.until) {
				delete(l.hits, k)
			}
		}
	}
	w := l.hits[key]
	if w == nil || now.After(w.until) {
		w = &window{until: now.Add(l.window)}
		l.hits[key] = w
	}
	w.count++
	return w.count <= l.max
}

// Reset forgets a key after a successful attempt.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}

// ClientIP returns the caller's address. Behind a proxy, header names the
// request header the proxy sets; any client could fake it otherwise.
func ClientIP(r *http.Request, header string) string {
	if header != "" {
		// Proxies append, so the last entry is the one ours added.
		v := r.Header.Get(header)
		if i := strings.LastIndex(v, ","); i >= 0 {
			v = v[i+1:]
		}
		if ip := net.ParseIP(strings.TrimSpace(v)); ip != nil {
			return ip.String()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
