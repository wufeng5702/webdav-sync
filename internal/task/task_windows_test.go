//go:build windows

package task

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/wufeng5702/webdav-sync/internal/platform"
)

func TestWindowsTaskSpec(t *testing.T) {
	spec := Spec{
		Exe:      `C:\Program Files\bin\webdav-sync.exe`,
		Config:   `C:\Users\me\.webdav-sync\config.json`,
		At:       "20:10",
		TaskName: "webdav-sync",
		TaskPath: `\Zwei\`,
	}
	if got := windowsTaskFullName(spec); got != `Zwei\webdav-sync` {
		t.Errorf("windowsTaskFullName = %q", got)
	}
	run := windowsTaskRun(spec)
	logFile := filepath.Join(platform.BaseDir(), "webdav-sync.log")
	for _, want := range []string{"wscript.exe //nologo", `"C:\Program Files\bin\webdav-sync.exe"`, `--config "C:\Users\me\.webdav-sync\config.json"`, `--log-file "` + logFile + `"`} {
		if !strings.Contains(run, want) {
			t.Errorf("windowsTaskRun = %q, missing %q", run, want)
		}
	}

	spec.TaskPath = `\`
	if got := windowsTaskFullName(spec); got != "webdav-sync" {
		t.Errorf("windowsTaskFullName at root = %q", got)
	}
}
