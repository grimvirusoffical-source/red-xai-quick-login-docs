//go:build windows

package secrets

import (
	"errors"
	"syscall"
	"unsafe"
)

// DPAPI (CryptProtectData) wraps the device key so it can only be opened by this Windows user.
// UNTESTED at runtime (built on Linux).

var (
	crypt32       = syscall.NewLazyDLL("crypt32.dll")
	kernel32      = syscall.NewLazyDLL("kernel32.dll")
	procProtect   = crypt32.NewProc("CryptProtectData")
	procUnprotect = crypt32.NewProc("CryptUnprotectData")
	procLocalFree = kernel32.NewProc("LocalFree")
)

type dataBlob struct {
	cb uint32
	pb *byte
}

func blobOf(b []byte) *dataBlob {
	if len(b) == 0 {
		return &dataBlob{}
	}
	return &dataBlob{cb: uint32(len(b)), pb: &b[0]}
}

func (d *dataBlob) bytes() []byte {
	out := make([]byte, d.cb)
	copy(out, unsafe.Slice(d.pb, d.cb))
	return out
}

const cryptprotectUIForbidden = 0x1

func protect(b []byte) ([]byte, error) {
	var out dataBlob
	r, _, err := procProtect.Call(uintptr(unsafe.Pointer(blobOf(b))), 0, 0, 0, 0, cryptprotectUIForbidden, uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		return nil, errors.New("secrets: CryptProtectData failed: " + err.Error())
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pb)))
	return out.bytes(), nil
}

func unprotect(b []byte) ([]byte, error) {
	var out dataBlob
	r, _, err := procUnprotect.Call(uintptr(unsafe.Pointer(blobOf(b))), 0, 0, 0, 0, cryptprotectUIForbidden, uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		return nil, errors.New("secrets: CryptUnprotectData failed: " + err.Error())
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pb)))
	return out.bytes(), nil
}
