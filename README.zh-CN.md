# webdav-sync

[English](README.md)

在本地目录与 WebDAV 目录之间做双向同步。

- **较新者胜**：两侧都有文件时，mtime 较新的一侧覆盖较旧的一侧。
- **一侧缺失则补回**：只存在于一侧的文件会复制到另一侧。
- **不传播删除**：在一侧删除文件不会同步删除另一侧，反而会被复制回来。
- **多条目**：配置是 JSON 数组，每个条目可以有独立的 WebDAV 地址、账号、密码占位符和本地/远端目录。
- **密码落盘加密**：保存在平台密钥存储中——Windows 用 DPAPI 文件，macOS 用 Keychain，Linux 用 Secret Service。明文不落配置文件、不落命令行。
- 适用于任意 WebDAV 服务器，不依赖任何云服务。

## 平台支持

| | 同步 | 密码存储 | 定时任务 |
|---|---|---|---|
| Windows | 支持 | DPAPI（`secrets\NAME.enc`） | `--install-task` 调用 `schtasks` |
| Linux | 支持 | 通过 `secret-tool` 使用 Secret Service（libsecret） | systemd user timer |
| macOS | 支持 | 通过 `security` 使用 Keychain | launchd agent |

Linux 上没有 `secret-tool` 时，直接在配置里写明文密码。

## 构建

需要 Go（版本见 `go.mod`）。

```powershell
# Windows PowerShell
$commit = git rev-parse --short HEAD
go build -trimpath -ldflags "-s -w -X main.version=v0.1.0 -X main.commit=$commit" -o webdav-sync.exe .
```

```sh
# Linux / macOS
go build -trimpath -ldflags "-s -w -X main.version=v0.1.0 -X main.commit=$(git rev-parse --short HEAD)" -o webdav-sync .
```

`webdav-sync --version` 会打印构建时注入的版本与 commit（普通 `go build` 则为
`dev` / `unknown`）。

## 数据目录

程序是单个二进制文件，数据位于：

- Windows：`%USERPROFILE%\.webdav-sync\`
- Linux：`~/.config/webdav-sync/`（`$XDG_CONFIG_HOME`）
- macOS：`~/Library/Application Support/webdav-sync/`

```
config.json
secrets\NAME.enc     # 仅 Windows；其他平台使用系统钥匙串
run-hidden.vbs       # 仅 Windows；由 --install-task 创建
webdav-sync.log      # 使用 --log-file 时写入（Windows 任务会自动带上）
```

## 配置

```powershell
webdav-sync --setup            # 缺少配置时生成模板，然后逐个提示录入密码
webdav-sync --setup --force    # 覆盖已保存的密码
```

`--setup` 必须在交互式终端运行。它会读取配置里所有 `${NAME}` 占位符，把密码以
该名字存入平台密钥存储。

新增单条配置无需手改文件：

```powershell
webdav-sync --add
```

`--add` 在交互式终端依次询问 WebDAV URL、账号、本地目录、远端目录（默认取本地目录末级名称）、
`excludes`（逗号分隔，直接回车表示不排除）、`dryRun`（`y/N`，默认 `false`）、
密码占位符名（自动分配 `WEBDAV_PASSWORD`、`WEBDAV_PASSWORD_2`…，可自定义；
与已有配置或密钥存储重名时会要求重新取名）以及掩码密码。
密码先存入平台密钥存储，再原子写回配置文件（沿用 `-config` 指定的路径），不会立即执行同步；
密钥存储不可用时中止且不改动配置文件。

`config.json` 是 JSON 数组：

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

- `url` / `account`：WebDAV 地址与账号
- `password`：`${NAME}` 从密钥存储读取；直接写密码会原样使用（并给出警告）
- `localDir`：本地目录
- `remoteDir`：相对 WebDAV 根目录的路径，首次上传时自动创建
- `excludes`：可选，按文件名、相对路径或任一上级目录匹配的通配符
- `dryRun`：可选，设为 `true` 时只打印动作

## 运行

```powershell
webdav-sync --config "$env:USERPROFILE\.webdav-sync\config.json"
webdav-sync --dry-run    # 只打印动作
webdav-sync --log-file "$env:USERPROFILE\.webdav-sync\webdav-sync.log"
```

## 定时任务

```powershell
webdav-sync --install-task -at "20:10"    # 为当前平台安装每日任务
webdav-sync --install-task -at "20:10" -task-path "\Zwei\"   # Windows：放进指定分组
webdav-sync --uninstall-task
```

- Windows：注册 `schtasks` 任务，通过隐藏的 `wscript` 启动器运行，不弹任何窗口；
  输出追加到数据目录下的 `webdav-sync.log`。
- Linux：写入并启用 `webdav-sync.service` / `webdav-sync.timer`（systemd user 单元）。
- macOS：写入并加载 launchd agent
  （`~/Library/LaunchAgents/com.wufeng5702.webdav-sync.plist`）。

## 行为约定

- 时间戳差 ≤ 2 秒视为相同，吸收时钟误差和服务器精度差异。
- 传输完成后会对齐两侧 mtime，避免下一轮来回覆盖。
- 传输采用流式读写，下载先写临时文件再 rename，失败不会留下半截文件。
- WebDAV 瞬时故障最多重试 3 次，带短退避。
- 跳过符号链接；目录按需创建。
- 文件名以斜杠分隔的相对路径匹配，各平台行为一致。
- 不区分大小写的文件系统上，仅大小写不同的文件名会被检测并跳过。
- WebDAV 服务器需要返回有意义的 mtime。

## 限制

- **不是备份**：没有历史版本、不传播删除、不留冲突副本；较新一侧会静默覆盖。
- 多台机器时钟不准时可能选错覆盖方向。
- 不处理文件名的 Unicode 规范化差异（NFD/NFC）。
- 加密密码依赖操作系统设施（Linux 需要 `secret-tool`）。

## 许可证

[MIT](LICENSE)
