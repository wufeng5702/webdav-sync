//go:build windows

package task

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wufeng5702/webdav-sync/internal/platform"
)

// hiddenLauncherVBS starts its command line with a hidden window, so the
// console program inside never flashes a console.
const hiddenLauncherVBS = `' Hidden launcher: starts a program with no visible window.
If WScript.Arguments.Count = 0 Then WScript.Quit 2
cmd = ""
For i = 0 To WScript.Arguments.Count - 1
    a = WScript.Arguments(i)
    If InStr(a, " ") > 0 Then a = """" & a & """"
    cmd = cmd & a & " "
Next
CreateObject("WScript.Shell").Run cmd, 0, False
`

func windowsTaskFullName(spec Spec) string {
	name := spec.TaskName
	if spec.TaskPath != "" && spec.TaskPath != `\` {
		name = strings.Trim(spec.TaskPath, `\`) + `\` + name
	}
	return name
}

// windowsTaskRun is the command line the task runs: wscript with the hidden
// launcher, so no console window ever appears.
func windowsTaskRun(spec Spec) string {
	vbs := filepath.Join(platform.BaseDir(), "run-hidden.vbs")
	logFile := filepath.Join(platform.BaseDir(), "webdav-sync.log")
	return fmt.Sprintf(`wscript.exe //nologo "%s" "%s" --config "%s" --log-file "%s"`, vbs, spec.Exe, spec.Config, logFile)
}

// Install registers the daily task with schtasks.
func Install(spec Spec) error {
	if _, _, err := ParseAt(spec.At); err != nil {
		return err
	}
	if err := os.MkdirAll(platform.BaseDir(), 0o700); err != nil {
		return err
	}
	vbs := filepath.Join(platform.BaseDir(), "run-hidden.vbs")
	if err := os.WriteFile(vbs, []byte(hiddenLauncherVBS), 0o600); err != nil {
		return err
	}
	out, err := exec.Command("schtasks", "/Create",
		"/TN", windowsTaskFullName(spec),
		"/SC", "DAILY", "/ST", spec.At, "/F",
		"/TR", windowsTaskRun(spec),
	).CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks: %v: %s", err, strings.TrimSpace(string(out)))
	}
	fmt.Printf("task installed: %s (daily at %s)\n", windowsTaskFullName(spec), spec.At)
	return nil
}

// Uninstall removes the task.
func Uninstall(spec Spec) error {
	out, err := exec.Command("schtasks", "/Delete", "/TN", windowsTaskFullName(spec), "/F").CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks: %v: %s", err, strings.TrimSpace(string(out)))
	}
	fmt.Printf("task removed: %s\n", windowsTaskFullName(spec))
	return nil
}
