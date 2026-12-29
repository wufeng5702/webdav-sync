// webdav-sync: bidirectional WebDAV sync, newest timestamp wins.
// Passwords live in the platform secret store (DPAPI on Windows, Keychain on
// macOS, Secret Service on Linux); see secret_*.go.
package main

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	gowebdav "github.com/studio-b12/gowebdav"
	"golang.org/x/term"

	"github.com/wufeng5702/webdav-sync/internal/platform"
	"github.com/wufeng5702/webdav-sync/internal/secret"
	"github.com/wufeng5702/webdav-sync/internal/task"
)

type entry struct {
	URL       string   `json:"url"`
	Account   string   `json:"account"`
	Password  string   `json:"password"`
	LocalDir  string   `json:"localDir"`
	RemoteDir string   `json:"remoteDir"`
	Excludes  []string `json:"excludes,omitempty"`
	DryRun    bool     `json:"dryRun,omitempty"`

	passwordValue string `json:"-"`
}

type fileState struct {
	mod  time.Time
	size int64
}

var (
	envRef          = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)
	passwordNameRef = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Overridden in tests to simulate interactive input and an isolated secret store.
var (
	stdinReader  = bufio.NewReader(os.Stdin)
	isTerminal   = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
	readPassword = readMasked
	secretRead   = secret.Read
	secretLoad   = secret.Load
	secretStore  = secret.Store
	secretExists = secret.Exists
)

// Overridden at build time:
//
//	-ldflags "-X main.version=v0.1.0 -X main.commit=abc1234"
var (
	version = "dev"
	commit  = "unknown"
)

const skew = 2 * time.Second

// defaultConfigTemplate returns a generic starter config rooted at the
// current user's home directory, so --setup works on any machine.
func defaultConfigTemplate() string {
	tpl := []entry{{
		URL:       "https://webdav.example.com/dav",
		Account:   "user",
		Password:  "${WEBDAV_PASSWORD}",
		LocalDir:  filepath.Join(platform.UserHome(), "notes"),
		RemoteDir: "notes",
		Excludes:  []string{".git", "*.tmp"},
	}}
	data, _ := json.Marshal(tpl, jsontext.WithIndent("  "))
	return string(data) + "\n"
}

func configFile() string { return filepath.Join(platform.BaseDir(), "config.json") }

func loadConfig(file string) ([]entry, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("config file not found: %s\nedit the config file, or run webdav-sync --setup to generate a default config and store passwords, or run webdav-sync --add", file)
		}
		return nil, fmt.Errorf("failed to read config file: %s: %v", file, err)
	}
	return parseConfig(file, data, false)
}

func parseConfig(file string, data []byte, allowEmpty bool) ([]entry, error) {
	var entries []entry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("invalid config file: %s: %v\nexpected a JSON array; fix the file and retry", file, err)
	}
	if !allowEmpty && len(entries) == 0 {
		return nil, fmt.Errorf("config array is empty: %s\nadd at least one sync entry to the config file", file)
	}
	return entries, nil
}

func readEntriesForAdd(file string) ([]entry, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to read config file: %s: %v", file, err)
	}
	return parseConfig(file, data, true)
}

