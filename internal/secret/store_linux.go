//go:build linux

package secret

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func secretTool() (string, error) {
	tool, err := exec.LookPath("secret-tool")
	if err != nil {
		return "", errors.New("encrypted secret storage needs libsecret (secret-tool); install it or use a plaintext password in the config")
	}
	return tool, nil
}

// Store saves plain for name in the Secret Service.
func Store(_ string, name string, plain []byte) error {
	tool, err := secretTool()
	if err != nil {
		return err
	}
	cmd := exec.Command(tool, "store", "--label", "webdav-sync "+name,
		"service", "webdav-sync", "account", name)
	cmd.Stdin = strings.NewReader(string(plain))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("secret-tool store: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Load reads a password from the Secret Service.
func Load(_ string, name string) ([]byte, error) {
	tool, err := secretTool()
	if err != nil {
		return nil, err
	}
	out, err := exec.Command(tool, "lookup", "service", "webdav-sync", "account", name).Output()
	if err != nil || len(out) == 0 {
		return nil, fmt.Errorf("%w: secret not found in the Secret Service", os.ErrNotExist)
	}
	return []byte(strings.TrimSuffix(string(out), "\n")), nil
}
