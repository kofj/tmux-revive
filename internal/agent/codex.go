package agent

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kofj/tmux-revive/internal/snapshot"
)

type ProcInfo struct {
	Cwd   string
	Start time.Time
}

func CodexHome() string {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return filepath.Clean(dir)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

func CodexRollout(home, sessionID string) (string, error) {
	suffix := "-" + sessionID + ".jsonl"
	var found string
	err := filepath.WalkDir(filepath.Join(home, "sessions"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "rollout-") && strings.HasSuffix(entry.Name(), suffix) {
			found = path
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("codex session %s: %w", sessionID, fs.ErrNotExist)
	}
	return found, nil
}

func InspectProc(pid int) (ProcInfo, bool) {
	out, err := exec.Command("lsof", "-a", "-p", fmt.Sprint(pid), "-d", "cwd", "-Fn").Output()
	if err != nil {
		return ProcInfo{}, false
	}
	var info ProcInfo
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "n") {
			info.Cwd = line[1:]
		}
	}
	cmd := exec.Command("ps", "-o", "lstart=", "-p", fmt.Sprint(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err = cmd.Output()
	if err != nil {
		return ProcInfo{}, false
	}
	info.Start, err = time.ParseInLocation(time.ANSIC, strings.TrimSpace(string(out)), time.Local)
	return info, err == nil && info.Cwd != ""
}

type codexInvocation struct {
	subcommand string
	session    string
	cd         string
	args       []string
}

var codexValueOptions = map[string]bool{
	"-c": true, "--config": true, "--enable": true, "--disable": true,
	"--remote": true, "--remote-auth-token-env": true, "-m": true, "--model": true,
	"--local-provider": true, "-p": true, "--profile": true, "-s": true, "--sandbox": true,
	"-C": true, "--cd": true, "--add-dir": true, "-a": true, "--ask-for-approval": true,
}

var codexDroppedFlags = map[string]bool{
	"--last": true, "--all": true, "--include-non-interactive": true, "--worktree": true,
}

var codexOtherCommands = map[string]bool{
	"agents": true, "exec": true, "e": true, "review": true, "login": true, "logout": true,
	"mcp": true, "plugin": true, "app-server": true, "remote-control": true, "app": true,
	"completion": true, "update": true, "doctor": true, "sandbox": true, "debug": true,
	"apply": true, "a": true, "queue": true, "archive": true, "delete": true,
	"migrate-rollouts": true, "migrate-nfs-db": true, "unarchive": true, "cloud": true,
	"exec-server": true, "features": true, "help": true,
}

func parseCodexArgs(args []string) (codexInvocation, bool) {
	var inv codexInvocation
	positionals := 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			i = len(args)
		case arg == "-h", arg == "--help", arg == "-V", arg == "--version":
			return inv, false
		case arg == "-i", arg == "--image":
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
		case strings.HasPrefix(arg, "--image="):
		case codexDroppedFlags[arg]:
		case codexValueOptions[arg]:
			if i+1 < len(args) {
				i++
				if arg == "-C" || arg == "--cd" {
					inv.cd = args[i]
				}
				inv.args = append(inv.args, arg, args[i])
			}
		case strings.HasPrefix(arg, "-"):
			if value, ok := strings.CutPrefix(arg, "--cd="); ok {
				inv.cd = value
			}
			inv.args = append(inv.args, arg)
		default:
			positionals++
			switch {
			case positionals == 1 && (arg == "resume" || arg == "fork"):
				inv.subcommand = arg
			case positionals == 1 && codexOtherCommands[arg]:
				return inv, false
			case positionals == 2 && inv.subcommand != "":
				inv.session = arg
			}
		}
	}
	return inv, true
}

type rolloutMeta struct {
	ID        string          `json:"id"`
	Cwd       string          `json:"cwd"`
	Timestamp time.Time       `json:"timestamp"`
	Source    json.RawMessage `json:"source"`
}

func readRolloutMeta(path string) (rolloutMeta, bool) {
	f, err := os.Open(path)
	if err != nil {
		return rolloutMeta{}, false
	}
	defer f.Close()
	var line struct {
		Type    string      `json:"type"`
		Payload rolloutMeta `json:"payload"`
	}
	if json.NewDecoder(f).Decode(&line) != nil || line.Type != "session_meta" || line.Payload.ID == "" {
		return rolloutMeta{}, false
	}
	return line.Payload, true
}

func codexSession(home string, inv codexInvocation, info ProcInfo) rolloutMeta {
	if inv.subcommand == "resume" && inv.session != "" {
		if path, err := CodexRollout(home, inv.session); err == nil {
			if meta, ok := readRolloutMeta(path); ok {
				return meta
			}
		}
		return rolloutMeta{ID: inv.session}
	}
	cwd := info.Cwd
	if inv.cd != "" {
		if filepath.IsAbs(inv.cd) {
			cwd = filepath.Clean(inv.cd)
		} else {
			cwd = filepath.Join(cwd, inv.cd)
		}
	}
	resumed := inv.subcommand == "resume"
	since := info.Start.Add(-time.Second)
	var best rolloutMeta
	var bestModified time.Time
	filepath.WalkDir(filepath.Join(home, "sessions"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasPrefix(entry.Name(), "rollout-") || !strings.HasSuffix(entry.Name(), ".jsonl") {
			return nil
		}
		stat, err := entry.Info()
		if err != nil || stat.ModTime().Before(since) {
			return nil
		}
		meta, ok := readRolloutMeta(path)
		if !ok || meta.Cwd != cwd || !strings.HasPrefix(string(meta.Source), `"`) {
			return nil
		}
		if resumed {
			if meta.Timestamp.Before(since) && stat.ModTime().After(bestModified) {
				best, bestModified = meta, stat.ModTime()
			}
		} else if !meta.Timestamp.Before(since) && (best.ID == "" || meta.Timestamp.Before(best.Timestamp)) {
			best = meta
		}
		return nil
	})
	return best
}

func (d Detector) detectCodex(p Proc, userArgs []string) (*snapshot.Agent, bool) {
	inv, ok := parseCodexArgs(userArgs)
	if !ok {
		return nil, false
	}
	inspect := d.Inspect
	if inspect == nil {
		inspect = InspectProc
	}
	info, ok := inspect(p.PID)
	if !ok {
		return nil, false
	}
	home := CodexHome()
	session := codexSession(home, inv, info)
	if session.ID == "" {
		return nil, false
	}
	return &snapshot.Agent{Binary: "codex", Args: inv.args, SessionID: session.ID, ConfigDir: home, Cwd: session.Cwd}, true
}
