// Package secret stores WebDAV passwords in the platform secret store:
// DPAPI-protected files on Windows, the Keychain on macOS, and the Secret
// Service on Linux.
package secret

import (
	"errors"
	"fmt"
	"os"
)

// Read loads the stored password for name and returns it as a string.
func Read(baseDir, name string) (string, error) {
	plain, err := Load(baseDir, name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("password not found for %s\nrun webdav-sync --setup to store it, or edit the config file", name)
		}
		return "", fmt.Errorf("cannot load password %s: %v\nrun webdav-sync --setup to re-enter it", name, err)
	}
	return string(plain), nil
}

// Exists reports whether a password for name is already stored.
func Exists(baseDir, name string) (bool, error) {
	_, err := Load(baseDir, name)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}
