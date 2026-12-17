//go:build !windows && !linux && !darwin

package task

import "errors"

// Install is unsupported on this platform.
func Install(Spec) error {
	return errors.New("task installation is not supported on this platform")
}

// Uninstall is unsupported on this platform.
func Uninstall(Spec) error {
	return errors.New("task installation is not supported on this platform")
}
