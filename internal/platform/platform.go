// Package platform isolates the operating-system differences used by
// webdav-sync: the data directory and filesystem case sensitivity.
package platform

import "os"

// UserHome returns the current user's home directory.
func UserHome() string {
	home, _ := os.UserHomeDir()
	return home
}
