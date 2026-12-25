package parser

import (
	"bytes"
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"path"
	"strconv"
	"strings"

	"github.com/shogo82148/androidbinary"
	"github.com/shogo82148/androidbinary/apk"
	ximage "golang.org/x/image/draw"
)

func parseAPK(a *archive) (Info, error) {
	unreadable := userErr("This APK's manifest could not be read.")

	var table *androidbinary.TableFile
	raw, err := a.read("resources.arsc")
	if err == nil {
		if table, err = androidbinary.NewTableFile(bytes.NewReader(raw)); err != nil {
			return Info{}, unreadable
		}
	} else if !errors.Is(err, errMissing) {
		return Info{}, err
	}
	raw, err = a.read("AndroidManifest.xml")
	if err != nil {
		return Info{}, err
	}
	xf, err := androidbinary.NewXMLFile(bytes.NewReader(raw))
	if err != nil {
		return Info{}, unreadable
	}
	var m apk.Manifest
	if err := xf.Decode(&m, table, nil); err != nil {
		return Info{}, unreadable
	}

	str := func(s androidbinary.String) string {
		v, err := s.String()
		if err != nil || androidbinary.IsResID(v) {
			return ""
		}
		return v
	}
	pkg := clean(str(m.Package))
	if pkg == "" {
		return Info{}, userErr("This APK has no package name.")
	}
	info := Info{
		Platform:   Android,
		BundleID:   pkg,
		Name:       firstNonEmpty(str(m.App.Label), pkg),
		Version:    clean(str(m.VersionName)),
		Debuggable: func() bool { b, err := m.App.Debuggable.Bool(); return err == nil && b }(),
	}
	if v, err := m.VersionCode.Int32(); err == nil {
		info.BuildNumber = strconv.Itoa(int(v))
	}
	if info.Version == "" {
		info.Version = info.BuildNumber
	}
	if v, err := m.SDK.Min.Int32(); err == nil && v > 0 {
		info.MinOS = strconv.Itoa(int(v)) // API level
	}
	info.IconPNG = apkIcon(a, table, m)
	return info, nil
}

func apkIcon(a *archive, table *androidbinary.TableFile, m apk.Manifest) []byte {
	// SDK 25 predates adaptive icons, so this prefers an ordinary image.
	for _, sdk := range []uint16{25, 36} {
		cfg := &androidbinary.ResTableConfig{Density: 640, SDKVersion: sdk}
		name, err := m.App.Icon.WithResTableConfig(cfg).String()
		if err != nil || androidbinary.IsResID(name) {
			continue
		}
		if strings.HasSuffix(name, ".xml") {
			if img := adaptiveIcon(a, table, name, cfg); img != nil {
				return encodeIcon(img)
			}
			continue
		}
		if img, err := readImage(a, name); err == nil {
			return encodeIcon(img)
		}
	}
	// Vector icons can't be drawn here, but many apps still ship images too.
	var names []string
	for name := range a.files {
		base := path.Base(name)
		if strings.HasPrefix(name, "res/") && (base == "ic_launcher.png" || base == "ic_launcher.webp") {
			names = append(names, name)
		}
	}
	return largestIcon(a, names)
}

// adaptiveIcon draws an <adaptive-icon> whose layers are images or colors.
func adaptiveIcon(a *archive, table *androidbinary.TableFile, name string, cfg *androidbinary.ResTableConfig) image.Image {
	raw, err := a.read(name)
	if err != nil || table == nil {
		return nil
	}
	xf, err := androidbinary.NewXMLFile(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	type layer struct {
		Drawable string `xml:"http://schemas.android.com/apk/res/android drawable,attr"`
	}
	var doc struct {
		XMLName    xml.Name `xml:"adaptive-icon"`
		Background layer    `xml:"background"`
		Foreground layer    `xml:"foreground"`
	}
	if err := xml.NewDecoder(xf.Reader()).Decode(&doc); err != nil {
		return nil
	}
	resolve := func(ref string) image.Image {
		id, err := androidbinary.ParseResID(ref)
		if err != nil {
			return nil
		}
		v, err := table.GetResource(id, cfg)
		if err != nil {
			return nil
		}
		switch v := v.(type) {
		case string:
			img, err := readImage(a, v)
			if err != nil {
				return nil
			}
			return img
		case uint32: // ARGB color
			return image.NewUniform(color.NRGBA{A: uint8(v >> 24), R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v)})
		}
		return nil
	}
	fg := resolve(doc.Foreground.Drawable)
	if fg == nil {
		return nil
	}
	// Layers are 108dp wide, of which launchers show the middle 72dp.
	const full, visible = 432, 288
	canvas := image.NewNRGBA(image.Rect(0, 0, full, full))
	for _, l := range []image.Image{resolve(doc.Background.Drawable), fg} {
		switch l := l.(type) {
		case nil:
		case *image.Uniform:
			draw.Draw(canvas, canvas.Bounds(), l, image.Point{}, draw.Over)
		default:
			ximage.CatmullRom.Scale(canvas, canvas.Bounds(), l, l.Bounds(), draw.Over, nil)
		}
	}
	const margin = (full - visible) / 2
	return canvas.SubImage(image.Rect(margin, margin, margin+visible, margin+visible))
}
