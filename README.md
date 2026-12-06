# tmux-revive

English | [简体中文](README.zh-CN.md)

Bring your named tmux sessions back after a reboot or terminal restart — windows, panes, layouts and working directories — and put every tclaude / Claude Code / Codex pane back into the exact conversation it was in, with its original launch arguments. Other foreground processes (e.g. `vim`, `npm run dev`) are re-run from their original command line.

## How it works

`tmux-revive save` walks every tmux pane and looks at its foreground process:

- **Claude Code family** (`claude`, `tclaude`): reads the registry at `<CLAUDE_CONFIG_DIR>/sessions/<pid>.json` (it records the `sessionId` and the tmux pane) from `$CLAUDE_CONFIG_DIR`, `~/.tclaude` and `~/.claude`. Restored as `<binary> --resume <id> <original args>`; flags such as `--resume`, `--continue`, `--session-id`, `--fork-session` are stripped from the original args, and `CLAUDE_CONFIG_DIR=...` is prefixed when a non-default config dir was used.
- **Codex**: finds the conversation's rollout file under `$CODEX_HOME/sessions` (default `~/.codex`) — by the id in `codex resume <id>`, or by matching the process's working directory and start time — and restores it as `codex resume <id> <original options>`. Options like `-m`, `-p`, `-s`, `-a`, `-C`, `-c` are kept; `--last`, `--all`, `--image` and the initial prompt are dropped; `CODEX_HOME=...` is prefixed when non-default. Non-interactive subcommands (`codex exec`, `codex review`, ...) are treated as ordinary processes.
- **Anything else**: the foreground command line is saved and re-run as-is.

No hooks need to be installed in any agent. Agent panes are restored in the conversation's working directory. `tmux-revive restore` recreates the sessions and types the commands into the new panes.

## Install

Requirements for building: Go 1.25+. On macOS, install tmux. On Linux, install tmux and procps (for `ps`). Linux background installation also needs a running systemd user manager.

```sh
go install github.com/kofj/tmux-revive/cmd/tmux-revive@latest
```

## Quick start

```sh
# Set up background snapshots. Omit -s for the default tmux server.
tmux-revive install -s ~/.tmux.sock -i 60

# Check whether any agent is still busy before rebooting.
tmux-revive status

# Or save, stop all agents and kill tmux in one step.
tmux-revive shutdown

# After rebooting, preview the tmux commands and then restore.
tmux-revive r -n
tmux-revive restore
```

## Commands

| Command | Alias | Options | Description |
| --- | --- | --- | --- |
| `save` | `s` | `-s`, `-f`, `-q` | Save a snapshot. `-q` suppresses messages when there is no server or no pane. |
| `restore` | `r` | `-s`, `-f`, `-n` | Restore sessions. `-n` previews the tmux commands. |
| `show` | `sh` | `-f` | Show the snapshot and the command each pane will run. |
| `status` | `st` | `-s`, `-f` | Show the state of agent panes. Exits with code `1` if any agent is busy. |
| `shutdown` | `sd` | `-s`, `-f`, `-F`, `-y`, `-t` | Save and shut down tmux. Refuses while any agent is busy unless forced. Prompts before sending `SIGTERM` to foreground processes, waits up to the timeout, then kills the server. |
| `watch` | `w` | `-s`, `-f`, `-i` | Save immediately and then periodically in the foreground until stopped. |
| `install` | `i` | `-s`, `-f`, `-i` | Install or update background saves for the current user. |
| `uninstall` | `u` | | Remove the current user's background job. |
| `completion` | | `bash`, `zsh`, `fish`, `powershell` | Generate a shell completion script. |

- `-s, --socket` uses the flag, `$TMUX_REVIVE_SOCKET`, the socket of the current `$TMUX`, the socket in the snapshot, then the default tmux server, in that order.
- `-f, --file` defaults to `$XDG_STATE_HOME/tmux-revive/snapshot.json` if set, or `~/.local/state/tmux-revive/snapshot.json`. Pass the same `-f` to `restore` if you installed the job with a custom file.
- `-i, --interval` is in seconds and defaults to `60`.
- The remaining long options are `-q, --quiet`, `-n, --dry-run`, `-F, --force`, `-y, --yes` and `-t, --timeout` (default `10s`). The previous single-dash options such as `-socket` and `-dry-run` still work.

Use `tmux-revive COMMAND --help` for command-specific options. To enable Bash completion in the current shell, run the following. Add the same line to `~/.bashrc` to load it in future interactive shells.

```bash
source <(tmux-revive completion bash)
```

### `status`

Lists every tclaude / claude / codex pane in the running tmux server:

```
SESSION  PANE      TOOL     SESSION_ID  STATE  BASIS          CWD
work     work:1.0  tclaude  3f2a9c1e    busy   status=busy    ~/src/app
work     work:1.1  codex    0199a7b2    idle   task_complete  ~/src/api

1 session(s) still running, finish them before restarting
```

- `STATE` is `busy`, `idle` or `unknown`; `BASIS` shows why. Claude Code panes use the `status` field of the session registry (`busy`, `shell`, `waiting` count as busy). Codex panes use the last `task_started` / `task_complete` / `turn_aborted` event in the rollout file, falling back to whether it was written in the last 30 seconds.
- Exit code `1` if any session is busy, otherwise `0` (`unknown` only prints a warning). When nothing is busy it also prints the time of the latest snapshot from `--file`.

## Background saves

### macOS

`install` writes `~/Library/LaunchAgents/com.kofj.tmux-revive.plist`. Launchd starts and supervises one `watch` process for the logged-in user. The process runs saves on its own timer, avoiding a launchd start and stop cycle for each snapshot. It skips idle messages and writes save errors to `save.log` beside the snapshot. After upgrading from an older version, run `tmux-revive install` again with your desired options to replace the periodic LaunchAgent.

```sh
launchctl print "gui/$(id -u)/com.kofj.tmux-revive"
```

### Linux

`install` enables `tmux-revive.timer` in the current user's systemd manager. The timer runs the one-shot `tmux-revive.service`. The unit files are written to `$XDG_CONFIG_HOME/systemd/user/` or `~/.config/systemd/user/`. Save errors go to the journal. With systemd 236 or later, the service filters routine lifecycle messages.

```sh
systemctl --user status tmux-revive.timer
journalctl --user -u tmux-revive.service
```

Run `loginctl enable-linger "$USER"` if the user manager needs to start at boot or remain active after logout. On Linux without a systemd user manager, run `tmux-revive watch` under your process supervisor, or schedule `tmux-revive save -q` yourself. [systemd user timers](https://www.freedesktop.org/software/systemd/man/latest/systemd.timer.html) · [loginctl](https://www.freedesktop.org/software/systemd/man/latest/loginctl.html#enable-linger%20%5BUSER%E2%80%A6%5D)

## Behavior and caveats

- `save` keeps the existing snapshot when tmux is not running or has no panes, so a reboot does not wipe it.
- Snapshots are written atomically with file permissions `0600`.
- `restore` skips sessions whose name already exists.
- `restore` uses the snapshot's socket when neither the flag nor the environment provides one.
- Non-agent processes are re-run from their command line as reported by `ps`, which is split on whitespace — original quoting may be lost.
- Pane scrollback and shell environment variables are not restored.

## License

[MIT](LICENSE)
