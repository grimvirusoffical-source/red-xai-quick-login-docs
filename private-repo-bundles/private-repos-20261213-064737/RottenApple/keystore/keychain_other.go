//go:build !darwin

package keystore

// NewSystemKeychain is only available on macOS.
func NewSystemKeychain(service string) (Store, error) { return nil, ErrUnsupported }