func writeConfigAtomic(file string, entries []entry) (err error) {
	data, err := json.Marshal(entries, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(file)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if err = f.Chmod(0o600); err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func resolvePassword(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if m := envRef.FindStringSubmatch(raw); m != nil {
		return secretRead(platform.BaseDir(), m[1])
	}
	if raw == "" {
		return "", errors.New("password is empty; use ${ENV_NAME} and run webdav-sync --setup, or put a literal password in the config")
	}
	log.Printf("warning: plaintext password in config; prefer ${ENV_NAME} with --setup")
	return raw, nil
}

func collectPlaceholders(entries []entry) []string {
	var names []string
	for _, e := range entries {
		if m := envRef.FindStringSubmatch(strings.TrimSpace(e.Password)); m != nil {
			names = append(names, m[1])
		}
	}
	sort.Strings(names)
	result := []string{}
	for _, name := range names {
		if len(result) == 0 || result[len(result)-1] != name {
			result = append(result, name)
		}
	}
	return result
}

// readMasked reads a line from the terminal without echoing the actual input,
// printing one '*' per character instead.
func readMasked(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("password input requires an interactive terminal")
	}
	fmt.Fprint(os.Stderr, prompt)

	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return "", fmt.Errorf("cannot switch the terminal to raw mode: %v\nrun --setup from an interactive terminal", err)
	}
	defer term.Restore(fd, oldState)

	reader := stdinReader
	var buf []byte
	printed := 0
	redraw := func() {
		// Erase only the mask area with backspaces; never move back to column 0,
		// otherwise the prompt itself gets overwritten.
		for i := 0; i < printed; i++ {
			fmt.Fprint(os.Stderr, "\b \b")
		}
		count := utf8.RuneCount(buf)
		fmt.Fprint(os.Stderr, strings.Repeat("*", count))
		printed = count
	}

	for {
		b, err := reader.ReadByte()
		if err != nil {
			fmt.Fprintln(os.Stderr)
			return "", err
		}
		switch b {
		case '\r', '\n':
			fmt.Fprintln(os.Stderr)
			return string(buf), nil
		case 3: // Ctrl+C
			fmt.Fprintln(os.Stderr)
			return "", errors.New("cancelled")
		case 8, 127: // Backspace
			if len(buf) > 0 {
				_, size := utf8.DecodeLastRune(buf)
				buf = buf[:len(buf)-size]
			}
		default:
			if b < 32 {
				continue
			}
			buf = append(buf, b)
		}
		redraw()
	}
}

func runSetup(force bool) error {
	cfg := configFile()
	if _, err := os.Stat(cfg); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(cfg, []byte(defaultConfigTemplate()), 0o600); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "generated default config: %s\nreview url / account / directories, then enter passwords.\n", cfg)
	}
	entries, err := loadConfig(cfg)
	if err != nil {
		return err
	}
	names := collectPlaceholders(entries)
	if len(names) == 0 {
		return fmt.Errorf("no ${ENV_NAME} password placeholders in config file: %s", cfg)
	}
	if !isTerminal() {
		return errors.New("--setup requires an interactive terminal")
	}

	for _, name := range names {
		if !force {
			if _, err := secretLoad(platform.BaseDir(), name); err == nil {
				fmt.Fprintf(os.Stderr, "%s: password already stored, skipping (use --force to overwrite)\n", name)
				continue
			}
		}
		password, err := readPassword(fmt.Sprintf("WebDAV password for %s: ", name))
		if err != nil {
			return fmt.Errorf("failed to read password: %v", err)
		}
		if password == "" {
			return fmt.Errorf("%s: password must not be empty", name)
		}
		if err := secretStore(platform.BaseDir(), name, []byte(password)); err != nil {
			return fmt.Errorf("failed to store password %s: %v", name, err)
		}
		fmt.Fprintf(os.Stderr, "%s: stored\n", name)
	}
	return nil
}

// promptLine reads one line from stdin; an empty reply returns def.
func promptLine(prompt, def string) (string, error) {
	if def != "" {
		fmt.Fprintf(os.Stderr, "%s [%s]: ", prompt, def)
	} else {
		fmt.Fprintf(os.Stderr, "%s: ", prompt)
	}
	line, err := stdinReader.ReadString('\n')
	if err != nil && (err != io.EOF || line == "") {
		return "", err
	}
	v := strings.TrimSpace(line)
	if v == "" {
		v = def
	}
	return v, nil
}

func promptRequired(prompt string) (string, error) {
	for {
		v, err := promptLine(prompt, "")
		if err != nil {
			return "", err
		}
		if v != "" {
			return v, nil
		}
		fmt.Fprintln(os.Stderr, "value must not be empty")
	}
}

