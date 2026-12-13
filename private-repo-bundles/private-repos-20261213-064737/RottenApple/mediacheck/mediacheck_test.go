package mediacheck

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func mk(typ string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	b := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(b, uint32(8+len(body)))
	copy(b[4:], typ)
	return append(b, body...)
}

func u32(v uint32) []byte { b := make([]byte, 4); binary.BigEndian.PutUint32(b, v); return b }

// synthMP4 builds a tiny but structurally valid MP4 with the given duration.
func synthMP4(durMs int64, codec string, w, h int) []byte {
	ts := uint32(1000)
	mvhd := mk("mvhd", append(append([]byte{0, 0, 0, 0}, u32(0)...), append(u32(0), append(u32(ts), append(u32(uint32(durMs)), make([]byte, 80)...)...)...)...))
	tk := make([]byte, 84)
	binary.BigEndian.PutUint32(tk[76:], uint32(w)<<16)
	binary.BigEndian.PutUint32(tk[80:], uint32(h)<<16)
	tkhd := mk("tkhd", tk)
	stsd := mk("stsd", u32(0), u32(1), mk(codec, make([]byte, 20)))
	trak := mk("trak", tkhd, mk("mdia", mk("minf", mk("stbl", stsd))))
	return append(mk("ftyp", []byte("isom"), u32(0), []byte("isomiso2avc1mp41")), mk("moov", mvhd, trak)...)
}

