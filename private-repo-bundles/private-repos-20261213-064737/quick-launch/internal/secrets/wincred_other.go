//go:build !windows

package secrets

func NewWinCred() (Backend, error) { return nil, ErrUnsupported }
