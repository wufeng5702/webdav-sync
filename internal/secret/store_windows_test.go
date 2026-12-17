//go:build windows

package secret

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if err := Store(dir, "TEST", []byte("hunter2")); err != nil {
		t.Fatalf("Store: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets", "TEST.enc")); err != nil {
		t.Fatalf("secret file missing: %v", err)
	}
	got, err := Load(dir, "TEST")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if string(got) != "hunter2" {
		t.Errorf("Load = %q, want %q", got, "hunter2")
	}
	if _, err := Load(dir, "MISSING"); !os.IsNotExist(err) {
		t.Errorf("Load missing = %v, want os.ErrNotExist", err)
	}
}
