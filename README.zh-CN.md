# tmux-revive

[English](README.md) | 简体中文

在电脑或终端重启后恢复 tmux 命名会话（窗口、pane、布局、工作目录），并让每个 pane 中的 tclaude / Claude Code / Codex 回到原来的那个对话（保留原启动参数）；其它前台进程（如 `vim`、`npm run dev`）按原命令行重新运行。

## 原理

`tmux-revive save` 遍历所有 tmux pane，检查其前台进程：

- **Claude Code 系**（`claude`、`tclaude`）：从 `$CLAUDE_CONFIG_DIR`、`~/.tclaude`、`~/.claude` 读取 `<CLAUDE_CONFIG_DIR>/sessions/<pid>.json` 登记表（含 `sessionId` 与 tmux pane），恢复为 `<binary> --resume <id> <原参数>`；原参数中的 `--resume`、`--continue`、`--session-id`、`--fork-session` 等会被去掉，使用非默认配置目录时会加上 `CLAUDE_CONFIG_DIR=...` 前缀。
- **Codex**：在 `$CODEX_HOME/sessions`（默认 `~/.codex`）下定位该对话的 rollout 文件——按 `codex resume <id>` 中的 id，或按进程工作目录与启动时间匹配——恢复为 `codex resume <id> <原选项>`。`-m`、`-p`、`-s`、`-a`、`-C`、`-c` 等选项保留；`--last`、`--all`、`--image` 与首条 prompt 去掉；使用非默认目录时加 `CODEX_HOME=...` 前缀。`codex exec`、`codex review` 等非交互子命令按普通进程处理。
- **其它进程**：保存前台命令行，恢复时原样重跑。

无需在任何 agent 中安装 hook。agent pane 恢复到该对话的工作目录。`tmux-revive restore` 重建会话，并把命令输入到新 pane 中执行。

## 安装

构建需要 Go 1.25+。macOS 需要 tmux。Linux 需要 tmux 和 procps（提供 `ps`）。在 Linux 上安装后台任务还需要正在运行的 systemd 用户管理器。

```sh
go install github.com/kofj/tmux-revive/cmd/tmux-revive@latest
```

## 快速开始

```sh
# 安装后台定期快照任务。使用默认 tmux server 时可省略 -s。
tmux-revive install -s ~/.tmux.sock -i 60

# 重启前检查是否还有 agent 会话在进行。
tmux-revive status

# 或一键保存、关闭所有 agent 并退出 tmux。
tmux-revive shutdown

# 重启后先预览 tmux 命令，再恢复会话。
tmux-revive r -n
tmux-revive restore
```

## 命令参考

| 命令 | 别名 | 参数 | 说明 |
| --- | --- | --- | --- |
| `save` | `s` | `-s`、`-f`、`-q` | 保存快照。没有 tmux server 或 pane 时，`-q` 隐藏提示。 |
| `restore` | `r` | `-s`、`-f`、`-n` | 从快照恢复会话。用 `-n` 预览 tmux 命令。 |
| `show` | `sh` | `-f` | 查看快照和各 pane 将运行的命令。 |
| `status` | `st` | `-s`、`-f` | 查看 agent pane 状态。有进行中的 agent 时退出码为 `1`。 |
| `shutdown` | `sd` | `-s`、`-f`、`-F`、`-y`、`-t` | 保存快照并关闭 tmux。有进行中的 agent 时须强制关闭。确认后向前台进程发送 `SIGTERM`，等待至超时后关闭 tmux server。 |
| `watch` | `w` | `-s`、`-f`、`-i` | 在前台立即保存一次，随后定期保存，直到进程被停止。 |
| `install` | `i` | `-s`、`-f`、`-i` | 安装或更新当前用户的后台快照任务。 |
| `uninstall` | `u` | | 移除当前用户的后台任务。 |
| `completion` | | `bash`、`zsh`、`fish`、`powershell` | 生成 shell 补全脚本。 |

