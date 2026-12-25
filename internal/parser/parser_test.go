package parser

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/shipbeta/shipbeta/internal/testfiles"
)

func parse(b []byte) (Info, error) { return Parse(bytes.NewReader(b), int64(len(b))) }

func mustParse(t *testing.T, b []byte) Info {
	t.Helper()
	info, err := parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func iconAt(t *testing.T, icon []byte, x, y int) color.NRGBA {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(icon))
	if err != nil {
		t.Fatalf("icon: %v", err)
	}
	if img.Bounds() != image.Rect(0, 0, iconSide, iconSide) {
		t.Fatalf("icon bounds = %v", img.Bounds())
	}
	return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
}

func TestAPKFromAndroidSDK(t *testing.T) {
	info := mustParse(t, testfiles.Read(t, "apk/classic-1.apk"))
	if info.Platform != Android || info.BundleID != "dev.shipbeta.sample" || info.Name != "Sample App" ||
		info.Version != "1.0.0" || info.BuildNumber != "1" || info.MinOS != "24" || info.Debuggable {
		t.Errorf("got %+v", info)
	}
	// Green is the xxxhdpi icon; the smaller mdpi one is red.
	if c := iconAt(t, info.IconPNG, 128, 128); c != (color.NRGBA{0, 160, 80, 255}) {
		t.Errorf("icon color = %v, want the high-density icon", c)
	}
}

func TestAPKAdaptiveIcon(t *testing.T) {
	info := mustParse(t, testfiles.Read(t, "apk/adaptive.apk"))
	if info.Version != "2.0-beta" || info.BuildNumber != "7" || info.Name != "Adaptive App" {
		t.Errorf("got %+v", info)
	}
	if c := iconAt(t, info.IconPNG, 5, 5); c != (color.NRGBA{0x22, 0x44, 0xCC, 255}) {
		t.Errorf("background = %v", c)
	}
	if c := iconAt(t, info.IconPNG, 128, 128); c != (color.NRGBA{255, 255, 255, 255}) {
		t.Errorf("foreground = %v", c)
	}
}

func TestIPA(t *testing.T) {
	info := mustParse(t, testfiles.IPA{
		Profile: map[string]any{
			"TeamName":           "Acme",
			"ProvisionedDevices": []string{"00008110-000a1b2c3d4e001e", "abc", "ABC "},
			"Entitlements":       map[string]any{"get-task-allow": false},
		},
		Files: map[string][]byte{"AppIcon60x60@2x.png": testfiles.Read(t, "ios/icon-apple.png")},
	}.Bytes(t))
	if info.Platform != IOS || info.BundleID != "dev.shipbeta.sample" || info.Name != "Sample App" ||
		info.Version != "1.2.3" || info.BuildNumber != "45" || info.MinOS != "17.0" || info.TeamName != "Acme" {
		t.Errorf("got %+v", info)
	}
	if info.Signing != SigningAdHoc || !slices.Equal(info.DeviceIDs, []string{"00008110-000A1B2C3D4E001E", "ABC"}) {
		t.Errorf("signing = %s, devices = %v", info.Signing, info.DeviceIDs)
	}
	if info.IconPNG == nil {
		t.Error("Apple-format icon was not decoded")
	}
}

