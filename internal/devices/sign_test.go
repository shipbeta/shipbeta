package devices

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"testing"
	"time"

	"github.com/smallstep/pkcs7"
)

func TestSign(t *testing.T) {
	ca, _ := rsa.GenerateKey(rand.Reader, 2048)
	caTpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "CA"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &ca.PublicKey, ca)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	caCert, _ := x509.ParseCertificate(caDER)
	roots.AddCert(caCert)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	files := func(key crypto.Signer, until time.Time) (string, string) {
		tpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "builds.example.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: until}
		der, err := x509.CreateCertificate(rand.Reader, tpl, caCert, key.Public(), ca)
		if err != nil {
			t.Fatal(err)
		}
		k, _ := x509.MarshalPKCS8PrivateKey(key)
		dir := t.TempDir()
		chain := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})...)
		os.WriteFile(dir+"/c", chain, 0o600)
		os.WriteFile(dir+"/k", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k}), 0o600)
		return dir + "/c", dir + "/k"
	}
	for name, key := range map[string]crypto.Signer{"RSA": rsaKey, "ECDSA": ecKey} {
		c, k := files(key, time.Now().Add(time.Hour))
		out, err := Sign([]byte("<plist/>"), c, k)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		p7, err := pkcs7.Parse(out)
		if err != nil || string(p7.Content) != "<plist/>" || len(p7.Certificates) != 2 {
			t.Fatalf("%s: %+v, %v", name, p7, err)
		}
		if err := p7.VerifyWithChain(roots); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	c, k := files(rsaKey, time.Now().Add(-time.Minute))
	if _, err := Sign(nil, c, k); err == nil {
		t.Error("signed with an expired certificate")
	}
	if _, err := Sign(nil, "missing", "missing"); err == nil {
		t.Error("signed without a certificate")
	}
}
