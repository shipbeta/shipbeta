// Package signing issues short-lived, tamper-proof tokens carried in URLs.
//
// iOS downloads manifests and apps outside the browser and sends no cookies, so
// the permission to download has to travel in the URL itself.
package signing

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var (
	ErrInvalid = errors.New("invalid token")
	ErrExpired = errors.New("token has expired")
)

type Signer struct {
	key []byte
	now func() time.Time
}

// New derives a key for one purpose, so a token made for one use can never be
// accepted for another.
func New(secret []byte, purpose string) *Signer {
	key, err := hkdf.Key(sha256.New, secret, nil, purpose, 32)
	if err != nil {
		panic(err) // only possible with an impossible key length
	}
	return &Signer{key: key, now: time.Now}
}

type envelope struct {
	Exp  int64           `json:"e"`
	Data json.RawMessage `json:"d"`
}

func (s *Signer) mac(body string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(body))
	return m.Sum(nil)
}

func (s *Signer) Sign(v any, ttl time.Duration) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(envelope{Exp: s.now().Add(ttl).Unix(), Data: data})
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	return body + "." + base64.RawURLEncoding.EncodeToString(s.mac(body)), nil
}

func (s *Signer) Verify(token string, v any) error {
	body, sig, ok := strings.Cut(token, ".")
	if !ok {
		return ErrInvalid
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.mac(body)) {
		return ErrInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return ErrInvalid
	}
	var e envelope
	if err := json.Unmarshal(raw, &e); err != nil {
		return ErrInvalid
	}
	if s.now().Unix() >= e.Exp {
		return ErrExpired
	}
	if err := json.Unmarshal(e.Data, v); err != nil {
		return ErrInvalid
	}
	return nil
}