- `-s, --socket` 依次取命令行参数、`$TMUX_REVIVE_SOCKET`、当前 `$TMUX` 的 socket、快照记录的 socket，最后使用 tmux 默认 socket。
- `-f, --file` 默认取 `$XDG_STATE_HOME/tmux-revive/snapshot.json`，未设置时取 `~/.local/state/tmux-revive/snapshot.json`。安装时如果通过 `-f` 指定了自定义快照，恢复时也传入同一路径。
- `-i, --interval` 以秒为单位，默认 `60`。
- 其他长参数为 `-q, --quiet`、`-n, --dry-run`、`-F, --force`、`-y, --yes` 和 `-t, --timeout`（默认 `10s`）。原来的 `-socket`、`-dry-run` 等单横线参数仍可使用。

使用 `tmux-revive 命令 --help` 查看该命令的参数。在当前 Bash 会话中运行以下命令启用补全。也可将同一行加入 `~/.bashrc`，让后续交互式会话自动启用。

```bash
source <(tmux-revive completion bash)
```

### `status`

列出当前 tmux server 中所有 tclaude / claude / codex pane：

```
SESSION  PANE      TOOL     SESSION_ID  STATE  BASIS          CWD
work     work:1.0  tclaude  3f2a9c1e    busy   status=busy    ~/src/app
work     work:1.1  codex    0199a7b2    idle   task_complete  ~/src/api

1 session(s) still running, finish them before restarting
```

- `STATE` 为 `busy`、`idle` 或 `unknown`，`BASIS` 为判断依据。Claude Code 系读取会话登记表的 `status` 字段（`busy`、`shell`、`waiting` 视为进行中）；Codex 取 rollout 文件中最后一个 `task_started` / `task_complete` / `turn_aborted` 事件，没有则看文件是否在 30 秒内被写入。
- 有进行中会话时退出码为 `1`，否则为 `0`（`unknown` 仅提示手动确认）。无进行中会话时同时打印 `--file` 指定快照的最近保存时间。

## 后台定期保存

### macOS

`install` 写入 `~/Library/LaunchAgents/com.kofj.tmux-revive.plist`。launchd 为已登录的用户启动并监督一个常驻的 `watch` 进程，由该进程自行计时，省去每次快照的任务启动和退出。没有 tmux server 或 pane 时会安静跳过，保存错误写入快照同目录下的 `save.log`。从旧版升级后，用所需参数重新运行 `tmux-revive install`，即可替换旧的定时 LaunchAgent。

```sh
launchctl print "gui/$(id -u)/com.kofj.tmux-revive"
```

### Linux

`install` 在当前用户的 systemd 管理器中启用 `tmux-revive.timer`，由定时器触发一次性的 `tmux-revive.service`。单元文件位于 `$XDG_CONFIG_HOME/systemd/user/` 或 `~/.config/systemd/user/`。保存错误写入 journal。systemd 236 及以上会过滤此服务的常规启停日志。

```sh
systemctl --user status tmux-revive.timer
journalctl --user -u tmux-revive.service
```

如果需要开机时启动用户管理器，或退出登录后继续运行，可执行 `loginctl enable-linger "$USER"`。没有 systemd 用户管理器时，可以用已有的进程管理器运行 `tmux-revive watch`，或自行定时运行 `tmux-revive save -q`。[systemd 用户定时器](https://www.freedesktop.org/software/systemd/man/latest/systemd.timer.html) · [loginctl](https://www.freedesktop.org/software/systemd/man/latest/loginctl.html#enable-linger%20%5BUSER%E2%80%A6%5D)

## 行为与注意事项

- tmux 未运行或没有 pane 时，`save` 不覆盖已有快照，重启不会把快照冲掉。
- 快照以原子方式写入，文件权限为 `0600`。
- `restore` 跳过已存在的同名会话。
- `restore` 在参数和环境都未提供 socket 时使用快照中记录的 socket。
- 非 agent 进程按 `ps` 给出的命令行重跑，命令行按空白切分，可能丢失原始引号。
- 不恢复 pane 滚动历史与 shell 环境变量。

## License

[MIT](LICENSE)