func promptBool(prompt string, def bool) (bool, error) {
	choice := "y/N"
	if def {
		choice = "Y/n"
	}
	for {
		v, err := promptLine(prompt+" ("+choice+")", "")
		if err != nil {
			return false, err
		}
		switch strings.ToLower(v) {
		case "":
			return def, nil
		case "y", "yes", "true", "1":
			return true, nil
		case "n", "no", "false", "0":
			return false, nil
		}
		fmt.Fprintln(os.Stderr, "enter y or n")
	}
}

func parseExcludes(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func defaultRemoteDir(localDir string) string {
	base := filepath.Base(filepath.Clean(os.ExpandEnv(localDir)))
	if base == "." || base == "/" || base == "\\" {
		return ""
	}
	return base
}

func nextPasswordName(used map[string]bool) string {
	for i := 1; ; i++ {
		name := "WEBDAV_PASSWORD"
		if i > 1 {
			name = fmt.Sprintf("WEBDAV_PASSWORD_%d", i)
		}
		if !used[name] {
			return name
		}
	}
}

func promptPasswordName(used map[string]bool) (string, error) {
	def := nextPasswordName(used)
	for {
		name, err := promptLine("Password placeholder name", def)
		if err != nil {
			return "", err
		}
		if name == "" {
			name = def
		}
		if !passwordNameRef.MatchString(name) {
			fmt.Fprintln(os.Stderr, "invalid name; use letters, digits and underscore, starting with a letter or underscore")
			continue
		}
		exists, err := secretExists(platform.BaseDir(), name)
		if err != nil {
			return "", fmt.Errorf("cannot check password name %s: %v", name, err)
		}
		if used[name] || exists {
			fmt.Fprintf(os.Stderr, "%s: name already in use; enter a different name\n", name)
			continue
		}
		return name, nil
	}
}

// runAdd interactively collects one sync entry, stores its password in the
// platform secret store, and appends the entry to cfg without syncing.
func runAdd(cfg string) error {
	if !isTerminal() {
		return errors.New("--add requires an interactive terminal")
	}
	entries, err := readEntriesForAdd(cfg)
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, name := range collectPlaceholders(entries) {
		used[name] = true
	}

	fmt.Fprintln(os.Stderr, "Add a sync entry (press Ctrl+C to cancel).")
	url, err := promptRequired("WebDAV URL")
	if err != nil {
		return err
	}
	account, err := promptRequired("Account")
	if err != nil {
		return err
	}
	localDir, err := promptRequired("Local directory")
	if err != nil {
		return err
	}
	remoteDir, err := promptLine("Remote directory", defaultRemoteDir(localDir))
	if err != nil {
		return err
	}
	excludesRaw, err := promptLine("Excludes (comma-separated)", "")
	if err != nil {
		return err
	}
	dryRun, err := promptBool("Dry run", false)
	if err != nil {
		return err
	}
	name, err := promptPasswordName(used)
	if err != nil {
		return err
	}
	password, err := readPassword(fmt.Sprintf("WebDAV password for %s: ", name))
	if err != nil {
		return fmt.Errorf("failed to read password: %v", err)
	}
	if password == "" {
		return fmt.Errorf("%s: password must not be empty", name)
	}
	if err := secretStore(platform.BaseDir(), name, []byte(password)); err != nil {
		return fmt.Errorf("failed to store password %s: %v", name, err)
	}
	entries = append(entries, entry{
		URL:       url,
		Account:   account,
		Password:  "${" + name + "}",
		LocalDir:  localDir,
		RemoteDir: remoteDir,
		Excludes:  parseExcludes(excludesRaw),
		DryRun:    dryRun,
	})
	if err := writeConfigAtomic(cfg, entries); err != nil {
		return fmt.Errorf("failed to write config file %s: %v", cfg, err)
	}
	fmt.Fprintf(os.Stderr, "added entry to %s (password stored as ${%s})\nrun webdav-sync to start syncing\n", cfg, name)
	return nil
}

func isAuthError(err error) bool {
	for err != nil {
		if gowebdav.IsErrCode(err, 401) || gowebdav.IsErrCode(err, 403) {
			return true
		}
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			if statusErr, ok := pathErr.Err.(gowebdav.StatusError); ok &&
				(statusErr.Status == 401 || statusErr.Status == 403) {
				return true
			}
		}
		var statusErr gowebdav.StatusError
		if errors.As(err, &statusErr) && (statusErr.Status == 401 || statusErr.Status == 403) {
			return true
		}
		err = errors.Unwrap(err)
	}
	return false
}

