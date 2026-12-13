//go:build !darwin

package devicekey

import "errors"

// NewSecureEnclave is macOS only.
func NewSecureEnclave(label string) (Signer, error) {
	return nil, errors.New("the Secure Enclave exists only on Macs; use a software device key")
}

// SecureEnclaveAvailable is false off macOS.
func SecureEnclaveAvailable() bool { return false }
