// Package mediacheck validates uploaded media by reading the bytes, never by trusting a file name
// or a client-supplied content type: images (PNG, JPEG, WebP), short videos (MP4/MOV container with
// H.264 or HEVC) and audio (MP3, Ogg, FLAC, WAV, M4A). It is a structural check. It does not decode
// video or audio, so it cannot tell whether the frames are good or the content is allowed: that is
// review's job.
package mediacheck

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
)

// ImageInfo describes a validated image.
type ImageInfo struct {
	Format string // png | jpeg | webp
	W, H   int
	Mime   string
}

// VideoInfo describes a validated video container.
type VideoInfo struct {
	DurationMs int64
	W, H       int
	Codec      string // h264 | hevc
	Mime       string
}

// AudioInfo describes a validated audio file.
type AudioInfo struct {
	Format string // mp3 | ogg | flac | wav | m4a
	Mime   string
}

// ErrFormat is returned for anything that is not a supported, well-formed file.
var ErrFormat = errors.New("mediacheck: unsupported or malformed file")

func bad(format string, a ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrFormat, fmt.Sprintf(format, a...))
}

// Image checks a PNG, JPEG or WebP and returns its size. maxPixels bounds decompression-bomb images.
func Image(b []byte, maxPixels int) (ImageInfo, error) {
	if len(b) < 16 {
		return ImageInfo{}, bad("too small")
	}
	if bytes.HasPrefix(b, []byte("RIFF")) && len(b) >= 30 && string(b[8:12]) == "WEBP" {
		w, h, err := webpSize(b)
		if err != nil {
			return ImageInfo{}, err
		}
		if err := dims(w, h, maxPixels); err != nil {
			return ImageInfo{}, err
		}
		return ImageInfo{Format: "webp", W: w, H: h, Mime: "image/webp"}, nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return ImageInfo{}, bad("not a PNG, JPEG or WebP image")
	}
	if err := dims(cfg.Width, cfg.Height, maxPixels); err != nil {
		return ImageInfo{}, err
	}
	mime := map[string]string{"png": "image/png", "jpeg": "image/jpeg"}[format]
	return ImageInfo{Format: format, W: cfg.Width, H: cfg.Height, Mime: mime}, nil
}

func dims(w, h, maxPixels int) error {
	if w <= 0 || h <= 0 {
		return bad("empty image")
	}
	if maxPixels > 0 && w*h > maxPixels {
		return bad("image is too large (%dx%d)", w, h)
	}
	return nil
}

func webpSize(b []byte) (int, int, error) {
	if len(b) < 30 {
		return 0, 0, bad("short webp")
	}
	switch string(b[12:16]) {
	case "VP8 ":
		if len(b) < 30 || b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return 0, 0, bad("bad webp frame")
		}
		return int(binary.LittleEndian.Uint16(b[26:]) & 0x3fff), int(binary.LittleEndian.Uint16(b[28:]) & 0x3fff), nil
	case "VP8L":
		if b[20] != 0x2f {
			return 0, 0, bad("bad webp lossless header")
		}
		v := binary.LittleEndian.Uint32(b[21:])
		return int(v&0x3fff) + 1, int((v>>14)&0x3fff) + 1, nil
	case "VP8X":
		w := int(b[24]) | int(b[25])<<8 | int(b[26])<<16
		h := int(b[27]) | int(b[28])<<8 | int(b[29])<<16
		return w + 1, h + 1, nil
	}
	return 0, 0, bad("unknown webp variant")
}

// ---- ISO base media (MP4 / M4A)

type box struct {
	typ        string
	start, end int // payload range
}

func boxes(b []byte, from, to int) ([]box, error) {
	var out []box
	p := from
	for p < to {
		if to-p < 8 {
			return nil, bad("truncated box")
		}
		size := int(binary.BigEndian.Uint32(b[p:]))
		typ := string(b[p+4 : p+8])
		hdr := 8
		switch {
		case size == 1:
			if to-p < 16 {
				return nil, bad("truncated box")
			}
			s64 := binary.BigEndian.Uint64(b[p+8:])
			if s64 > uint64(to-p) {
				return nil, bad("box larger than file")
			}
			size, hdr = int(s64), 16
		case size == 0:
			size = to - p
		}
		if size < hdr || p+size > to {
			return nil, bad("bad box size")
		}
		out = append(out, box{typ, p + hdr, p + size})
		p += size
	}
	return out, nil
}

func find(bs []box, typ string) (box, bool) {
	for _, x := range bs {
		if x.typ == typ {
			return x, true
		}
	}
	return box{}, false
}

var videoBrands = map[string]bool{"isom": true, "iso2": true, "iso4": true, "iso5": true, "iso6": true, "mp41": true, "mp42": true, "avc1": true, "M4V ": true, "dash": true, "qt  ": true}
var audioBrands = map[string]bool{"M4A ": true, "M4B ": true, "mp42": true, "isom": true, "iso2": true}

func ftypBrand(b []byte) (string, error) {
	top, err := boxes(b, 0, len(b))
	if err != nil {
		return "", err
	}
	f, ok := find(top, "ftyp")
	if !ok || f.end-f.start < 8 {
		return "", bad("not an MP4 file (no ftyp)")
	}
	return string(b[f.start : f.start+4]), nil
}