func syncError(err error) error {
	if isAuthError(err) {
		return fmt.Errorf("WebDAV authentication failed: %v\ncheck url / account in the config, or re-enter the password with webdav-sync --setup", err)
	}
	if strings.Contains(err.Error(), "local directory error") {
		return err
	}
	return fmt.Errorf("sync failed: %v\ncheck url / remoteDir in the config, or the network connection", err)
}

// excluded reports whether rel (slash-separated, relative to the sync root)
// matches any pattern. A pattern also matches an ancestor directory, so
// ".git" excludes ".git/config". Matching uses path.Match so behavior is the
// same on every platform.
func excluded(rel string, patterns []string) bool {
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return false
	}
	parts := strings.Split(rel, "/")
	for _, pattern := range patterns {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}
		for i := 1; i <= len(parts); i++ {
			if ok, _ := path.Match(pattern, strings.Join(parts[:i], "/")); ok {
				return true
			}
		}
		if ok, _ := path.Match(pattern, parts[len(parts)-1]); ok {
			return true
		}
	}
	return false
}

func scanLocal(root string, patterns []string) (map[string]fileState, error) {
	result := make(map[string]fileState)
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("local directory error: %q does not exist or is not accessible: %v\ncheck localDir in the config", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("local directory error: localDir is not a directory: %s", root)
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if excluded(key, patterns) {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		result[key] = fileState{mod: fi.ModTime(), size: fi.Size()}
		return nil
	})
	return result, err
}

func scanRemote(client *gowebdav.Client, root string, patterns []string) (map[string]fileState, error) {
	result := make(map[string]fileState)
	root = strings.Trim(root, "/")

	if root != "" {
		var statErr error
		if err := withRetry(func() error {
			_, statErr = client.Stat(root)
			return statErr
		}); err != nil {
			if !gowebdav.IsErrNotFound(err) {
				return nil, fmt.Errorf("cannot access remote directory %q: %w", root, err)
			}
			return result, nil
		}
	}

	var visit func(string) error
	visit = func(dir string) error {
		var items []os.FileInfo
		if err := withRetry(func() error {
			var readErr error
			items, readErr = client.ReadDir(dir)
			return readErr
		}); err != nil {
			return fmt.Errorf("cannot read remote directory %q: %w", dir, err)
		}
		for _, item := range items {
			full := path.Join(dir, item.Name())
			rel := strings.TrimPrefix(strings.TrimPrefix(full, root), "/")
			if excluded(rel, patterns) {
				continue
			}
			if item.IsDir() {
				if err := visit(full); err != nil {
					return err
				}
				continue
			}
			result[rel] = fileState{mod: item.ModTime(), size: item.Size()}
		}
		return nil
	}
	if err := visit(root); err != nil {
		return nil, err
	}
	return result, nil
}

func sortedKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func syncEntry(e entry) error {
	localRoot, err := filepath.Abs(os.ExpandEnv(e.LocalDir))
	if err != nil {
		return err
	}
	client := gowebdav.NewClient(e.URL, e.Account, e.passwordValue)
	remoteRoot := strings.Trim(e.RemoteDir, "/")

	log.Printf("sync %s -> %s (remote %q, dry-run=%v)", localRoot, e.URL, remoteRoot, e.DryRun)

	local, err := scanLocal(localRoot, e.Excludes)
	if err != nil {
		return err
	}
	remote, err := scanRemote(client, remoteRoot, e.Excludes)
	if err != nil {
		return err
	}

	seen := make(map[string]bool)
	for _, key := range sortedKeys(local) {
		seen[key] = true
	}
	for _, key := range sortedKeys(remote) {
		seen[key] = true
	}
	skip := collidingKeys(sortedKeys(seen), platform.CaseInsensitiveFS())

	var failures []string
	for _, key := range sortedKeys(seen) {
		if skip[key] {
			continue
		}
		localPath := filepath.Join(localRoot, filepath.FromSlash(key))
		remotePath := path.Join(remoteRoot, key)
		l, hasLocal := local[key]
		r, hasRemote := remote[key]

		switch {
		case !hasRemote:
			if e.DryRun {
				log.Printf("[upload]   %s (missing remotely)", key)
				continue
			}
			if err := withRetry(func() error { return upload(client, localPath, remotePath) }); err != nil {
				failures = append(failures, fmt.Sprintf("upload %s: %v", key, err))
			}
		case !hasLocal:
			if e.DryRun {
				log.Printf("[download] %s (missing locally)", key)
				continue
			}
			if err := withRetry(func() error { return download(client, remotePath, localPath, r.mod) }); err != nil {
				failures = append(failures, fmt.Sprintf("download %s: %v", key, err))
			}
		case l.mod.After(r.mod.Add(skew)):
			if e.DryRun {
				log.Printf("[upload]   %s (local newer)", key)
				continue
			}
			if err := withRetry(func() error { return upload(client, localPath, remotePath) }); err != nil {
				failures = append(failures, fmt.Sprintf("upload %s: %v", key, err))
			}
		case r.mod.After(l.mod.Add(skew)):
			if e.DryRun {
				log.Printf("[download] %s (remote newer)", key)
				continue
			}
			if err := withRetry(func() error { return download(client, remotePath, localPath, r.mod) }); err != nil {
				failures = append(failures, fmt.Sprintf("download %s: %v", key, err))
			}
		default:
			log.Printf("[skip]     %s", key)
		}
	}

	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

// openLogFile appends log output to path in addition to stderr.
func openLogFile(path string) (io.Closer, error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	return f, nil
}

// withRetry retries transient WebDAV failures with a short backoff.
func withRetry(fn func() error) error {
	const attempts = 3
	var err error
	for attempt := 1; attempt <= attempts; attempt++ {
		if err = fn(); err == nil {
			return nil
		}
		if isAuthError(err) || gowebdav.IsErrNotFound(err) {
			return err
		}
		if attempt < attempts {
			time.Sleep(time.Duration(attempt) * time.Second)
		}
	}
	return err
}

// writeFileAtomic writes r to path through a temp file and a rename, so a
// failed transfer never leaves a truncated file behind.
func writeFileAtomic(path string, r io.Reader, perm fs.FileMode) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".webdav-sync-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if _, err = io.Copy(tmp, r); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmpName, perm); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// collidingKeys returns keys whose names differ only in case; they cannot
// coexist on a case-insensitive filesystem, so the sync skips them.
func collidingKeys(keys []string, caseInsensitive bool) map[string]bool {
	if !caseInsensitive {
		return nil
	}
	groups := make(map[string][]string)
	for _, key := range keys {
		lower := strings.ToLower(key)
		groups[lower] = append(groups[lower], key)
	}
	skip := make(map[string]bool)
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		sort.Strings(group)
		log.Printf("warning: %s differ only in case; skipping them on this filesystem", strings.Join(group, ", "))
		for _, key := range group {
			skip[key] = true
		}
	}
	return skip
}

func upload(client *gowebdav.Client, localPath, remotePath string) error {
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	parent := path.Dir(remotePath)
	if parent != "." && parent != "/" {
		if err := client.MkdirAll(parent, 0o755); err != nil {
			return err
		}
	}
	if err := client.WriteStreamWithLength(remotePath, f, info.Size(), 0o644); err != nil {
		return err
	}
	if remoteInfo, err := client.Stat(remotePath); err == nil {
		_ = os.Chtimes(localPath, remoteInfo.ModTime(), remoteInfo.ModTime())
	}
	log.Printf("[upload]   %s", remotePath)
	return nil
}

