// Package testfiles builds sample app files for tests.
package testfiles

import (
	"archive/zip"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/smallstep/pkcs7"
	"howett.net/plist"
)

// Path returns the location of a file in the repository's testdata folder.
func Path(name string) string {
	_, self, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(self), "..", "..", "testdata", name)
}

func Read(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(Path(name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type IPA struct {
	Info    map[string]any // merged over sensible defaults
	Profile map[string]any // nil leaves out the provisioning profile
	Files   map[string][]byte
}

// Bytes builds the IPA. It has the right structure but no runnable app.
func (o IPA) Bytes(t testing.TB) []byte {
	t.Helper()
	info := map[string]any{
		"CFBundleIdentifier":         "dev.shipbeta.sample",
		"CFBundleDisplayName":        "Sample App",
		"CFBundleName":               "Sample",
		"CFBundleShortVersionString": "1.2.3",
		"CFBundleVersion":            "45",
		"MinimumOSVersion":           "17.0",
		"CFBundleSupportedPlatforms": []string{"iPhoneOS"},
		"CFBundleIcons": map[string]any{"CFBundlePrimaryIcon": map[string]any{
			"CFBundleIconFiles": []string{"AppIcon60x60"},
		}},
	}
	for k, v := range o.Info {
		info[k] = v
	}
	raw, err := plist.Marshal(info, plist.BinaryFormat)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"Payload/Sample.app/Info.plist": raw}
	for k, v := range o.Files {
		files["Payload/Sample.app/"+k] = v
	}
	if o.Profile != nil {
		raw, err := plist.Marshal(o.Profile, plist.XMLFormat)
		if err != nil {
			t.Fatal(err)
		}
		files["Payload/Sample.app/embedded.mobileprovision"] = cms(t, raw)
	}
	return Zip(t, files)
}

func Zip(t testing.TB, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err == nil {
			_, err = w.Write(data)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func cms(t testing.TB, content []byte) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	sd, err := pkcs7.NewSignedData(content)
	if err != nil {
		t.Fatal(err)
	}
	sd.SetDigestAlgorithm(pkcs7.OIDDigestAlgorithmSHA256)
	if err := sd.AddSigner(cert, key, pkcs7.SignerInfoConfig{}); err != nil {
		t.Fatal(err)
	}
	out, err := sd.Finish()
	if err != nil {
		t.Fatal(err)
	}
	return out
}
