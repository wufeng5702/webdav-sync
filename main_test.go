package main

import (
	"bufio"
	"encoding/json/jsontext"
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

// stubInteractive replaces terminal input and secret storage with in-memory
// fakes, returning the map of stored passwords.
func stubInteractive(t *testing.T, input, password string) map[string]string {
	t.Helper()
	oldReader, oldTerminal, oldPassword := stdinReader, isTerminal, readPassword
	oldRead, oldLoad, oldStore, oldExists := secretRead, secretLoad, secretStore, secretExists
	stored := map[string]string{}
	stdinReader = bufio.NewReader(strings.NewReader(input))
	isTerminal = func() bool { return true }
	readPassword = func(string) (string, error) { return password, nil }
	secretRead = func(_ string, name string) (string, error) {
		v, ok := stored[name]
		if !ok {
			return "", os.ErrNotExist
		}
		return v, nil
	}
	secretLoad = func(_ string, name string) ([]byte, error) {
		v, ok := stored[name]
		if !ok {
			return nil, os.ErrNotExist
		}
		return []byte(v), nil
	}
	secretStore = func(_ string, name string, plain []byte) error {
		stored[name] = string(plain)
		return nil
	}
	secretExists = func(_ string, name string) (bool, error) {
		_, ok := stored[name]
		return ok, nil
	}
	t.Cleanup(func() {
		stdinReader, isTerminal, readPassword = oldReader, oldTerminal, oldPassword
		secretRead, secretLoad, secretStore, secretExists = oldRead, oldLoad, oldStore, oldExists
	})
	return stored
}

func TestParseExcludes(t *testing.T) {
	if got := parseExcludes(" .git, *.tmp , , build "); len(got) != 3 || got[0] != ".git" || got[1] != "*.tmp" || got[2] != "build" {
		t.Errorf("parseExcludes = %v", got)
	}
	if got := parseExcludes(""); got != nil {
		t.Errorf("parseExcludes(empty) = %v, want nil", got)
	}
}

func TestDefaultRemoteDir(t *testing.T) {
	tests := []struct{ in, want string }{
		{filepath.Join(t.TempDir(), "notes"), "notes"},
		{string(filepath.Separator), ""},
	}
	for _, tt := range tests {
		if got := defaultRemoteDir(tt.in); got != tt.want {
			t.Errorf("defaultRemoteDir(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestNextPasswordName(t *testing.T) {
	used := map[string]bool{"WEBDAV_PASSWORD": true, "WEBDAV_PASSWORD_2": true}
	if got := nextPasswordName(used); got != "WEBDAV_PASSWORD_3" {
		t.Errorf("nextPasswordName = %q, want WEBDAV_PASSWORD_3", got)
	}
	if got := nextPasswordName(nil); got != "WEBDAV_PASSWORD" {
		t.Errorf("nextPasswordName(nil) = %q, want WEBDAV_PASSWORD", got)
	}
}

func TestRunAddCreatesConfig(t *testing.T) {
	local := filepath.Join(t.TempDir(), "notes")
	cfg := filepath.Join(t.TempDir(), "sub", "config.json")
	input := "https://dav.example.com\nalice\n" + local + "\n\n.git, *.tmp\n\n\n"
	stored := stubInteractive(t, input, "s3cr3t")

	if err := runAdd(cfg); err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	var entries []entry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("invalid config JSON: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1 entry, got %d", len(entries))
	}
	e := entries[0]
	if e.URL != "https://dav.example.com" || e.Account != "alice" || e.LocalDir != local ||
		e.RemoteDir != "notes" || e.Password != "${WEBDAV_PASSWORD}" || e.DryRun {
		t.Errorf("unexpected entry: %+v", e)
	}
	if len(e.Excludes) != 2 || e.Excludes[0] != ".git" || e.Excludes[1] != "*.tmp" {
		t.Errorf("excludes = %v", e.Excludes)
	}
	if stored["WEBDAV_PASSWORD"] != "s3cr3t" {
		t.Errorf("stored password = %q, want s3cr3t", stored["WEBDAV_PASSWORD"])
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Error("config does not end with a newline")
	}
	ref := filepath.Join(t.TempDir(), "ref.json")
	if err := os.WriteFile(ref, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	refInfo, err := os.Stat(ref)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != refInfo.Mode().Perm() {
		t.Errorf("config permissions = %o, want %o", info.Mode().Perm(), refInfo.Mode().Perm())
	}
}

func TestRunAddAppendsAndRejectsDuplicateName(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	initial := []entry{{URL: "https://old.example.com", Account: "bob", Password: "${WEBDAV_PASSWORD}", LocalDir: "old"}}
	data, err := json.Marshal(initial, jsontext.WithIndent("  "))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, data, 0o600); err != nil {
		t.Fatal(err)
	}
	input := "https://new.example.com\ncarol\nnewdir\n\n\n\nWEBDAV_PASSWORD\nCUSTOM_PASS\n"
	stored := stubInteractive(t, input, "pw2")
	stored["WEBDAV_PASSWORD"] = "pw1"

	if err := runAdd(cfg); err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	got, err := loadConfig(cfg)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if len(got) != 2 || got[0].Password != "${WEBDAV_PASSWORD}" || got[1].Password != "${CUSTOM_PASS}" {
		t.Fatalf("unexpected entries: %+v", got)
	}
	if got[1].Excludes != nil || got[1].RemoteDir != "newdir" {
		t.Errorf("unexpected second entry: %+v", got[1])
	}
	if stored["CUSTOM_PASS"] != "pw2" || stored["WEBDAV_PASSWORD"] != "pw1" {
		t.Errorf("stored passwords changed unexpectedly: %v", stored)
	}
}

func TestRunAddDryRun(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	input := "https://dav.example.com\nalice\nnotes\n\n\nmaybe\ny\n\n"
	stubInteractive(t, input, "pw")

	if err := runAdd(cfg); err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	got, err := loadConfig(cfg)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if len(got) != 1 || !got[0].DryRun || got[0].Password != "${WEBDAV_PASSWORD}" {
		t.Fatalf("expected dryRun=true and default placeholder, got %+v", got)
	}
}

func TestRunAddAutoPasswordName(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	initial := []entry{{URL: "https://old.example.com", Account: "bob", Password: "${WEBDAV_PASSWORD}", LocalDir: "old"}}
	data, err := json.Marshal(initial, jsontext.WithIndent("  "))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, data, 0o600); err != nil {
		t.Fatal(err)
	}
	input := "https://new.example.com\ncarol\nnewdir\n\n\n\n\n"
	stored := stubInteractive(t, input, "pw2")

	if err := runAdd(cfg); err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	got, err := loadConfig(cfg)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if len(got) != 2 || got[1].Password != "${WEBDAV_PASSWORD_2}" {
		t.Fatalf("unexpected entries: %+v", got)
	}
	if stored["WEBDAV_PASSWORD_2"] != "pw2" {
		t.Errorf("stored password = %q, want pw2", stored["WEBDAV_PASSWORD_2"])
	}
}

func TestRunAddRequiresTerminal(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	oldTerminal := isTerminal
	isTerminal = func() bool { return false }
	t.Cleanup(func() { isTerminal = oldTerminal })
	if err := runAdd(cfg); err == nil {
		t.Fatal("runAdd succeeded without a terminal")
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Errorf("config was created without a terminal: %v", err)
	}
}

func TestRunAddSecretFailureKeepsConfig(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	original := "[]\n"
	if err := os.WriteFile(cfg, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	stubInteractive(t, "https://dav.example.com\nalice\nnotes\n\n\n\n\n", "pw")
	secretStore = func(string, string, []byte) error { return os.ErrPermission }

	if err := runAdd(cfg); err == nil {
		t.Fatal("runAdd succeeded despite secret store failure")
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Errorf("config changed despite secret store failure: %q", data)
	}
}
