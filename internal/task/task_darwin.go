//go:build darwin

package task

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wufeng5702/webdav-sync/internal/platform"
)

const launchdLabel = "com.wufeng5702.webdav-sync"

func launchAgentDir() string {
	return filepath.Join(platform.UserHome(), "Library", "LaunchAgents")
}

func launchdPlistPath() string {
	return filepath.Join(launchAgentDir(), launchdLabel+".plist")
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

func launchdPlist(spec Spec) (string, error) {
	hour, minute, err := ParseAt(spec.At)
	if err != nil {
		return "", err
	}
	logFile := xmlEscape(filepath.Join(platform.UserHome(), "Library", "Logs", "webdav-sync.log"))
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>%s</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
        <string>--config</string>
        <string>%s</string>
    </array>
    <key>StartCalendarInterval</key>
    <dict>
        <key>Hour</key>
        <integer>%d</integer>
        <key>Minute</key>
        <integer>%d</integer>
    </dict>
    <key>StandardOutPath</key>
    <string>%s</string>
    <key>StandardErrorPath</key>
    <string>%s</string>
</dict>
</plist>
`, launchdLabel, xmlEscape(spec.Exe), xmlEscape(spec.Config), hour, minute, logFile, logFile), nil
}

// Install writes and bootstraps a launchd agent.
func Install(spec Spec) error {
	plist, err := launchdPlist(spec)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(launchAgentDir(), 0o755); err != nil {
		return err
	}
	p := launchdPlistPath()
	if err := os.WriteFile(p, []byte(plist), 0o644); err != nil {
		return err
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	if out, err := exec.Command("launchctl", "bootstrap", domain, p).CombinedOutput(); err != nil {
		return fmt.Errorf("plist written to %s; launchctl bootstrap %s failed: %v: %s", p, domain, err, strings.TrimSpace(string(out)))
	}
	fmt.Printf("task installed: launchd agent %s (daily at %s)\n", launchdLabel, spec.At)
	return nil
}

// Uninstall boots out and removes the agent.
func Uninstall(spec Spec) error {
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	_, _ = exec.Command("launchctl", "bootout", domain+"/"+launchdLabel).CombinedOutput()
	if err := os.Remove(launchdPlistPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	fmt.Printf("task removed: %s\n", launchdLabel)
	return nil
}
