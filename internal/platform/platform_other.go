//go:build !windows && !darwin && !linux

package platform

import (
	"os"
	"path/filepath"
)

// BaseDir follows the platform config directory on other Unix systems.
func BaseDir() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "webdav-sync")
	}
	return filepath.Join(UserHome(), ".webdav-sync")
}

// CaseInsensitiveFS reports whether path names are compared case-insensitively.
func CaseInsensitiveFS() bool { return false }