func TestIPASigning(t *testing.T) {
	devices := []string{"A"}
	for want, profile := range map[Signing]map[string]any{
		SigningNone:        nil,
		SigningEnterprise:  {"ProvisionsAllDevices": true},
		SigningAppStore:    {"TeamName": "Acme"},
		SigningAdHoc:       {"ProvisionedDevices": devices},
		SigningDevelopment: {"ProvisionedDevices": devices, "Entitlements": map[string]any{"get-task-allow": true}},
	} {
		if got := mustParse(t, testfiles.IPA{Profile: profile}.Bytes(t)).Signing; got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

// The original PNG and the version Xcode's pngcrush made from it must match.
func TestApplePNGMatchesOriginal(t *testing.T) {
	raw := testfiles.Read(t, "ios/icon-apple.png")
	if !bytes.Contains(raw[:32], []byte("CgBI")) {
		t.Fatal("test file is not in Apple's format")
	}
	want, err := decodeImage(testfiles.Read(t, "ios/icon-plain.png"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeImage(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Bounds() != want.Bounds() {
		t.Fatalf("bounds %v != %v", got.Bounds(), want.Bounds())
	}
	near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 2 } // premultiplying loses a little precision
	for y := range 120 {
		for x := range 120 {
			g := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
			w := color.NRGBAModel.Convert(want.At(x, y)).(color.NRGBA)
			if !near(g.R, w.R) || !near(g.G, w.G) || !near(g.B, w.B) || g.A != w.A {
				t.Fatalf("pixel %d,%d: got %v, want %v", x, y, g, w)
			}
		}
	}
}

func TestRejectsWithReadableReason(t *testing.T) {
	for name, tc := range map[string]struct {
		file []byte
		want string
	}{
		"not a zip":      {[]byte("hello"), "valid IPA or APK"},
		"empty":          {nil, "valid IPA or APK"},
		"other zip":      {testfiles.Zip(t, map[string][]byte{"a.txt": nil}), "valid IPA or APK"},
		"aab":            {testfiles.Zip(t, map[string][]byte{"BundleConfig.pb": nil}), "App Bundle"},
		"simulator":      {testfiles.IPA{Info: map[string]any{"CFBundleSupportedPlatforms": []string{"iPhoneSimulator"}}}.Bytes(t), "Simulator"},
		"no bundle id":   {testfiles.IPA{Info: map[string]any{"CFBundleIdentifier": ""}}.Bytes(t), "bundle identifier"},
		"broken plist":   {testfiles.Zip(t, map[string][]byte{"Payload/A.app/Info.plist": []byte("nope{")}), "Info.plist"},
		"broken profile": {testfiles.IPA{Files: map[string][]byte{"embedded.mobileprovision": []byte("x")}}.Bytes(t), "provisioning profile"},
		"broken apk":     {testfiles.Zip(t, map[string][]byte{"AndroidManifest.xml": []byte("junk")}), "manifest"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parse(tc.file)
			var ue *Error
			if !errors.As(err, &ue) || !strings.Contains(ue.Msg, tc.want) {
				t.Errorf("err = %v, want a readable error mentioning %q", err, tc.want)
			}
		})
	}
}

func TestZipBomb(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("Payload/A.app/Info.plist")
	zeros := make([]byte, 1<<20)
	for range 80 {
		w.Write(zeros)
	}
	zw.Close()
	if _, err := parse(buf.Bytes()); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("honest header: err = %v", err)
	}

	// The same bomb claiming to be small must also be refused.
	b := buf.Bytes()
	cd := bytes.LastIndex(b, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(b[cd+24:], 100)
	if _, err := parse(b); err == nil {
		t.Error("a file with a false size was accepted")
	}
}

func TestCleanText(t *testing.T) {
	if got := clean(" a\u202eb\x00\n" + strings.Repeat("é", 300)); got != "ab"+strings.Repeat("é", 198) {
		t.Errorf("got %q", got)
	}
}

func TestParseFile(t *testing.T) {
	name := t.TempDir() + "/x.apk"
	os.WriteFile(name, testfiles.Read(t, "apk/classic-1.apk"), 0o600)
	if _, err := ParseFile(context.Background(), name); err != nil {
		t.Fatal(err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(testfiles.Read(f, "apk/classic-1.apk"))
	f.Add(testfiles.IPA{Profile: map[string]any{"ProvisionedDevices": []string{"A"}}}.Bytes(f))
	f.Fuzz(func(t *testing.T, b []byte) { parse(b) })
}

func FuzzDecodeImage(f *testing.F) {
	f.Add(testfiles.Read(f, "ios/icon-apple.png"))
	f.Fuzz(func(t *testing.T, b []byte) { decodeImage(b) })
}
