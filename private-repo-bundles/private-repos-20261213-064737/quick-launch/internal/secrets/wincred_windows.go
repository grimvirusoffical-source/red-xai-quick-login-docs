//go:build windows

package secrets

import (
	"errors"
	"syscall"
	"unsafe"
)

// WinCred stores generic credentials in the Windows Credential Manager, target "QuickLaunch:<name>".
// UNTESTED at runtime (cross-compiled on Linux).
type WinCred struct{}

func NewWinCred() (Backend, error) { return WinCred{}, nil }

func (WinCred) Name() string { return "wincred" }

var (
	advapi32       = syscall.NewLazyDLL("advapi32.dll")
	procCredRead   = advapi32.NewProc("CredReadW")
	procCredWrite  = advapi32.NewProc("CredWriteW")
	procCredDelete = advapi32.NewProc("CredDeleteW")
	procCredFree   = advapi32.NewProc("CredFree")
)

type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        syscall.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

const (
	credTypeGeneric      = 1
	credPersistLocalMach = 2
	errorNotFound        = 1168
)

func target(name string) *uint16 {
	p, _ := syscall.UTF16PtrFromString("QuickLaunch:" + name)
	return p
}

func (WinCred) Get(name string) ([]byte, error) {
	var pc *credential
	r, _, err := procCredRead.Call(uintptr(unsafe.Pointer(target(name))), credTypeGeneric, 0, uintptr(unsafe.Pointer(&pc)))
	if r == 0 {
		if en, ok := err.(syscall.Errno); ok && en == errorNotFound {
			return nil, ErrNotFound
		}
		return nil, errors.New("secrets: CredRead failed: " + err.Error())
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(pc)))
	out := make([]byte, pc.CredentialBlobSize)
	copy(out, unsafe.Slice(pc.CredentialBlob, pc.CredentialBlobSize))
	return out, nil
}

func (WinCred) Set(name string, value []byte) error {
	user, _ := syscall.UTF16PtrFromString("quicklaunch")
	c := credential{Type: credTypeGeneric, TargetName: target(name), CredentialBlobSize: uint32(len(value)), CredentialBlob: &value[0], Persist: credPersistLocalMach, UserName: user}
	r, _, err := procCredWrite.Call(uintptr(unsafe.Pointer(&c)), 0)
	if r == 0 {
		return errors.New("secrets: CredWrite failed: " + err.Error())
	}
	return nil
}

func (WinCred) Delete(name string) error {
	r, _, err := procCredDelete.Call(uintptr(unsafe.Pointer(target(name))), credTypeGeneric, 0)
	if r == 0 {
		if en, ok := err.(syscall.Errno); ok && en == errorNotFound {
			return ErrNotFound
		}
		return errors.New("secrets: CredDelete failed: " + err.Error())
	}
	return nil
}
