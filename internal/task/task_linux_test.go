//go:build linux

package task

import (
	"strings"
	"testing"
)

func TestSystemdUnits(t *testing.T) {
	spec := Spec{
		Exe:    "/usr/local/bin/webdav-sync",
		Config: "/home/u/.config/webdav-sync/config.json",
		At:     "20:10",
	}
	service := systemdServiceUnit(spec)
	if !strings.Contains(service, `ExecStart="/usr/local/bin/webdav-sync" --config "/home/u/.config/webdav-sync/config.json"`) {
		t.Errorf("service unit = %q", service)
	}
	timer := systemdTimerUnit(spec.At)
	if !strings.Contains(timer, "OnCalendar=*-*-* 20:10:00") || !strings.Contains(timer, "Persistent=true") {
		t.Errorf("timer unit = %q", timer)
	}
}
