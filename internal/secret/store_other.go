//go:build !windows && !darwin && !linux

package secret

import "errors"

// Store is unsupported on this platform.
func Store(string, string, []byte) error {
	return errors.New("encrypted secret storage is not supported on this platform; use a plaintext password in the config")
}

// Load is unsupported on this platform.
func Load(string, string) ([]byte, error) {
	return nil, errors.New("encrypted secret storage is not supported on this platform")
}