// Video validates an MP4 or QuickTime file: container structure, duration (exact, from the movie
// header), size and codec. A zero maxDurationMs skips the length rule.
func Video(b []byte, maxDurationMs int64) (VideoInfo, error) {
	if len(b) < 32 {
		return VideoInfo{}, bad("too small")
	}
	brand, err := ftypBrand(b)
	if err != nil {
		return VideoInfo{}, err
	}
	if !videoBrands[brand] {
		return VideoInfo{}, bad("unsupported MP4 brand %q", brand)
	}
	top, _ := boxes(b, 0, len(b))
	moov, ok := find(top, "moov")
	if !ok {
		return VideoInfo{}, bad("no movie header (moov)")
	}
	mb, err := boxes(b, moov.start, moov.end)
	if err != nil {
		return VideoInfo{}, err
	}
	mvhd, ok := find(mb, "mvhd")
	if !ok || mvhd.end-mvhd.start < 24 {
		return VideoInfo{}, bad("no movie header (mvhd)")
	}
	ver := b[mvhd.start]
	var ts uint32
	var dur uint64
	if ver == 1 {
		if mvhd.end-mvhd.start < 32 {
			return VideoInfo{}, bad("short mvhd")
		}
		ts = binary.BigEndian.Uint32(b[mvhd.start+20:])
		dur = binary.BigEndian.Uint64(b[mvhd.start+24:])
	} else {
		ts = binary.BigEndian.Uint32(b[mvhd.start+12:])
		dur = uint64(binary.BigEndian.Uint32(b[mvhd.start+16:]))
	}
	if ts == 0 {
		return VideoInfo{}, bad("zero timescale")
	}
	// exact integer milliseconds, rounded down, so 30.000 s passes and 30.001 s does not
	ms := int64(dur * 1000 / uint64(ts))
	info := VideoInfo{DurationMs: ms, Mime: "video/mp4"}
	for _, t := range mb {
		if t.typ != "trak" {
			continue
		}
		tb, err := boxes(b, t.start, t.end)
		if err != nil {
			return VideoInfo{}, err
		}
		if tkhd, ok := find(tb, "tkhd"); ok && tkhd.end-tkhd.start >= 84 {
			off := tkhd.end - 8
			w := int(binary.BigEndian.Uint32(b[off:]) >> 16)
			h := int(binary.BigEndian.Uint32(b[off+4:]) >> 16)
			if w > 0 && h > 0 && info.W == 0 {
				info.W, info.H = w, h
			}
		}
		if codec := trackCodec(b, tb); codec != "" && info.Codec == "" {
			info.Codec = codec
		}
	}
	if info.Codec == "" {
		return VideoInfo{}, bad("the video must use H.264 or HEVC")
	}
	if info.W == 0 || info.H == 0 {
		return VideoInfo{}, bad("no picture size")
	}
	if maxDurationMs > 0 && ms > maxDurationMs {
		return VideoInfo{}, bad("the video is %.3f s long; the limit is %.3f s", float64(ms)/1000, float64(maxDurationMs)/1000)
	}
	return info, nil
}

func trackCodec(b []byte, trak []box) string {
	mdia, ok := find(trak, "mdia")
	if !ok {
		return ""
	}
	mb, err := boxes(b, mdia.start, mdia.end)
	if err != nil {
		return ""
	}
	minf, ok := find(mb, "minf")
	if !ok {
		return ""
	}
	nb, err := boxes(b, minf.start, minf.end)
	if err != nil {
		return ""
	}
	stbl, ok := find(nb, "stbl")
	if !ok {
		return ""
	}
	sb, err := boxes(b, stbl.start, stbl.end)
	if err != nil {
		return ""
	}
	stsd, ok := find(sb, "stsd")
	if !ok || stsd.end-stsd.start < 16 {
		return ""
	}
	switch string(b[stsd.start+12 : stsd.start+16]) {
	case "avc1", "avc3":
		return "h264"
	case "hvc1", "hev1":
		return "hevc"
	}
	return ""
}

// Audio checks the leading bytes of an audio file.
func Audio(b []byte) (AudioInfo, error) {
	switch {
	case len(b) < 12:
		return AudioInfo{}, bad("too small")
	case bytes.HasPrefix(b, []byte("ID3")) || (b[0] == 0xff && b[1]&0xe0 == 0xe0 && b[1]&0x06 != 0):
		return AudioInfo{Format: "mp3", Mime: "audio/mpeg"}, nil
	case bytes.HasPrefix(b, []byte("OggS")):
		return AudioInfo{Format: "ogg", Mime: "audio/ogg"}, nil
	case bytes.HasPrefix(b, []byte("fLaC")):
		return AudioInfo{Format: "flac", Mime: "audio/flac"}, nil
	case bytes.HasPrefix(b, []byte("RIFF")) && string(b[8:12]) == "WAVE":
		return AudioInfo{Format: "wav", Mime: "audio/wav"}, nil
	}
	if brand, err := ftypBrand(b); err == nil && audioBrands[brand] {
		if _, err := Video(b, 0); err == nil { // a file with a video track is a video, whatever its brand
			return AudioInfo{}, bad("this is a video file, not audio")
		}
		return AudioInfo{Format: "m4a", Mime: "audio/mp4"}, nil
	}
	return AudioInfo{}, bad("not a supported audio file (MP3, Ogg, FLAC, WAV or M4A)")
}
