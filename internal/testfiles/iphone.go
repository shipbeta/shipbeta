package testfiles

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"math/big"
	"time"

	"github.com/smallstep/pkcs7"
	"howett.net/plist"
)

// DeviceCA is a stand-in for Apple's factory CA, with the same old algorithms.
type DeviceCA struct {
	Cert *x509.Certificate
	key  *rsa.PrivateKey
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func NewDeviceCA(name string) DeviceCA {
	key := must(rsa.GenerateKey(rand.Reader, 2048))
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Date(2007, 4, 16, 0, 0, 0, 0, time.UTC), NotAfter: time.Date(2014, 4, 16, 0, 0, 0, 0, time.UTC)}
	return DeviceCA{must(x509.ParseCertificate(must(x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)))), key}
}

// sha1Certificate rewrites a certificate to use SHA-1, which Go no longer creates.
func (ca DeviceCA) sha1Certificate(der []byte) []byte {
	type certificate struct {
		TBS       asn1.RawValue
		Algorithm pkix.AlgorithmIdentifier
		Signature asn1.BitString
	}
	type tbs struct {
		Version    int `asn1:"optional,explicit,default:0,tag:0"`
		Serial     *big.Int
		Algorithm  pkix.AlgorithmIdentifier
		Issuer     asn1.RawValue
		Validity   asn1.RawValue
		Subject    asn1.RawValue
		PublicKey  asn1.RawValue
		Extensions []pkix.Extension `asn1:"omitempty,optional,explicit,tag:3"`
	}
	var c certificate
	must(asn1.Unmarshal(der, &c))
	var t tbs
	must(asn1.Unmarshal(c.TBS.FullBytes, &t))
	alg := pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 5}, Parameters: asn1.NullRawValue}
	t.Algorithm = alg
	raw := must(asn1.Marshal(t))
	sum := sha1.Sum(raw)
	sig := must(rsa.SignPKCS1v15(rand.Reader, ca.key, crypto.SHA1, sum[:]))
	return must(asn1.Marshal(certificate{asn1.RawValue{FullBytes: raw}, alg, asn1.BitString{Bytes: sig, BitLength: len(sig) * 8}}))
}

// Respond signs attributes the way an iPhone does: SHA-1, and with a
// certificate that expired years ago.
func (ca DeviceCA) Respond(attrs map[string]any) []byte {
	key := must(rsa.GenerateKey(rand.Reader, 2048))
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "0123-DEVICE"},
		NotBefore: time.Date(2012, 1, 1, 0, 0, 0, 0, time.UTC), NotAfter: time.Date(2013, 1, 1, 0, 0, 0, 0, time.UTC)}
	der := ca.sha1Certificate(must(x509.CreateCertificate(rand.Reader, tpl, ca.Cert, &key.PublicKey, ca.key)))
	sd := must(pkcs7.NewSignedData(must(plist.Marshal(attrs, plist.XMLFormat))))
	sd.SetDigestAlgorithm(pkcs7.OIDDigestAlgorithmSHA1)
	if err := sd.AddSigner(must(x509.ParseCertificate(der)), key, pkcs7.SignerInfoConfig{}); err != nil {
		panic(err)
	}
	return must(sd.Finish())
}

// Phone answers a registration profile like a real iPhone would.
func (ca DeviceCA) Phone(profile []byte, udid, product string) (url string, response []byte) {
	var p struct {
		PayloadContent struct{ URL, Challenge string }
		PayloadType    string
	}
	must(plist.Unmarshal(profile, &p))
	if p.PayloadType != "Profile Service" {
		panic("not a Profile Service profile")
	}
	return p.PayloadContent.URL, ca.Respond(map[string]any{"UDID": udid, "PRODUCT": product, "CHALLENGE": p.PayloadContent.Challenge})
}
