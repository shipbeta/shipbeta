package testfiles

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// MemoryBomb is a small APK that needs many gigabytes to read: its manifest has
// thousands of attributes that all refer to the same huge text.
func MemoryBomb(t testing.TB) []byte {
	t.Helper()
	const textSize, attributes = 4 << 20, 20_000
	le := binary.LittleEndian
	chunk := func(kind, header uint16, body []byte) []byte {
		b := le.AppendUint16(nil, kind)
		b = le.AppendUint16(b, header)
		b = le.AppendUint32(b, uint32(8+len(body)))
		return append(b, body...)
	}
	text := func(s []byte) []byte { // UTF-16 with a 32-bit length
		n := uint32(len(s))
		b := le.AppendUint16(nil, uint16(n>>16)|0x8000)
		b = le.AppendUint16(b, uint16(n))
		for _, c := range s {
			b = append(b, c, 0)
		}
		return append(b, 0, 0)
	}
	name, value := text([]byte("a")), text(bytes.Repeat([]byte("x"), textSize))
	for len(name)%4 != 0 {
		name = append(name, 0)
	}
	pool := le.AppendUint32(nil, 2)    // strings
	pool = le.AppendUint32(pool, 0)    // styles
	pool = le.AppendUint32(pool, 0)    // UTF-16
	pool = le.AppendUint32(pool, 28+8) // where the text starts
	pool = le.AppendUint32(pool, 0)    // no styles
	pool = le.AppendUint32(pool, 0)    // first string
	pool = le.AppendUint32(pool, uint32(len(name)))
	pool = append(append(pool, name...), value...)

	el := le.AppendUint32(nil, 1)        // line
	el = le.AppendUint32(el, 0xFFFFFFFF) // comment
	el = le.AppendUint32(el, 0xFFFFFFFF) // namespace
	el = le.AppendUint32(el, 0)          // element name
	el = le.AppendUint16(el, 20)         // attributes start
	el = le.AppendUint16(el, 20)         // attribute size
	el = le.AppendUint16(el, attributes)
	el = append(el, make([]byte, 6)...)
	for range attributes {
		el = le.AppendUint32(el, 0xFFFFFFFF)
		el = le.AppendUint32(el, 0)
		el = le.AppendUint32(el, 1)
		el = append(el, 8, 0, 0, 3) // a string value
		el = le.AppendUint32(el, 1)
	}
	doc := append(chunk(0x0001, 28, pool), chunk(0x0102, 16, el)...)
	return Zip(t, map[string][]byte{"AndroidManifest.xml": chunk(0x0003, 8, doc)})
}

// CrashFiles are small uploads that crash or hang the libraries that read them,
// in ways a Go program can't recover from.
func CrashFiles(t testing.TB) map[string][]byte {
	t.Helper()
	le := binary.LittleEndian
	table := func(chunks []byte) []byte {
		b := le.AppendUint32([]byte{2, 0, 12, 0}, uint32(12+len(chunks)))
		return append(le.AppendUint32(b, 1), chunks...)
	}
	apk := func(resources []byte) []byte {
		return Zip(t, map[string][]byte{"AndroidManifest.xml": []byte("x"), "resources.arsc": resources})
	}
	pool := le.AppendUint32([]byte{1, 0, 28, 0}, 28)
	pool = le.AppendUint32(pool, 0xFFFFFFFF) // four billion strings
	pool = append(pool, make([]byte, 16)...)
	ipa := func(name string, data []byte) []byte {
		return IPA{Files: map[string][]byte{name: data}}.Bytes(t)
	}
	return map[string][]byte{
		"deeply nested provisioning profile": ipa("embedded.mobileprovision", bytes.Repeat([]byte{0x30, 0x80}, 8<<20)),
		"deeply nested Info.plist":           Zip(t, map[string][]byte{"Payload/A.app/Info.plist": bytes.Repeat([]byte("("), 16<<20)}),
		"deeply nested XML":                  Zip(t, map[string][]byte{"Payload/A.app/Info.plist": append([]byte(`<?xml version="1.0"?><plist>`), bytes.Repeat([]byte("<array>"), 4<<20)...)}),
		"four billion strings":               apk(table(pool)),
		"endless loop":                       apk(table([]byte{0x99, 0x99, 8, 0, 0, 0, 0, 0})),
	}
}
