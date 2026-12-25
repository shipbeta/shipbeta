// Package devices collects iPhone and iPad device IDs with Apple's Profile
// Service: the phone downloads a small profile, then sends back its ID, signed
// with a certificate Apple put on it in the factory.
package devices

import (
	"crypto/x509"
	_ "embed"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/smallstep/pkcs7"
	"howett.net/plist"
)

// Published in Apple's "Over-the-Air Profile Delivery and Configuration" guide.
//
//go:embed apple-iphone-device-ca.pem
var appleCA []byte

// AppleCA issues the certificates that iPhones and iPads sign with.
func AppleCA() *x509.Certificate {
	block, _ := pem.Decode(appleCA)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		panic(err) // the file is part of the program
	}
	return cert
}

const ProfileContentType = "application/x-apple-aspen-config"

// Profile asks the phone to send its ID to url. iOS shows the names before
// people agree, and doesn't keep the profile afterwards.
func Profile(url, challenge, organization string) ([]byte, error) {
	return plist.MarshalIndent(map[string]any{
		"PayloadContent": map[string]any{
			"URL":              url,
			"DeviceAttributes": []string{"UDID", "PRODUCT"},
			"Challenge":        challenge,
		},
		"PayloadOrganization": organization,
		"PayloadDisplayName":  "Register this device",
		"PayloadDescription":  "Shares this device's ID and model with " + organization + ", so it can install test apps. Nothing stays on your device.",
		"PayloadVersion":      1,
		"PayloadUUID":         uuid.NewString(),
		"PayloadIdentifier":   "app.shipbeta.register-device",
		"PayloadType":         "Profile Service",
	}, plist.XMLFormat, "  ")
}

type Device struct {
	UDID    string
	Product string // such as iPhone18,3
}

// ModelName turns iPhone18,3 into iPhone 17.
func ModelName(product string) string {
	if n := models[product]; n != "" {
		return n
	}
	return product
}

// UnknownIssuerError means the response wasn't signed by an Apple device.
type UnknownIssuerError struct{ Issuer string }

func (e *UnknownIssuerError) Error() string {
	return "the response is signed by " + e.Issuer + ", not by an Apple device"
}

var (
	validUDID    = regexp.MustCompile(`^[0-9A-F]{40}$|^[0-9A-F]{8}-[0-9A-F]{16}$`)
	validProduct = regexp.MustCompile(`^(iPhone|iPad|iPod)[0-9]{1,3},[0-9]{1,3}$`)
)

// Read checks the phone's response: that an Apple device signed it, and that it
// answers this particular challenge.
func Read(body []byte, challenge string, ca *x509.Certificate) (d Device, err error) {
	defer func() { // the parser handles data from anyone
		if p := recover(); p != nil {
			err = fmt.Errorf("damaged response: %v", p)
		}
	}()
	p7, err := pkcs7.Parse(body)
	if err != nil {
		return d, fmt.Errorf("reading response: %w", err)
	}
	signer := p7.GetOnlySigner()
	if signer == nil {
		return d, errors.New("the response needs exactly one signature")
	}
	// CheckSignature accepts SHA-1, unlike CheckSignatureFrom. Apple still uses
	// it for these certificates.
	if err := ca.CheckSignature(signer.SignatureAlgorithm, signer.RawTBSCertificate, signer.Signature); err != nil {
		return d, &UnknownIssuerError{signer.Issuer.String()}
	}
	// Apple says to ignore the dates of these certificates. This only changes
	// our parsed copy, not the signed data.
	for _, c := range p7.Certificates {
		c.NotBefore, c.NotAfter = time.Unix(0, 0), time.Unix(math.MaxInt32, 0)
	}
	if err := p7.Verify(); err != nil {
		return d, fmt.Errorf("checking signature: %w", err)
	}
	var attrs struct {
		UDID      string `plist:"UDID"`
		Product   string `plist:"PRODUCT"`
		Challenge any    `plist:"CHALLENGE"`
	}
	if _, err := plist.Unmarshal(p7.Content, &attrs); err != nil {
		return d, fmt.Errorf("reading attributes: %w", err)
	}
	var got string
	switch c := attrs.Challenge.(type) { // Apple allows both types
	case string:
		got = c
	case []byte:
		got = string(c)
	}
	if challenge == "" || got != challenge {
		return d, errors.New("the response is for a different request")
	}
	d = Device{UDID: strings.ToUpper(strings.TrimSpace(attrs.UDID)), Product: attrs.Product}
	if !validUDID.MatchString(d.UDID) {
		return Device{}, errors.New("the response has no valid device ID")
	}
	if !validProduct.MatchString(d.Product) {
		return Device{}, fmt.Errorf("%.40q isn't an iPhone or iPad", d.Product)
	}
	return d, nil
}

// Export writes the file that Apple's "Register Multiple Devices" page reads.
func Export(rows [][2]string) string {
	clean := strings.NewReplacer("\t", " ", "\n", " ", "\r", " ")
	var b strings.Builder
	b.WriteString("Device ID\tDevice Name\tDevice Platform\n")
	for _, r := range rows {
		name := strings.TrimSpace(clean.Replace(r[1]))
		if rs := []rune(name); len(rs) > 50 { // Apple's limit
			name = string(rs[:50])
		}
		fmt.Fprintf(&b, "%s\t%s\tios\n", r[0], name)
	}
	return b.String()
}
