# webdav-sync

[中文说明](README.zh-CN.md)

Bidirectional sync between a local directory and a WebDAV directory.

- **Newest wins**: when both sides have a file, the newer mtime is copied over the older one.
- **Missing side is restored**: a file present on only one side is copied to the other.
- **Deletions are never propagated**: removing a file on one side does not delete it on the other; it is copied back.
- **Multiple entries**: the config is a JSON array; each entry has its own WebDAV URL, account, password placeholder and local/remote directories.
- **Passwords at rest**: kept in the platform secret store - DPAPI files on Windows, Keychain on macOS, Secret Service on Linux. Plaintext never touches the config file or the command line.
- Works with any WebDAV server; no cloud service involved.

## Platform support

| | Sync | Password storage | Scheduling |
|---|---|---|---|
| Windows | yes | DPAPI (`secrets\NAME.enc`) | `schtasks` via `--install-task` |
| Linux | yes | Secret Service via `secret-tool` (libsecret) | systemd user timer |
| macOS | yes | Keychain via `security` | launchd agent |

Without `secret-tool` on Linux, put the password directly in the config.

## Build

Requires Go (see `go.mod`).

```powershell
# Windows PowerShell
$commit = git rev-parse --short HEAD
go build -trimpath -ldflags "-s -w -X main.version=v0.1.0 -X main.commit=$commit" -o webdav-sync.exe .
```

```sh
# Linux / macOS
go build -trimpath -ldflags "-s -w -X main.version=v0.1.0 -X main.commit=$(git rev-parse --short HEAD)" -o webdav-sync .
```

`webdav-sync --version` prints the version and commit baked in at build time
(`dev` / `unknown` for a plain `go build`).

## Data layout

The program is a single binary; data lives in:

- Windows: `%USERPROFILE%\.webdav-sync\`
- Linux: `~/.config/webdav-sync/` (`$XDG_CONFIG_HOME`)
- macOS: `~/Library/Application Support/webdav-sync/`

```
config.json
secrets\NAME.enc     # Windows only; other platforms use the OS keyring
run-hidden.vbs       # Windows only; created by --install-task
webdav-sync.log      # written when --log-file is used (the Windows task does)
```

## Configure

```powershell
webdav-sync --setup            # create a starter config if missing, then prompt for passwords
webdav-sync --setup --force    # overwrite existing stored passwords
```

`--setup` must run in an interactive terminal. It reads every `${NAME}`
placeholder from the config and stores the password in the platform secret
store under that name.

To add one entry without editing the JSON by hand:

```powershell
webdav-sync --add
```

`--add` prompts interactively for the WebDAV URL, account, local directory,
remote directory (defaults to the local directory's base name), `excludes`
(comma-separated, empty by default), `dryRun` (`y/N`, default `false`), a
password placeholder name (auto-assigned as `WEBDAV_PASSWORD`,
`WEBDAV_PASSWORD_2`, ...; customizable, and re-prompted if it collides with
the config or the secret store), and the password with masked input. The password is stored in the platform secret store before the config is
atomically rewritten at the `-config` path; no sync is run. If secret storage
fails, the command aborts without touching the config.

`config.json` is a JSON array:

```json
[
  {
    "url": "https://webdav.example.com/dav",
    "account": "user",
    "password": "${WEBDAV_PASSWORD}",
    "localDir": "C:\\Users\\you\\notes",
    "remoteDir": "notes",
    "excludes": [".git", "*.tmp"]
  }
]
```

- `url` / `account`: WebDAV endpoint and account
- `password`: `${NAME}` is looked up in the secret store; a literal value is used as-is (with a warning)
- `localDir`: local directory
- `remoteDir`: path relative to the WebDAV root; created on first upload
- `excludes`: optional glob patterns matched against file names, relative paths or any ancestor directory
- `dryRun`: optional; when `true`, only prints actions

## Run

```powershell
webdav-sync --config "$env:USERPROFILE\.webdav-sync\config.json"
webdav-sync --dry-run    # print actions only
webdav-sync --log-file "$env:USERPROFILE\.webdav-sync\webdav-sync.log"
```

## Schedule

```powershell
webdav-sync --install-task -at "20:10"    # daily task for the current platform
webdav-sync --install-task -at "20:10" -task-path "\Zwei\"   # Windows: group it in a folder
webdav-sync --uninstall-task
```

- Windows: registers a `schtasks` task that runs through a hidden `wscript`
  launcher, so no console window appears; output is appended to
  `webdav-sync.log` in the data directory.
- Linux: writes and enables `webdav-sync.service` / `webdav-sync.timer`
  (systemd user units).
- macOS: writes and bootstraps a launchd agent
  (`~/Library/LaunchAgents/com.wufeng5702.webdav-sync.plist`).

## Behavior notes

- Timestamps within 2 seconds are treated as equal, to absorb clock and server precision.
- After a transfer, mtimes are aligned with the other side to prevent ping-pong.
- Transfers stream file contents and download through a temp file + rename, so a failed transfer never leaves a truncated file.
- Transient WebDAV failures are retried up to three times with a short backoff.
- Symlinks are skipped; directories are created as needed.
- Files are matched by slash-separated relative path; matching is the same on every platform.
- Names that differ only in case are detected and skipped on case-insensitive filesystems.
- The WebDAV server must report meaningful mtimes.

## Limitations

- **Not a backup**: no history, no delete propagation, no conflict copies; the newest side silently wins.
- Clock skew between machines can pick the wrong side.
- Unicode normalization differences (NFD vs NFC) in file names are not handled.
- Encrypted secrets depend on the OS facilities (`secret-tool` on Linux).

## License

[MIT](LICENSE)
