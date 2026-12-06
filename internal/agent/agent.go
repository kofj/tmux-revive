package agent

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/kofj/tmux-revive/internal/snapshot"
)

type Entry struct {
	PID       int
	SessionID string
	Cwd       string
	Tmux      string
	ConfigDir string
}

type Proc struct {
	PID, PPID int
	Args      []string
}

type Detector struct {
	Procs    map[int]Proc
	Registry []Entry
	Inspect  func(pid int) (ProcInfo, bool)
}

func ConfigDirs() []string {
	home, _ := os.UserHomeDir()
	candidates := []string{os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".tclaude"), filepath.Join(home, ".claude")}
	seen := map[string]bool{}
	var dirs []string
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		dir = filepath.Clean(dir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func LoadRegistry(dirs []string) ([]Entry, error) {
	var entries []Entry
	for _, dir := range dirs {
		files, err := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			var record struct {
				PID       int    `json:"pid"`
				SessionID string `json:"sessionId"`
				Cwd       string `json:"cwd"`
				Tmux      string `json:"tmux"`
			}
			if json.Unmarshal(data, &record) != nil || record.PID <= 0 || record.SessionID == "" || !alive(record.PID) {
				continue
			}
			entries = append(entries, Entry{PID: record.PID, SessionID: record.SessionID, Cwd: record.Cwd, Tmux: record.Tmux, ConfigDir: dir})
		}
	}
	return entries, nil
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func ProcessTable() (map[int]Proc, error) {
	out, err := exec.Command("ps", "-ww", "-axo", "pid=,ppid=,args=").Output()
	if err != nil {
		return nil, err
	}
	procs := map[int]Proc{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			continue
		}
		procs[pid] = Proc{PID: pid, PPID: ppid, Args: fields[2:]}
	}
	return procs, nil
}

func (d Detector) Detect(panePID int, paneID string) (*snapshot.Agent, string) {
	foreground, ok := d.foreground(panePID)
	if !ok {
		return nil, ""
	}
	binary, userArgs := splitCommand(foreground.Args)
	if binary == "codex" {
		if a, ok := d.detectCodex(foreground, userArgs); ok {
			return a, ""
		}
	}
	entry, ok := d.match(panePID, paneID)
	if !ok {
		return nil, quoteCommand(foreground.Args)
	}
	return &snapshot.Agent{
		Binary:    binary,
		Args:      stripSessionArgs(userArgs),
		SessionID: entry.SessionID,
		ConfigDir: entry.ConfigDir,
		Cwd:       entry.Cwd,
	}, ""
}

func (d Detector) foreground(panePID int) (Proc, bool) {
	var best Proc
	for _, p := range d.Procs {
		if p.PPID == panePID && p.PID > best.PID {
			best = p
		}
	}
	return best, best.PID != 0
}

func (d Detector) match(panePID int, paneID string) (Entry, bool) {
	var found Entry
	ok := false
	for _, e := range d.Registry {
		if !d.descendant(e.PID, panePID) {
			continue
		}
		if paneID != "" && strings.HasSuffix(e.Tmux, "."+paneID) {
			return e, true
		}
		if !ok {
			found, ok = e, true
		}
	}
	return found, ok
}

func (d Detector) descendant(pid, ancestor int) bool {
	for steps := 0; steps < 64; steps++ {
		p, ok := d.Procs[pid]
		if !ok || p.PPID == pid {
			return false
		}
		if p.PPID == ancestor {
			return true
		}
		pid = p.PPID
	}
	return false
}

func splitCommand(args []string) (string, []string) {
	if len(args) == 0 {
		return "", nil
	}
	if filepath.Base(args[0]) == "node" {
		for i, arg := range args[1:] {
			if !strings.HasPrefix(arg, "-") {
				script := filepath.Base(arg)
				return strings.TrimSuffix(script, filepath.Ext(script)), args[i+2:]
			}
		}
	}
	return filepath.Base(args[0]), args[1:]
}

func stripSessionArgs(args []string) []string {
	var kept []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-r" || arg == "--resume":
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
		case arg == "--session-id":
			if i+1 < len(args) {
				i++
			}
		case strings.HasPrefix(arg, "--resume="), strings.HasPrefix(arg, "--session-id="),
			arg == "-c", arg == "--continue", arg == "--fork-session":
		default:
			kept = append(kept, arg)
		}
	}
	return kept
}

func ResumeCommand(a *snapshot.Agent) string {
	words, env := []string{a.Binary, "--resume", a.SessionID}, "CLAUDE_CONFIG_DIR"
	if a.Binary == "codex" {
		words, env = []string{a.Binary, "resume", a.SessionID}, "CODEX_HOME"
	}
	cmd := quoteCommand(append(words, a.Args...))
	if a.ConfigDir != "" && filepath.Clean(a.ConfigDir) != defaultConfigDir(a.Binary) {
		cmd = env + "=" + quoteWord(a.ConfigDir) + " " + cmd
	}
	return cmd
}

func defaultConfigDir(binary string) string {
	home, _ := os.UserHomeDir()
	switch binary {
	case "tclaude":
		return filepath.Join(home, ".tclaude")
	case "codex":
		return filepath.Join(home, ".codex")
	}
	return filepath.Join(home, ".claude")
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

func quoteCommand(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = quoteWord(w)
	}
	return strings.Join(quoted, " ")
}

func quoteWord(w string) string {
	if plainWord.MatchString(w) {
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}
