// Package mediatest builds tiny structurally-valid media files for tests and the local demo. The
// files pass mediacheck but contain no real picture or sound.
package mediatest

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
)

func mk(typ string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	b := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(b, uint32(8+len(body)))
	copy(b[4:], typ)
	return append(b, body...)
}

func u32(v uint32) []byte { b := make([]byte, 4); binary.BigEndian.PutUint32(b, v); return b }

// MP4 returns a minimal MP4 of the given duration, codec fourcc ("avc1" or "hvc1") and picture size.
func MP4(durMs int64, codec string, w, h int) []byte {
	ts := uint32(1000)
	mvhd := mk("mvhd", append(append([]byte{0, 0, 0, 0}, u32(0)...), append(u32(0), append(u32(ts), append(u32(uint32(durMs)), make([]byte, 80)...)...)...)...))
	tk := make([]byte, 84)
	binary.BigEndian.PutUint32(tk[76:], uint32(w)<<16)
	binary.BigEndian.PutUint32(tk[80:], uint32(h)<<16)
	stsd := mk("stsd", u32(0), u32(1), mk(codec, make([]byte, 20)))
	trak := mk("trak", mk("tkhd", tk), mk("mdia", mk("minf", mk("stbl", stsd))))
	return append(mk("ftyp", []byte("isom"), u32(0), []byte("isomiso2avc1mp41")), mk("moov", mvhd, trak)...)
}

// M4A returns a minimal audio-only MP4.
func M4A() []byte {
	return append(mk("ftyp", []byte("M4A "), u32(0), []byte("M4A mp42isom")), mk("moov")...)
}

// MP3 returns bytes that look like an MP3 with an ID3 header (n bytes of payload).
func MP3(n int) []byte { return append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), make([]byte, n)...) }

// PNG returns a w x h PNG.
func PNG(w, h int) []byte {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		im.Set(x, h/2, color.RGBA{215, 38, 61, 255})
	}
	var b bytes.Buffer
	png.Encode(&b, im)
	return b.Bytes()
}
