package quicklaunch

import (
	"bytes"
	"testing"
)

// These parsers read untrusted developer files; they must never panic or hang.

func FuzzParsePlist(f *testing.F) {
	f.Add([]byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleName</key><string>x</string><key>a</key><array><integer>1</integer><true/></array></dict></plist>`))
	f.Add([]byte("bplist00\xd1\x01\x02Q1Q2\x08\x0b\r\x00\x00\x00\x00\x00\x00\x01\x01\x00\x00\x00\x00\x00\x00\x00\x03\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x0e"))
	f.Add([]byte(`<plist><dict><key>k</key></dict></plist>`))
	f.Add(bytes.Repeat([]byte("<array>"), 2000))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<16 {
			return
		}
		_, _ = ParsePlist(b)
	})
}

func FuzzParseMachO(f *testing.F) {
	f.Add([]byte{0xcf, 0xfa, 0xed, 0xfe, 0x07, 0x00, 0x00, 0x01, 0x03, 0, 0, 0, 0x02, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	f.Add([]byte{0xca, 0xfe, 0xba, 0xbe, 0, 0, 0, 2})
	f.Add([]byte("#!/bin/sh\necho hi\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<16 {
			return
		}
		_ = Sniff(b)
		_, _ = ParseMachO(bytes.NewReader(b))
	})
}
