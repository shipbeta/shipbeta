// Package access defines the signed tokens that travel in emails, cookies and
// links. Each kind has its own signing key, so one can't be used as another.
package access

import (
	"crypto/sha256"
	"encoding/base64"
	"time"

	"github.com/google/uuid"

	"github.com/shipbeta/shipbeta/internal/signing"
)

const (
	SignInTTL     = 30 * time.Minute
	BuildEmailTTL = 14 * 24 * time.Hour // the link in a "new build" email
	CookieTTL     = 180 * 24 * time.Hour
	ResetTTL      = time.Hour
	EnrollTTL     = time.Hour
	forever       = 20 * 365 * 24 * time.Hour
)

type Signers struct {
	TesterLogin, TesterCookie, Unsubscribe, Reset, Enroll, Enrolled, DeviceCookie, Browser *signing.Signer
}

func New(secret []byte) *Signers {
	s := func(purpose string) *signing.Signer { return signing.New(secret, purpose) }
	return &Signers{TesterLogin: s("tester-login"), TesterCookie: s("tester-cookie"), Unsubscribe: s("unsubscribe"),
		Reset: s("password-reset"), Enroll: s("device-enroll"), Enrolled: s("device-enrolled"), DeviceCookie: s("device-cookie"), Browser: s("known-browser")}
}

// Tester proves that someone reads this tester's email. Whether they may open a
// link is checked separately each time, so removing them works right away.
type Tester struct {
	ID   uuid.UUID `json:"t"`
	Link uuid.UUID `json:"l,omitzero"` // set in emails, which work for one link
}

// Device remembers which registered device a browser runs on.
type Device struct {
	Org uuid.UUID `json:"o"`
	ID  uuid.UUID `json:"d"`
}

// Enroll describes a device registration in progress.
type Enroll struct {
	Slug      string     `json:"s"` // of the share link or the device link
	ForLink   bool       `json:"f"` // it is a share link
	Version   string     `json:"v,omitempty"`
	Name      string     `json:"n"`
	Tester    *uuid.UUID `json:"t,omitempty"`
	Challenge string     `json:"c"`
}

// Reset allows choosing a new password once: Version goes up when it is used.
type Reset struct {
	User    uuid.UUID `json:"u"`
	Version int32     `json:"v"`
}

// Browser marks a browser where someone signed in before, so strangers guessing
// passwords elsewhere can't lock them out. It doesn't sign anyone in.
type Browser struct {
	User uuid.UUID `json:"u"`
	ID   string    `json:"i"`
}

// Fingerprint identifies a stored password without revealing its hash.
func Fingerprint(passwordHash string) string {
	if passwordHash == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(passwordHash))
	return base64.RawURLEncoding.EncodeToString(sum[:9])
}

// Unsubscribe names the address rather than the tester, so the link in an old
// email still works after they were removed.
type Unsubscribe struct {
	Org   uuid.UUID `json:"o"`
	Email string    `json:"e"`
}

func (s *Signers) UnsubscribeToken(org uuid.UUID, email string) (string, error) {
	return s.Unsubscribe.Sign(Unsubscribe{org, email}, forever)
}
