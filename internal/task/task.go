// Package task installs and removes the daily scheduled task on each platform.
package task

import (
	"fmt"
	"strconv"
	"strings"
)

// Spec describes the scheduled task to install.
type Spec struct {
	Exe      string
	Config   string
	At       string // HH:MM
	TaskName string
	TaskPath string // Windows task folder, e.g. "\"
}

// ParseAt parses a HH:MM time.
func ParseAt(at string) (hour, minute int, err error) {
	parts := strings.SplitN(strings.TrimSpace(at), ":", 2)
	if len(parts) == 2 {
		hour, err = strconv.Atoi(parts[0])
		if err == nil {
			minute, err = strconv.Atoi(parts[1])
		}
	}
	if err != nil || len(parts) != 2 || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("invalid time %q, want HH:MM", at)
	}
	return hour, minute, nil
}