func download(client *gowebdav.Client, remotePath, localPath string, mod time.Time) error {
	stream, err := client.ReadStream(remotePath)
	if err != nil {
		return err
	}
	defer stream.Close()
	if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		return err
	}
	perm := fs.FileMode(0o644)
	if info, err := os.Stat(localPath); err == nil {
		perm = info.Mode().Perm() // keep the executable bit etc.
	}
	if err := writeFileAtomic(localPath, stream, perm); err != nil {
		return err
	}
	if err := os.Chtimes(localPath, mod, mod); err != nil {
		return err
	}
	log.Printf("[download] %s", localPath)
	return nil
}

func main() {
	cfg := flag.String("config", configFile(), "path to the JSON config array")
	dryRun := flag.Bool("dry-run", false, "print actions without writing files")
	setup := flag.Bool("setup", false, "interactively store passwords for all placeholders")
	add := flag.Bool("add", false, "interactively add one sync entry to the config file")
	force := flag.Bool("force", false, "with --setup: overwrite existing password files")
	showVersion := flag.Bool("version", false, "print version and commit, then exit")
	installTaskFlag := flag.Bool("install-task", false, "install a daily scheduled task")
	uninstallTaskFlag := flag.Bool("uninstall-task", false, "remove the scheduled task")
	at := flag.String("at", "20:10", "time for -install-task (HH:MM)")
	taskNameFlag := flag.String("task-name", "webdav-sync", "scheduled task name")
	taskPathFlag := flag.String("task-path", "\\", "Windows task folder, e.g. \\Zwei\\")
	logFile := flag.String("log-file", "", "append log output to this file")
	flag.Parse()

	if *logFile != "" {
		closer, err := openLogFile(*logFile)
		if err != nil {
			log.Fatalf("cannot open log file: %v", err)
		}
		defer closer.Close()
	}

	if *showVersion {
		fmt.Printf("webdav-sync %s (commit %s)\n", version, commit)
		return
	}

	if *installTaskFlag || *uninstallTaskFlag {
		exe, err := os.Executable()
		if err != nil {
			log.Fatalf("cannot locate executable: %v", err)
		}
		cfgAbs, err := filepath.Abs(*cfg)
		if err != nil {
			log.Fatalf("cannot resolve config path: %v", err)
		}
		spec := task.Spec{Exe: exe, Config: cfgAbs, At: *at, TaskName: *taskNameFlag, TaskPath: *taskPathFlag}
		if *installTaskFlag {
			if err := task.Install(spec); err != nil {
				log.Fatalf("install task: %v", err)
			}
			return
		}
		if err := task.Uninstall(spec); err != nil {
			log.Fatalf("uninstall task: %v", err)
		}
		return
	}

	if *setup {
		if err := runSetup(*force); err != nil {
			log.Fatalf("password setup failed: %v", err)
		}
		return
	}

	if *add {
		if err := runAdd(*cfg); err != nil {
			log.Fatalf("add entry failed: %v", err)
		}
		return
	}

	entries, err := loadConfig(*cfg)
	if err != nil {
		log.Fatalf("config error: %v", err)
	}

	failed := false
	for i := range entries {
		e := &entries[i]
		if e.URL == "" || e.Account == "" || e.LocalDir == "" {
			log.Printf("config error: entry %d is missing url / account / localDir\nedit: %s", i+1, *cfg)
			failed = true
			continue
		}
		password, err := resolvePassword(e.Password)
		if err != nil {
			log.Printf("password error: entry %d: %v", i+1, err)
			failed = true
			continue
		}
		e.passwordValue = password
		e.DryRun = e.DryRun || *dryRun
		if err := syncEntry(*e); err != nil {
			log.Printf("%v", syncError(err))
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
	log.Println("all entries synced")
}
