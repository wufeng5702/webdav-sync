package main

import (
	"encoding/json/v2"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gowebdav "github.com/studio-b12/gowebdav"
	"golang.org/x/net/webdav"

	"github.com/wufeng5702/webdav-sync/internal/platform"
)

func TestDefaultConfigTemplate(t *testing.T) {
	var entries []entry
	if err := json.Unmarshal([]byte(defaultConfigTemplate()), &entries); err != nil {
		t.Fatalf("template is not valid JSON: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1 entry, got %d", len(entries))
	}
	if want := filepath.Join(platform.UserHome(), "notes"); entries[0].LocalDir != want {
		t.Errorf("localDir = %q, want %q", entries[0].LocalDir, want)
	}
}

func TestExcluded(t *testing.T) {
	tests := []struct {
		rel      string
		patterns []string
		want     bool
	}{
		{"a.tmp", []string{"*.tmp"}, true},
		{"sub/a.tmp", []string{"*.tmp"}, true},
		{"sub/a.txt", []string{"*.tmp"}, false},
		{"AGENTS.md", []string{".git", "*.tmp"}, false},
		{"", nil, false},
		{".git/config", []string{".git"}, true},
		{"build/deep/x.bin", []string{"build"}, true},
		{"sub/AGENTS.md", []string{"AGENTS.md"}, true},
		{"src/main.go", []string{"src/*.go"}, true},
		{"src/deep/main.go", []string{"src/*.go"}, false},
	}
	for _, tt := range tests {
		if got := excluded(tt.rel, tt.patterns); got != tt.want {
			t.Errorf("excluded(%q, %v) = %v, want %v", tt.rel, tt.patterns, got, tt.want)
		}
	}
}

func newWebDAVServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(&webdav.Handler{
		FileSystem: webdav.NewMemFS(),
		LockSystem: webdav.NewMemLS(),
	})
	t.Cleanup(srv.Close)
	return srv
}

func writeLocal(t *testing.T, root, name, content string, mtime time.Time) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func readLocal(t *testing.T, root, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(data)
}

func TestSyncEntry(t *testing.T) {
	srv := newWebDAVServer(t)
	local := t.TempDir()
	client := gowebdav.NewClient(srv.URL, "user", "pass")
	if err := client.MkdirAll("notes", 0o755); err != nil {
		t.Fatalf("mkdir remote: %v", err)
	}
	putRemote := func(name, content string) {
		t.Helper()
		if err := client.Write("notes/"+name, []byte(content), 0o644); err != nil {
			t.Fatalf("seed remote %s: %v", name, err)
		}
	}
	readRemote := func(name string) string {
		t.Helper()
		data, err := client.Read("notes/" + name)
		if err != nil {
			t.Fatalf("read remote %s: %v", name, err)
		}
		return string(data)
	}

	now := time.Now().Truncate(time.Second)
	putRemote("download-me.txt", "remote-only")
	putRemote("local-newer.txt", "remote-old")
	putRemote("remote-newer.txt", "remote-wins")

	writeLocal(t, local, "upload-me.txt", "local-new", now)
	writeLocal(t, local, "local-newer.txt", "local-wins", now.Add(2*time.Hour))
	writeLocal(t, local, "remote-newer.txt", "local-loses", now.Add(-2*time.Hour))
	writeLocal(t, local, "skip.tmp", "tmp", now)

	e := entry{
		URL:           srv.URL,
		Account:       "user",
		LocalDir:      local,
		RemoteDir:     "notes",
		Excludes:      []string{"*.tmp"},
		passwordValue: "pass",
	}
	if err := syncEntry(e); err != nil {
		t.Fatalf("syncEntry: %v", err)
	}

	if got := readRemote("upload-me.txt"); got != "local-new" {
		t.Errorf("upload-me.txt remote = %q, want %q", got, "local-new")
	}
	if got := readLocal(t, local, "download-me.txt"); got != "remote-only" {
		t.Errorf("download-me.txt local = %q, want %q", got, "remote-only")
	}
	if got := readRemote("local-newer.txt"); got != "local-wins" {
		t.Errorf("local-newer.txt remote = %q, want %q", got, "local-wins")
	}
	if got := readLocal(t, local, "remote-newer.txt"); got != "remote-wins" {
		t.Errorf("remote-newer.txt local = %q, want %q", got, "remote-wins")
	}
	if _, err := client.Read("notes/skip.tmp"); err == nil {
		t.Error("excluded file skip.tmp was uploaded")
	}

	// Deletions are not propagated: a locally deleted file is restored.
	if err := os.Remove(filepath.Join(local, "upload-me.txt")); err != nil {
		t.Fatal(err)
	}
	if err := syncEntry(e); err != nil {
		t.Fatalf("second syncEntry: %v", err)
	}
	if got := readLocal(t, local, "upload-me.txt"); got != "local-new" {
		t.Errorf("upload-me.txt after delete = %q, want restored %q", got, "local-new")
	}
}

func TestCollidingKeys(t *testing.T) {
	keys := []string{"a.txt", "A.txt", "b.txt"}
	skip := collidingKeys(keys, true)
	if !skip["a.txt"] || !skip["A.txt"] || skip["b.txt"] {
		t.Errorf("collidingKeys = %v, want a.txt and A.txt skipped", skip)
	}
	if got := collidingKeys(keys, false); got != nil {
		t.Errorf("collidingKeys on a case-sensitive filesystem = %v, want nil", got)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "out.txt")
	if err := os.WriteFile(p, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(p, strings.NewReader("new content"), 0o755); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new content" {
		t.Errorf("content = %q, want %q", data, "new content")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

func TestOpenLogFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "out.log")
	closer, err := openLogFile(p)
	if err != nil {
		t.Fatal(err)
	}
	log.Println("hello-log")
	closer.Close()
	log.SetOutput(os.Stderr)

	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "hello-log") {
		t.Errorf("log file = %q", data)
	}
}
