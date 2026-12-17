//go:build darwin

package task

import (
	"strings"
	"testing"
)

func TestLaunchdPlist(t *testing.T) {
	spec := Spec{
		Exe:    "/usr/local/bin/webdav-sync",
		Config: "/Users/u/Library/Application Support/webdav-sync/config.json",
		At:     "20:10",
	}
	plist, err := launchdPlist(spec)
	if err != nil {
		t.Fatalf("launchdPlist: %v", err)
	}
	for _, want := range []string{
		"<string>" + launchdLabel + "</string>",
		"<string>/usr/local/bin/webdav-sync</string>",
		"<string>/Users/u/Library/Application Support/webdav-sync/config.json</string>",
		"<key>Hour</key>",
		"<integer>20</integer>",
		"<integer>10</integer>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist missing %q:\n%s", want, plist)
		}
	}
}
