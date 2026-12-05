package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kofj/tmux-revive/internal/snapshot"
)

func TestStripSessionArgs(t *testing.T) {
	cases := []struct {
		in, want []string
	}{
		{nil, nil},
		{[]string{"--resume"}, nil},
		{[]string{"--resume", "abc"}, nil},
		{[]string{"-r", "abc", "--model", "opus"}, []string{"--model", "opus"}},
		{[]string{"--resume", "--model", "opus"}, []string{"--model", "opus"}},
		{[]string{"--resume=abc", "-c", "--continue", "--fork-session"}, nil},
		{[]string{"--session-id", "x", "--session-id=y", "--yolo"}, []string{"--yolo"}},
	}
	for _, c := range cases {
		if got := stripSessionArgs(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("stripSessionArgs(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSplitCommand(t *testing.T) {
	cases := []struct {
		in       []string
		binary   string
		userArgs []string
	}{
		{[]string{"node", "/opt/lib/@tencent/tclaude/bin/tclaude.js", "--resume", "id"}, "tclaude", []string{"--resume", "id"}},
		{[]string{"/usr/local/bin/node", "--no-warnings", "/x/tclaude.js"}, "tclaude", []string{}},
		{[]string{"/Users/u/.local/bin/claude", "--model", "opus"}, "claude", []string{"--model", "opus"}},
		{[]string{"node", "/n/bin/tclaude", "--dangerously-skip-permissions"}, "tclaude", []string{"--dangerously-skip-permissions"}},
		{[]string{"codex", "--yolo"}, "codex", []string{"--yolo"}},
	}
	for _, c := range cases {
		binary, userArgs := splitCommand(c.in)
		if binary != c.binary || fmt.Sprint(userArgs) != fmt.Sprint(c.userArgs) {
			t.Errorf("splitCommand(%q) = %q %q", c.in, binary, userArgs)
		}
	}
}

func TestDetect(t *testing.T) {
	procs := map[int]Proc{
		100: {PID: 100, PPID: 1, Args: []string{"-zsh"}},
		101: {PID: 101, PPID: 100, Args: []string{"node", "/lib/tclaude/bin/tclaude.js", "--resume", "old", "--model", "opus"}},
		102: {PID: 102, PPID: 101, Args: []string{"/lib/tclaude-darwin-arm64/tclaude"}},
		103: {PID: 103, PPID: 102, Args: []string{"/r/claude", "--dangerously-skip-permissions"}},
		200: {PID: 200, PPID: 1, Args: []string{"-zsh"}},
		201: {PID: 201, PPID: 200, Args: []string{"codex", "--yolo", "it's"}},
		300: {PID: 300, PPID: 1, Args: []string{"-zsh"}},
		400: {PID: 400, PPID: 1, Args: []string{"-zsh"}},
		401: {PID: 401, PPID: 400, Args: []string{"claude"}},
		402: {PID: 402, PPID: 401, Args: []string{"claude", "sub"}},
	}
	registry := []Entry{
		{PID: 103, SessionID: "s103", Cwd: "/proj", Tmux: "d1:@6.%6", ConfigDir: "/home/.tclaude"},
		{PID: 401, SessionID: "s401", Tmux: "", ConfigDir: "/home/.claude"},
		{PID: 402, SessionID: "s402", Tmux: "x:@1.%9", ConfigDir: "/home/.claude"},
	}
	d := Detector{Procs: procs, Registry: registry, Inspect: func(int) (ProcInfo, bool) { return ProcInfo{}, false }}
	cases := []struct {
		panePID int
		paneID  string
		agent   *snapshot.Agent
		command string
	}{
		{100, "%6", &snapshot.Agent{Binary: "tclaude", Args: []string{"--model", "opus"}, SessionID: "s103", ConfigDir: "/home/.tclaude", Cwd: "/proj"}, ""},
		{200, "%7", nil, `codex --yolo 'it'\''s'`},
		{300, "%8", nil, ""},
		{400, "%9", &snapshot.Agent{Binary: "claude", SessionID: "s402", ConfigDir: "/home/.claude"}, ""},
		{400, "%10", &snapshot.Agent{Binary: "claude", SessionID: "s401", ConfigDir: "/home/.claude"}, ""},
	}
	for _, c := range cases {
		agent, command := d.Detect(c.panePID, c.paneID)
		if !reflect.DeepEqual(agent, c.agent) || command != c.command {
			t.Errorf("Detect(%d,%s) = %+v %q, want %+v %q", c.panePID, c.paneID, agent, command, c.agent, c.command)
		}
	}
}

func TestLoadRegistry(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o755); err != nil {
		t.Fatal(err)
	}
	live := os.Getpid()
	files := map[string]string{
		fmt.Sprintf("%d.json", live):    fmt.Sprintf(`{"pid":%d,"sessionId":"live","cwd":"/w","tmux":"d1:@6.%%6","status":"idle"}`, live),
		"99999999.json":                 `{"pid":99999999,"sessionId":"dead","cwd":"/w"}`,
		fmt.Sprintf("%d.abc.key", live): "secret",
		"broken.json":                   `{`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(sessions, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := LoadRegistry([]string{dir, filepath.Join(dir, "missing")})
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{PID: live, SessionID: "live", Cwd: "/w", Tmux: "d1:@6.%6", ConfigDir: dir}}
	if !reflect.DeepEqual(entries, want) {
		t.Errorf("LoadRegistry = %+v, want %+v", entries, want)
	}
}

func TestResumeCommand(t *testing.T) {
	home, _ := os.UserHomeDir()
	cases := []struct {
		agent snapshot.Agent
		want  string
	}{
		{snapshot.Agent{Binary: "tclaude", SessionID: "abc-1", ConfigDir: filepath.Join(home, ".tclaude")}, "tclaude --resume abc-1"},
		{snapshot.Agent{Binary: "claude", SessionID: "abc", Args: []string{"--model", "opus"}, ConfigDir: filepath.Join(home, ".claude")}, "claude --resume abc --model opus"},
		{snapshot.Agent{Binary: "claude", SessionID: "abc", ConfigDir: filepath.Join(home, ".tclaude")}, "CLAUDE_CONFIG_DIR=" + filepath.Join(home, ".tclaude") + " claude --resume abc"},
		{snapshot.Agent{Binary: "tclaude", SessionID: "abc", Args: []string{"--append-system-prompt", "be brief; don't $x"}, ConfigDir: "/my dir"}, `CLAUDE_CONFIG_DIR='/my dir' tclaude --resume abc --append-system-prompt 'be brief; don'\''t $x'`},
	}
	for _, c := range cases {
		if got := ResumeCommand(&c.agent); got != c.want {
			t.Errorf("ResumeCommand(%+v) = %q, want %q", c.agent, got, c.want)
		}
	}
}
