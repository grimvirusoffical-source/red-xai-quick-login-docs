//go:build darwin

package devicekey

// NewSecureEnclave would create (or load) a P-256 key inside the Secure Enclave under the given label.
// STUB: compiled for macOS so the code path exists, but it is not implemented (needs CryptoKit through cgo or
// the Swift launcher shell, and a Mac to test on). It always returns ErrSecureEnclaveNotBuilt.
func NewSecureEnclave(label string) (Signer, error) { return nil, ErrSecureEnclaveNotBuilt }

// SecureEnclaveAvailable is false until the Secure Enclave signer is built.
func SecureEnclaveAvailable() bool { return false }
