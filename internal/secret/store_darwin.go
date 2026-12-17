//go:build darwin

package secret

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const service = "webdav-sync"

// Store saves plain for name in the macOS Keychain.
func Store(_ string, name string, plain []byte) error {
	// -U updates an existing item. The value is passed as an argument, visible
	// only to the same user's processes while it runs.
	out, err := exec.Command("security", "add-generic-password", "-U",
		"-s", service, "-a", name, "-w", string(plain)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("security add-generic-password: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Load reads a password from the macOS Keychain.
func Load(_ string, name string) ([]byte, error) {
	out, err := exec.Command("security", "find-generic-password",
		"-s", service, "-a", name, "-w").Output()
	if err != nil {
		// security exits non-zero for a missing item; treat it as not found.
		return nil, fmt.Errorf("%w: keychain lookup: %v", os.ErrNotExist, err)
	}
	return []byte(strings.TrimSuffix(string(out), "\n")), nil
}
