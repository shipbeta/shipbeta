package parser

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"io"

	ximage "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	maxIconFile = 8 << 20
	maxIconSide = 4096
	iconSide    = 256
)

var errIcon = errors.New("unusable icon")

func readImage(a *archive, name string) (image.Image, error) {
	if f := a.files[name]; f == nil || f.UncompressedSize64 > maxIconFile {
		return nil, errIcon
	}
	raw, err := a.read(name)
	if err != nil {
		return nil, err
	}
	return decodeImage(raw)
}

func decodeImage(raw []byte) (image.Image, error) {
	fixed, apple, err := normalizeApplePNG(raw)
	if err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(fixed))
	if err != nil {
		return nil, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxIconSide || cfg.Height > maxIconSide {
		return nil, errIcon
	}
	img, _, err := image.Decode(bytes.NewReader(fixed))
	if err != nil {
		return nil, err
	}
	if apple {
		img = fixApplePixels(img)
	}
	return img, nil
}

// largestIcon returns the biggest decodable image among names.
func largestIcon(a *archive, names []string) []byte {
	var best image.Image
	for i, name := range names {
		if i == 40 { // plenty for real apps
			break
		}
		img, err := readImage(a, name)
		if err == nil && (best == nil || img.Bounds().Dx() > best.Bounds().Dx()) {
			best = img
		}
	}
	if best == nil {
		return nil
	}
	return encodeIcon(best)
}

// encodeIcon redraws the icon at a fixed size, so no uploaded bytes are served.
func encodeIcon(img image.Image) []byte {
	dst := image.NewNRGBA(image.Rect(0, 0, iconSide, iconSide))
	ximage.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
	var buf bytes.Buffer
	if png.Encode(&buf, dst) != nil {
		return nil
	}
	return buf.Bytes()
}

const pngSignature = "\x89PNG\r\n\x1a\n"

// normalizeApplePNG converts the PNG variant Xcode writes into a standard one.
// It has an extra CgBI chunk and image data without a zlib header.
func normalizeApplePNG(raw []byte) (out []byte, apple bool, err error) {
	if !bytes.HasPrefix(raw, []byte(pngSignature)) {
		return raw, false, nil
	}
	type chunk struct {
		kind string
		data []byte
	}
	var chunks []chunk
	var idat []byte
	var width, height int64
	for rest := raw[8:]; len(rest) >= 12; {
		n := int64(binary.BigEndian.Uint32(rest))
		if n > int64(len(rest))-12 {
			return nil, false, errIcon
		}
		c := chunk{string(rest[4:8]), rest[8 : 8+n]}
		rest = rest[12+n:]
		switch c.kind {
		case "CgBI":
			apple = true
			continue
		case "IHDR":
			if n != 13 {
				return nil, false, errIcon
			}
			width, height = int64(binary.BigEndian.Uint32(c.data)), int64(binary.BigEndian.Uint32(c.data[4:]))
		case "IDAT":
			if idat == nil {
				chunks = append(chunks, chunk{"IDAT", nil})
			}
			idat = append(idat, c.data...)
			continue
		}
		chunks = append(chunks, c)
	}
	if !apple {
		return raw, false, nil
	}
	if width < 1 || height < 1 || width > maxIconSide || height > maxIconSide {
		return nil, false, errIcon
	}
	// 8 bytes per pixel is the most any PNG needs; interlacing adds a little.
	limit := width*height*8 + height*16 + 1024
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	n, err := io.Copy(zw, io.LimitReader(flate.NewReader(bytes.NewReader(idat)), limit+1))
	if err != nil || n > limit {
		return nil, false, errIcon
	}
	zw.Close()

	var buf bytes.Buffer
	buf.WriteString(pngSignature)
	for _, c := range chunks {
		if c.kind == "IDAT" {
			c.data = z.Bytes()
		}
		binary.Write(&buf, binary.BigEndian, uint32(len(c.data)))
		body := append([]byte(c.kind), c.data...)
		buf.Write(body)
		binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(body))
	}
	return buf.Bytes(), true, nil
}

// fixApplePixels undoes the BGRA order and premultiplied alpha.
func fixApplePixels(img image.Image) image.Image {
	b := img.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	if src, ok := img.(*image.NRGBA); ok { // avoid rounding from the copy above
		for y := range b.Dy() {
			copy(dst.Pix[y*dst.Stride:], src.Pix[y*src.Stride:y*src.Stride+b.Dx()*4])
		}
	}
	for i := 0; i < len(dst.Pix); i += 4 {
		p := dst.Pix[i : i+4 : i+4]
		p[0], p[2] = p[2], p[0]
		if a := uint32(p[3]); a != 0 && a != 255 {
			for j := range 3 {
				p[j] = uint8(min(255, (uint32(p[j])*255+a/2)/a))
			}
		}
	}
	return dst
}
