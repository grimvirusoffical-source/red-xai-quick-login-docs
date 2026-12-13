//go:build !windows

package secrets

// protect/unprotect are identity off Windows: the device key relies on 0600 permissions there.
func protect(b []byte) ([]byte, error)   { return append([]byte(nil), b...), nil }
func unprotect(b []byte) ([]byte, error) { return append([]byte(nil), b...), nil }
