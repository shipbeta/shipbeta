// Package auth hashes passwords, creates session tokens and slows down guessing.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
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

const argonThreads = 1

var (
	argonTime   uint32 = 2
	argonMemory uint32 = 19 * 1024 // KiB, the OWASP recommendation for these settings
)

// CheapHashesForTests makes passwords quick to check. It must run before anything
// is hashed, and refuses to work outside of tests.
func CheapHashesForTests() {
	if !testing.Testing() {
		panic("only for tests")
	}
	argonTime, argonMemory = 1, 256
}

// Hashing uses a lot of memory on purpose, so only a few may run at once.
var hashing = make(chan struct{}, 4)

// ErrBusy means too many passwords are being checked right now.
var ErrBusy = errors.New("too many passwords are being checked at once")

const maxWait = 5 * time.Second

func derive(ctx context.Context, password string, salt []byte, t, m uint32, p uint8, n uint32) ([]byte, error) {
	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	select {
	case hashing <- struct{}{}:
	case <-ctx.Done(): // don't work for someone who has left
		return nil, ctx.Err()
	case <-timer.C:
		return nil, ErrBusy
	}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(password), salt, t, m, p, n), nil
}

// HashPassword is for tools and tests. Requests use Hash.
func HashPassword(password string) string {
	for {
		if h, err := Hash(context.Background(), password); err == nil {
			return h
		}
	}
}

func Hash(ctx context.Context, password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	key, err := derive(ctx, password, salt, argonTime, argonMemory, argonThreads, 32)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// dummyHash makes unknown accounts take as long to check as real ones.
var dummyHash = sync.OnceValue(func() string { return HashPassword(rand.Text()) })

// CheckPassword compares in constant time. An empty hash never matches.
func CheckPassword(ctx context.Context, hash, password string) (bool, error) {
	known := hash != ""
	if !known {
		hash = dummyHash()
	}
	var v int
	var m, t uint32
	var p uint8
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, nil
	}
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return false, nil
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, nil
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false, nil
	}
	got, err := derive(ctx, password, salt, t, m, p, uint32(len(want)))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1 && known, err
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

	mu      sync.Mutex
	hits    map[string]*window
	cleaned time.Time
}

type window struct {
	count int
	until time.Time
}

const maxKeys = 100_000

func NewLimiter(max int, per time.Duration) *Limiter {
	return &Limiter{max: max, window: per, now: time.Now, hits: map[string]*window{}}
}

// Allow records an attempt and reports whether it may go ahead. Counting before
// checking the password means parallel guesses can't slip through.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.cleaned) > time.Minute || len(l.hits) >= maxKeys {
		l.cleaned = now
		for k, w := range l.hits {
			if now.After(w.until) {
				delete(l.hits, k)
			}
		}
		for k := range l.hits { // still full, so forget some at random
			if len(l.hits) < maxKeys*9/10 {
				break
			}
			delete(l.hits, k)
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

// Undo takes back one attempt that turned out to be right, for keys that many
// people share.
func (l *Limiter) Undo(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.hits[key]; w != nil && w.count > 0 {
		w.count--
	}
}

// Reset forgets a key after a successful attempt.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}

// ClientIP returns the caller's address for counting attempts. An IPv6 network is
// one caller, because a single home connection has billions of addresses. Behind a
// proxy, header names the request header the proxy sets.
func ClientIP(r *http.Request, header string) string {
	if header != "" {
		// Proxies append an entry or a line, so the very last one is ours.
		v := strings.Join(r.Header.Values(header), ",")
		if i := strings.LastIndex(v, ","); i >= 0 {
			v = v[i+1:]
		}
		if ip := net.ParseIP(strings.TrimSpace(v)); ip != nil {
			return network(ip)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil {
		return network(ip)
	}
	return host
}

func network(ip net.IP) string {
	if ip.To4() != nil {
		return ip.String()
	}
	return (&net.IPNet{IP: ip.Mask(net.CIDRMask(64, 128)), Mask: net.CIDRMask(64, 128)}).String()
}
