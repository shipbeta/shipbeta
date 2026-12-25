package devices

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/shipbeta/shipbeta/internal/testfiles"
)

const udid = "00008150-000A1B2C3D4E001E"

func TestAppleCA(t *testing.T) {
	if ca := AppleCA(); ca.Subject.CommonName != "Apple iPhone Device CA" || !ca.IsCA {
		t.Errorf("wrong certificate: %s", ca.Subject)
	}
}

func TestRegisterADevice(t *testing.T) {
	ca := testfiles.NewDeviceCA("Test Device CA")
	profile, err := Profile("https://x.example/r?a=1&b=2", "secret", `Tom & "Jerry"`)
	if err != nil {
		t.Fatal(err)
	}
	url, body := ca.Phone(profile, strings.ToLower(udid), "iPhone18,3")
	if url != "https://x.example/r?a=1&b=2" {
		t.Errorf("url = %s", url)
	}
	d, err := Read(body, "secret", ca.Cert)
	if err != nil || d.UDID != udid || ModelName(d.Product) != "iPhone 17" {
		t.Errorf("device = %+v, %v", d, err)
	}
	old := strings.Repeat("ab12", 10)
	if d, err := Read(ca.Respond(map[string]any{"UDID": old, "PRODUCT": "iPad99,1", "CHALLENGE": []byte("secret")}), "secret", ca.Cert); err != nil ||
		d.UDID != strings.ToUpper(old) || ModelName(d.Product) != "iPad99,1" {
		t.Errorf("older ID and unknown model = %+v, %v", d, err)
	}
}

func TestRefusesBadResponses(t *testing.T) {
	ca := testfiles.NewDeviceCA("Test Device CA")
	impostor := testfiles.NewDeviceCA("Test Device CA") // same name, different key
	good := map[string]any{"UDID": udid, "PRODUCT": "iPhone18,3", "CHALLENGE": "secret"}
	with := func(k string, v any) map[string]any {
		m := map[string]any{"UDID": udid, "PRODUCT": "iPhone18,3", "CHALLENGE": "secret"}
		m[k] = v
		return m
	}
	var unknown *UnknownIssuerError
	if _, err := Read(impostor.Respond(good), "secret", ca.Cert); !errors.As(err, &unknown) {
		t.Errorf("impostor: %v", err)
	}
	if _, err := Read(ca.Respond(good), "secret", AppleCA()); !errors.As(err, &unknown) {
		t.Errorf("not made by Apple: %v", err)
	}
	signed := ca.Respond(good)
	changed := bytes.Replace(signed, []byte("000A1B2C"), []byte("FFFFFFFF"), 1)
	if bytes.Equal(signed, changed) {
		t.Fatal("test didn't change anything")
	}
	for name, body := range map[string][]byte{
		"changed after signing": changed,
		"wrong challenge":       ca.Respond(with("CHALLENGE", "other")),
		"bad device ID":         ca.Respond(with("UDID", "x\ty")),
		"a Mac":                 ca.Respond(with("PRODUCT", "Mac15,3")),
		"empty":                 nil,
		"junk":                  []byte("hello"),
	} {
		if d, err := Read(body, "secret", ca.Cert); err == nil {
			t.Errorf("%s was accepted: %+v", name, d)
		}
	}
	if _, err := Read(ca.Respond(with("CHALLENGE", "")), "", ca.Cert); err == nil {
		t.Error("an empty challenge was accepted")
	}
}

func TestExport(t *testing.T) {
	got := Export([][2]string{{udid, "Ben's\tphone\n"}, {"B", strings.Repeat("é", 60)}})
	want := "Device ID\tDevice Name\tDevice Platform\n" + udid + "\tBen's phone\tios\nB\t" + strings.Repeat("é", 50) + "\tios\n"
	if got != want {
		t.Errorf("got %q", got)
	}
}

func FuzzRead(f *testing.F) {
	ca := testfiles.NewDeviceCA("x")
	f.Add(ca.Respond(map[string]any{"UDID": udid, "PRODUCT": "iPhone18,3", "CHALLENGE": "c"}))
	f.Fuzz(func(t *testing.T, b []byte) { Read(b, "c", ca.Cert) })
}
