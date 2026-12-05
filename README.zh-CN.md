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

要求：macOS、tmux、Go 1.25+。

```sh
go install github.com/kofj/tmux-revive/cmd/tmux-revive@latest
```

## 快速开始

```sh
# 通过 launchd 定时自动 save（使用默认 tmux server 时可省略 -socket）
tmux-revive install -socket ~/.tmux.sock

# 重启前：检查是否还有 agent 会话在进行
tmux-revive status

# 或一键保存、关闭所有 agent 并退出 tmux
tmux-revive shutdown

# 重启后：打开终端执行恢复
tmux-revive restore -dry-run   # 预览将执行的 tmux 命令
tmux-revive restore
```

## 命令参考

| 命令 | 参数 | 说明 |
| --- | --- | --- |
| `save` | `-socket`、`-file` | 将所有 tmux 会话保存为快照 |
| `restore` | `-socket`、`-file`、`-dry-run` | 按快照重建会话；`-dry-run` 只打印 tmux 命令不执行 |
| `show` | `-file` | 打印快照内容及每个 pane 将执行的命令 |
| `status` | `-socket`, `-file` | 列出 agent pane 及其是否仍在进行；有进行中会话时退出码为 `1` |
| `shutdown` | `-socket`、`-file`、`-force`、`-yes`、`-timeout` | 重启前一键安全关闭：有进行中的 agent 时拒绝（退出码 `1`，`-force` 跳过）；保存快照；未加 `-yes` 时确认；向每个 pane 的前台进程发送 `SIGTERM` 并最多等待 `-timeout`（默认 `10s`），然后关闭 tmux server |
| `install` | `-socket`、`-interval` | 安装 launchd 任务，每 `-interval` 秒执行一次 `save` |
| `uninstall` | | 卸载 launchd 任务 |

参数默认值：

- `-socket`：依次取参数、`$TMUX_REVIVE_SOCKET`、当前 `$TMUX` 所在 socket、快照中记录的 socket，都没有则用默认 tmux server。因此 `install -socket ...` 之后，`save` / `status` / `restore` 无需再指定 `-socket`。
- `-file`：`~/.local/state/tmux-revive/snapshot.json`（设置了 `$XDG_STATE_HOME` 时为 `$XDG_STATE_HOME/tmux-revive/snapshot.json`）
- `-interval`：`60`
- `-dry-run`：`false`

### `status`

列出当前 tmux server 中所有 tclaude / claude / codex pane：

```
SESSION  PANE      TOOL     SESSION_ID  STATE  BASIS          CWD
work     work:1.0  tclaude  3f2a9c1e    busy   status=busy    ~/src/app
work     work:1.1  codex    0199a7b2    idle   task_complete  ~/src/api

1 session(s) still running, finish them before restarting
```

- `STATE` 为 `busy`、`idle` 或 `unknown`，`BASIS` 为判断依据。Claude Code 系读取会话登记表的 `status` 字段（`busy`、`shell`、`waiting` 视为进行中）；Codex 取 rollout 文件中最后一个 `task_started` / `task_complete` / `turn_aborted` 事件，没有则看文件是否在 30 秒内被写入。
- 有进行中会话时退出码为 `1`，否则为 `0`（`unknown` 仅提示手动确认）。无进行中会话时同时打印 `-file` 指定快照的最近保存时间。

## 行为与注意事项

- tmux 未运行或没有 pane 时，`save` 不覆盖已有快照，重启不会把快照冲掉。
- `restore` 跳过已存在的同名会话。
- `restore` 未指定 `-socket` 时使用快照中记录的 socket。
- launchd plist 位于 `~/Library/LaunchAgents/com.kofj.tmux-revive.plist`，`save` 的错误日志写入快照目录下的 `save.log`。
- 非 agent 进程按 `ps` 给出的命令行重跑，命令行按空白切分，可能丢失原始引号。
- 不恢复 pane 滚动历史与 shell 环境变量。

## License

[MIT](LICENSE)
