//go:build linux

package task

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wufeng5702/webdav-sync/internal/platform"
)

func systemdUnitDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(platform.UserHome(), ".config")
	}
	return filepath.Join(dir, "systemd", "user")
}

func systemdServiceUnit(spec Spec) string {
	return fmt.Sprintf(`[Unit]
Description=webdav-sync

[Service]
Type=oneshot
ExecStart="%s" --config "%s"
`, spec.Exe, spec.Config)
}

func systemdTimerUnit(at string) string {
	return fmt.Sprintf(`[Unit]
Description=Daily webdav-sync

[Timer]
OnCalendar=*-*-* %s:00
Persistent=true

[Install]
WantedBy=timers.target
`, at)
}

// Install writes and enables a systemd user timer.
func Install(spec Spec) error {
	if _, _, err := ParseAt(spec.At); err != nil {
		return err
	}
	dir := systemdUnitDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "webdav-sync.service"), []byte(systemdServiceUnit(spec)), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "webdav-sync.timer"), []byte(systemdTimerUnit(spec.At)), 0o644); err != nil {
		return err
	}
	if out, err := exec.Command("systemctl", "--user", "daemon-reload").CombinedOutput(); err != nil {
		return fmt.Errorf("units written to %s; systemctl --user daemon-reload failed: %v: %s", dir, err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command("systemctl", "--user", "enable", "--now", "webdav-sync.timer").CombinedOutput(); err != nil {
		return fmt.Errorf("units written to %s; systemctl --user enable --now webdav-sync.timer failed: %v: %s", dir, err, strings.TrimSpace(string(out)))
	}
	fmt.Printf("task installed: systemd user timer webdav-sync.timer (daily at %s)\n", spec.At)
	return nil
}

// Uninstall disables and removes the timer.
func Uninstall(spec Spec) error {
	_, _ = exec.Command("systemctl", "--user", "disable", "--now", "webdav-sync.timer").CombinedOutput()
	dir := systemdUnitDir()
	_ = os.Remove(filepath.Join(dir, "webdav-sync.timer"))
	_ = os.Remove(filepath.Join(dir, "webdav-sync.service"))
	if out, err := exec.Command("systemctl", "--user", "daemon-reload").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl --user daemon-reload: %v: %s", err, strings.TrimSpace(string(out)))
	}
	fmt.Println("task removed: webdav-sync.timer")
	return nil
}
