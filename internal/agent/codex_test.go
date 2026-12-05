package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kofj/tmux-revive/internal/snapshot"
)

func writeRollout(t *testing.T, home, id, cwd, source string, created, modified time.Time) string {
	t.Helper()
	dir := filepath.Join(home, "sessions", created.Format("2006/01/02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-"+created.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
	line := fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"timestamp":%q,"cwd":%q,"source":%s,"base_instructions":{"text":"x"}}}`+"\n"+`{"type":"event_msg","payload":{}}`+"\n",
		created.UTC().Format(time.RFC3339Nano), id, created.UTC().Format(time.RFC3339Nano), cwd, source)
	if err := os.WriteFile(path, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseCodexArgs(t *testing.T) {
	cases := []struct {
		in   []string
		want codexInvocation
		ok   bool
	}{
		{nil, codexInvocation{}, true},
		{[]string{"--yolo"}, codexInvocation{args: []string{"--yolo"}}, true},
		{[]string{"--yolo", "fix the bug"}, codexInvocation{args: []string{"--yolo"}}, true},
		{[]string{"-m", "gpt-5", "-c", "x=1", "resume", "abc", "go on"}, codexInvocation{subcommand: "resume", session: "abc", args: []string{"-m", "gpt-5", "-c", "x=1"}}, true},
		{[]string{"resume", "--last", "--all", "-s", "workspace-write"}, codexInvocation{subcommand: "resume", args: []string{"-s", "workspace-write"}}, true},
		{[]string{"resume", "abc", "--yolo", "-i", "a.png", "b.png", "--search"}, codexInvocation{subcommand: "resume", session: "abc", args: []string{"--yolo", "--search"}}, true},
		{[]string{"fork", "abc", "--worktree", "--image=a.png"}, codexInvocation{subcommand: "fork", session: "abc"}, true},
		{[]string{"-C", "sub", "--cd=/abs", "--", "-prompt"}, codexInvocation{cd: "/abs", args: []string{"-C", "sub", "--cd=/abs"}}, true},
		{[]string{"exec", "do it"}, codexInvocation{}, false},
		{[]string{"--yolo", "mcp", "list"}, codexInvocation{args: []string{"--yolo"}}, false},
		{[]string{"--help"}, codexInvocation{}, false},
	}
	for _, c := range cases {
		got, ok := parseCodexArgs(c.in)
		if ok != c.ok || (ok && !reflect.DeepEqual(got, c.want)) {
			t.Errorf("parseCodexArgs(%q) = %+v %v, want %+v %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestCodexRollout(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	want := writeRollout(t, home, "01a24642-2d2f", "/w", `"cli"`, now, now)
	writeRollout(t, home, "01a24642-2d2f-x", "/w", `"cli"`, now.Add(-48*time.Hour), now)

	cases := []struct {
		home, id, want string
		missing        bool
	}{
		{home, "01a24642-2d2f", want, false},
		{home, "nope", "", true},
		{filepath.Join(home, "absent"), "01a24642-2d2f", "", true},
	}
	for _, c := range cases {
		got, err := CodexRollout(c.home, c.id)
		if got != c.want || (err != nil) != c.missing || (c.missing && !errors.Is(err, fs.ErrNotExist)) {
			t.Errorf("CodexRollout(%s, %s) = %q, %v", c.home, c.id, got, err)
		}
	}
}

func TestCodexHome(t *testing.T) {
	t.Setenv("CODEX_HOME", "/x/codex/")
	if got := CodexHome(); got != "/x/codex" {
		t.Errorf("CodexHome() = %q", got)
	}
	t.Setenv("CODEX_HOME", "")
	home, _ := os.UserHomeDir()
	if got := CodexHome(); got != filepath.Join(home, ".codex") {
		t.Errorf("CodexHome() = %q", got)
	}
}

func TestDetectCodex(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	start := time.Date(2026, 12, 5, 20, 51, 10, 0, time.Local)
	later := start.Add(3 * time.Hour)
	writeRollout(t, home, "fresh", "/w", `"cli"`, start.Add(time.Second), later)
	writeRollout(t, home, "newer-other", "/w", `"vscode"`, start.Add(time.Hour), later.Add(time.Minute))
	writeRollout(t, home, "subagent", "/w", `{"subagent":{}}`, start.Add(2*time.Second), later)
	writeRollout(t, home, "elsewhere", "/other", `"cli"`, start.Add(time.Second), later)
	writeRollout(t, home, "old-active", "/old", `"cli"`, start.Add(-72*time.Hour), later)
	writeRollout(t, home, "old-idle", "/old", `"cli"`, start.Add(-24*time.Hour), start.Add(-time.Hour))
	writeRollout(t, home, "cd-target", "/w/sub", `"cli"`, start.Add(time.Second), later)

	procs := map[int]Proc{
		10: {PID: 10, PPID: 1, Args: []string{"-zsh"}},
		11: {PID: 11, PPID: 10, Args: []string{"codex", "--yolo"}},
		20: {PID: 20, PPID: 1, Args: []string{"-zsh"}},
		21: {PID: 21, PPID: 20, Args: []string{"node", "/n/lib/@openai/codex/bin/codex.js", "-m", "o3", "resume", "--last"}},
		22: {PID: 22, PPID: 21, Args: []string{"/n/vendor/codex", "-m", "o3", "resume", "--last"}},
		30: {PID: 30, PPID: 1, Args: []string{"-zsh"}},
		31: {PID: 31, PPID: 30, Args: []string{"codex", "resume", "given-id", "--yolo"}},
		40: {PID: 40, PPID: 1, Args: []string{"-zsh"}},
		41: {PID: 41, PPID: 40, Args: []string{"codex", "--yolo"}},
		50: {PID: 50, PPID: 1, Args: []string{"-zsh"}},
		51: {PID: 51, PPID: 50, Args: []string{"codex", "exec", "hi"}},
		60: {PID: 60, PPID: 1, Args: []string{"-zsh"}},
		61: {PID: 61, PPID: 60, Args: []string{"/bin/codex", "-C", "sub"}},
		70: {PID: 70, PPID: 1, Args: []string{"-zsh"}},
		71: {PID: 71, PPID: 70, Args: []string{"codex", "resume", "elsewhere"}},
	}
	infos := map[int]ProcInfo{
		11: {Cwd: "/w", Start: start},
		21: {Cwd: "/old", Start: start},
		31: {Cwd: "/w", Start: start},
		41: {Cwd: "/empty", Start: start},
		51: {Cwd: "/w", Start: start},
		61: {Cwd: "/w", Start: start},
		71: {Cwd: "/w", Start: start},
	}
	d := Detector{Procs: procs, Inspect: func(pid int) (ProcInfo, bool) {
		info, ok := infos[pid]
		return info, ok
	}}
	cases := []struct {
		panePID int
		agent   *snapshot.Agent
		command string
	}{
		{10, &snapshot.Agent{Binary: "codex", Args: []string{"--yolo"}, SessionID: "fresh", ConfigDir: home, Cwd: "/w"}, ""},
		{20, &snapshot.Agent{Binary: "codex", Args: []string{"-m", "o3"}, SessionID: "old-active", ConfigDir: home, Cwd: "/old"}, ""},
		{30, &snapshot.Agent{Binary: "codex", Args: []string{"--yolo"}, SessionID: "given-id", ConfigDir: home}, ""},
		{40, nil, "codex --yolo"},
		{70, &snapshot.Agent{Binary: "codex", SessionID: "elsewhere", ConfigDir: home, Cwd: "/other"}, ""},
		{50, nil, "codex exec hi"},
		{60, &snapshot.Agent{Binary: "codex", Args: []string{"-C", "sub"}, SessionID: "cd-target", ConfigDir: home, Cwd: "/w/sub"}, ""},
	}
	for _, c := range cases {
		agent, command := d.Detect(c.panePID, "")
		if !reflect.DeepEqual(agent, c.agent) || command != c.command {
			t.Errorf("Detect(%d) = %+v %q, want %+v %q", c.panePID, agent, command, c.agent, c.command)
		}
	}
}

func TestCodexResumeCommand(t *testing.T) {
	home, _ := os.UserHomeDir()
	cases := []struct {
		agent snapshot.Agent
		want  string
	}{
		{snapshot.Agent{Binary: "codex", SessionID: "01a2", Args: []string{"--yolo"}, ConfigDir: filepath.Join(home, ".codex")}, "codex resume 01a2 --yolo"},
		{snapshot.Agent{Binary: "codex", SessionID: "01a2", Args: []string{"-c", `model="o3"`}}, `codex resume 01a2 -c 'model="o3"'`},
		{snapshot.Agent{Binary: "codex", SessionID: "01a2", ConfigDir: "/my codex"}, "CODEX_HOME='/my codex' codex resume 01a2"},
	}
	for _, c := range cases {
		if got := ResumeCommand(&c.agent); got != c.want {
			t.Errorf("ResumeCommand(%+v) = %q, want %q", c.agent, got, c.want)
		}
	}
}