func TestVideoDurationBoundary(t *testing.T) {
	v, err := Video(synthMP4(30000, "avc1", 1280, 720), 30000)
	if err != nil || v.DurationMs != 30000 || v.W != 1280 || v.H != 720 || v.Codec != "h264" {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := Video(synthMP4(30001, "avc1", 1280, 720), 30000); err == nil {
		t.Fatal("30.001 s accepted")
	}
	if v, err := Video(synthMP4(29999, "hvc1", 1920, 1080), 30000); err != nil || v.Codec != "hevc" {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := Video(synthMP4(1000, "vp09", 640, 360), 30000); err == nil {
		t.Fatal("unsupported codec accepted")
	}
	if _, err := Video(synthMP4(1000, "avc1", 0, 0), 30000); err == nil {
		t.Fatal("no picture size accepted")
	}
}

func TestVideoRejectsGarbageAndTruncation(t *testing.T) {
	good := synthMP4(5000, "avc1", 640, 480)
	for n := 0; n < len(good); n += 7 {
		Video(good[:n], 30000) // must not panic
	}
	if _, err := Video(good[:len(good)-10], 30000); err == nil {
		t.Fatal("truncated file accepted")
	}
	for _, junk := range [][]byte{nil, []byte("hello world, this is not a video at all"), bytes.Repeat([]byte{0xff}, 100), []byte("MZ\x90\x00" + string(make([]byte, 100)))} {
		if _, err := Video(junk, 30000); err == nil {
			t.Fatalf("accepted %q", junk[:min(len(junk), 8)])
		}
	}
	// a box that claims to be bigger than the file
	evil := append([]byte(nil), good...)
	binary.BigEndian.PutUint32(evil[0:], 0xfffffff0)
	if _, err := Video(evil, 30000); err == nil {
		t.Fatal("oversized box accepted")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestImages(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for x := 0; x < 40; x++ {
		im.Set(x, 3, color.RGBA{255, 0, 0, 255})
	}
	var p, j bytes.Buffer
	png.Encode(&p, im)
	jpeg.Encode(&j, im, nil)
	if i, err := Image(p.Bytes(), 1<<20); err != nil || i.Format != "png" || i.W != 40 || i.H != 30 || i.Mime != "image/png" {
		t.Fatalf("%+v %v", i, err)
	}
	if i, err := Image(j.Bytes(), 1<<20); err != nil || i.Format != "jpeg" {
		t.Fatalf("%+v %v", i, err)
	}
	if _, err := Image(p.Bytes(), 100); err == nil {
		t.Fatal("pixel limit not enforced")
	}
	// an executable renamed .png is just bytes
	if _, err := Image(append([]byte("MZ"), make([]byte, 100)...), 1<<20); err == nil {
		t.Fatal("accepted an executable")
	}
	if _, err := Image([]byte("<svg onload=alert(1)></svg>................"), 1<<20); err == nil {
		t.Fatal("accepted SVG")
	}
	// webp headers
	vp8x := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x00\x00\x00\x00"), 0x1f, 0x03, 0x00, 0x2b, 0x01, 0x00)
	if i, err := Image(vp8x, 1<<24); err != nil || i.Format != "webp" || i.W != 800 || i.H != 300 {
		t.Fatalf("%+v %v", i, err)
	}
}

func TestAudio(t *testing.T) {
	cases := map[string][]byte{
		"mp3":  append([]byte("ID3\x04\x00"), make([]byte, 20)...),
		"ogg":  append([]byte("OggS"), make([]byte, 20)...),
		"flac": append([]byte("fLaC"), make([]byte, 20)...),
		"wav":  append([]byte("RIFF\x00\x00\x00\x00WAVEfmt "), make([]byte, 20)...),
		"m4a":  append(mk("ftyp", []byte("M4A "), u32(0), []byte("M4A mp42isom")), mk("moov")...),
	}
	for want, b := range cases {
		if a, err := Audio(b); err != nil || a.Format != want {
			t.Fatalf("%s: %+v %v", want, a, err)
		}
	}
	for _, b := range [][]byte{[]byte("MZ\x90\x00 an exe pretending to be a song"), []byte("#!/bin/sh\nrm -rf / # nope nope"), nil} {
		if _, err := Audio(b); err == nil {
			t.Fatal("accepted a non-audio file")
		}
	}
	if _, err := Audio(synthMP4(1000, "avc1", 10, 10)); err == nil {
		t.Fatal("accepted a video as audio")
	}
}

// With a real ffmpeg we also check files a real encoder made.
func TestRealEncoderFiles(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(ff, append([]string{"-y", "-loglevel", "error"}, args...)...).CombinedOutput(); err != nil {
			t.Skipf("ffmpeg could not make the fixture (%v): %s", err, out)
		}
	}
	v := filepath.Join(dir, "v.mp4")
	run("-f", "lavfi", "-i", "testsrc=size=640x360:rate=24:duration=2", "-c:v", "libx264", "-pix_fmt", "yuv420p", v)
	b, _ := os.ReadFile(v)
	info, err := Video(b, 30000)
	if err != nil || info.W != 640 || info.H != 360 || info.DurationMs < 1900 || info.DurationMs > 2100 || info.Codec != "h264" {
		t.Fatalf("%+v %v", info, err)
	}
	if _, err := Video(b, 1000); err == nil {
		t.Fatal("2 s video passed a 1 s limit")
	}
	a := filepath.Join(dir, "a.m4a")
	run("-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-c:a", "aac", a)
	ab, _ := os.ReadFile(a)
	if ai, err := Audio(ab); err != nil || ai.Format != "m4a" {
		t.Fatalf("%+v %v", ai, err)
	}
	m := filepath.Join(dir, "a.mp3")
	run("-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-c:a", "libmp3lame", m)
	mb, _ := os.ReadFile(m)
	if ai, err := Audio(mb); err != nil || ai.Format != "mp3" {
		t.Fatalf("%+v %v", ai, err)
	}
}

func FuzzVideo(f *testing.F) {
	f.Add(synthMP4(5000, "avc1", 640, 480))
	f.Add([]byte("ftypisom"))
	f.Fuzz(func(t *testing.T, b []byte) { Video(b, 30000) })
}

func FuzzImage(f *testing.F) {
	f.Add([]byte("RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x00\x00\x00\x00\x1f\x03\x00\x2b\x01\x00"))
	f.Fuzz(func(t *testing.T, b []byte) { Image(b, 1<<24) })
}
