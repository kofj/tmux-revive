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

Requirements: macOS, tmux, Go 1.25+.

```sh
go install github.com/kofj/tmux-revive/cmd/tmux-revive@latest
```

## Quick start

```sh
# Save periodically via launchd (omit -socket for the default tmux server)
tmux-revive install -socket ~/.tmux.sock

# Before rebooting: check whether any agent is still working
tmux-revive status

# Or save, stop all agents and kill tmux in one step
tmux-revive shutdown

# After rebooting: open a terminal and restore
tmux-revive restore -dry-run   # preview the tmux commands
tmux-revive restore
```

## Commands

| Command | Flags | Description |
| --- | --- | --- |
| `save` | `-socket`, `-file` | Snapshot all tmux sessions to the file |
| `restore` | `-socket`, `-file`, `-dry-run` | Recreate sessions from the snapshot; `-dry-run` prints tmux commands instead of running them |
| `show` | `-file` | Print the snapshot and the command each pane will run |
| `status` | `-socket`, `-file` | Show agent panes and whether they are still busy; exits `1` if any session is in progress |
| `shutdown` | `-socket`, `-file`, `-force`, `-yes`, `-timeout` | Safe one-step shutdown before a reboot: refuses (exit `1`) if any agent is busy unless `-force`, saves a snapshot, asks for confirmation unless `-yes`, sends `SIGTERM` to each pane's foreground process and waits up to `-timeout` (default `10s`), then kills the tmux server |
| `install` | `-socket`, `-interval` | Install a launchd agent that runs `save` every `-interval` seconds |
| `uninstall` | | Remove the launchd agent |

Flag defaults:

- `-socket`: resolved in order: the flag, `$TMUX_REVIVE_SOCKET`, the socket of the current `$TMUX`, the socket recorded in the snapshot, then the default tmux server. So after `install -socket ...`, `save` / `status` / `restore` need no `-socket`.
- `-file`: `~/.local/state/tmux-revive/snapshot.json` (`$XDG_STATE_HOME/tmux-revive/snapshot.json` if set)
- `-interval`: `60`
- `-dry-run`: `false`

### `status`

Lists every tclaude / claude / codex pane in the running tmux server:

```
SESSION  PANE      TOOL     SESSION_ID  STATE  BASIS          CWD
work     work:1.0  tclaude  3f2a9c1e    busy   status=busy    ~/src/app
work     work:1.1  codex    0199a7b2    idle   task_complete  ~/src/api

1 session(s) still running, finish them before restarting
```

- `STATE` is `busy`, `idle` or `unknown`; `BASIS` shows why. Claude Code panes use the `status` field of the session registry (`busy`, `shell`, `waiting` count as busy). Codex panes use the last `task_started` / `task_complete` / `turn_aborted` event in the rollout file, falling back to whether it was written in the last 30 seconds.
- Exit code `1` if any session is busy, otherwise `0` (`unknown` only prints a warning). When nothing is busy it also prints the time of the latest snapshot from `-file`.

## Behavior and caveats

- `save` keeps the existing snapshot when tmux is not running or has no panes, so a reboot does not wipe it.
- `restore` skips sessions whose name already exists.
- `restore` without `-socket` uses the socket recorded in the snapshot.
- The launchd plist is `~/Library/LaunchAgents/com.kofj.tmux-revive.plist`; `save` errors are logged to `save.log` in the snapshot directory.
- Non-agent processes are re-run from their command line as reported by `ps`, which is split on whitespace — original quoting may be lost.
- Pane scrollback and shell environment variables are not restored.

## License

[MIT](LICENSE)
