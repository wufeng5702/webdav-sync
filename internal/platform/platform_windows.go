//go:build windows

package platform

import "path/filepath"

// BaseDir keeps the historical location on Windows.
func BaseDir() string { return filepath.Join(UserHome(), ".webdav-sync") }

// CaseInsensitiveFS reports whether path names are compared case-insensitively.
func CaseInsensitiveFS() bool { return true }
