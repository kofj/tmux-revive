package tmux

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kofj/tmux-revive/internal/snapshot"
)

func TestParsePanes(t *testing.T) {
	out := strings.Join([]string{
		"my work\t1\teditor\tlayout-b\t0\t0\t%3\t300\t/tmp/b\t1",
		"my work\t0\tshell\tlayout-a\t1\t1\t%2\t200\t/tmp/a b\t1",
		"my work\t0\tshell\tlayout-a\t1\t0\t%1\t100\t/tmp/a\t0",
		"alpha\t0\tmain\tlayout-c\t1\t0\t%4\t400\t/\t1",
		"",
	}, "\n")
	panes, err := parsePanes(out)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range panes {
		ids = append(ids, p.PaneID)
	}
	if want := []string{"%4", "%1", "%2", "%3"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("order = %v, want %v", ids, want)
	}
	want := PaneInfo{Session: "my work", WindowIndex: 0, WindowName: "shell", WindowLayout: "layout-a", WindowActive: true, PaneIndex: 1, PaneID: "%2", PanePID: 200, Cwd: "/tmp/a b", PaneActive: true}
	if panes[2] != want {
		t.Fatalf("pane = %+v, want %+v", panes[2], want)
	}
	if _, err := parsePanes("bad line"); err == nil {
		t.Fatal("expected error")
	}
}

func TestBuild(t *testing.T) {
	panes := []PaneInfo{
		{Session: "a", WindowIndex: 0, WindowName: "w0", WindowLayout: "l0", WindowActive: true, PaneIndex: 0, PaneID: "%1", Cwd: "/1"},
		{Session: "a", WindowIndex: 0, WindowName: "w0", WindowLayout: "l0", WindowActive: true, PaneIndex: 1, PaneID: "%2", Cwd: "/2", PaneActive: true},
		{Session: "a", WindowIndex: 2, WindowName: "w2", WindowLayout: "l2", PaneIndex: 0, PaneID: "%3", Cwd: "/3", PaneActive: true},
		{Session: "b", WindowIndex: 1, WindowName: "x", WindowLayout: "lx", WindowActive: true, PaneIndex: 0, PaneID: "%4", Cwd: "/4", PaneActive: true},
	}
	agent := &snapshot.Agent{Binary: "claude", SessionID: "s1"}
	detect := func(p PaneInfo) (*snapshot.Agent, string) {
		switch p.PaneID {
		case "%2":
			return agent, ""
		case "%3":
			return nil, "vim main.go"
		}
		return nil, ""
	}
	got := Build(panes, detect)
	want := []snapshot.Session{
		{Name: "a", Windows: []snapshot.Window{
			{Index: 0, Name: "w0", Layout: "l0", Active: true, Panes: []snapshot.Pane{
				{Index: 0, Cwd: "/1"},
				{Index: 1, Cwd: "/2", Active: true, Agent: agent},
			}},
			{Index: 2, Name: "w2", Layout: "l2", Panes: []snapshot.Pane{
				{Index: 0, Cwd: "/3", Active: true, Command: "vim main.go"},
			}},
		}},
		{Name: "b", Windows: []snapshot.Window{
			{Index: 1, Name: "x", Layout: "lx", Active: true, Panes: []snapshot.Pane{
				{Index: 0, Cwd: "/4", Active: true},
			}},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Build =\n%+v\nwant\n%+v", got, want)
	}
}

func testSnapshot() *snapshot.Snapshot {
	return &snapshot.Snapshot{Sessions: []snapshot.Session{
		{Name: "existing", Windows: []snapshot.Window{{Name: "w", Panes: []snapshot.Pane{{Cwd: "/"}}}}},
		{Name: "dev", Windows: []snapshot.Window{
			{Index: 0, Name: "code", Layout: "L0", Panes: []snapshot.Pane{
				{Index: 0, Cwd: "/src", Command: "vim"},
				{Index: 1, Cwd: "/src/b", Active: true},
			}},
			{Index: 1, Name: "logs", Layout: "L1", Active: true, Panes: []snapshot.Pane{
				{Index: 0, Cwd: "/var/log", Active: true},
			}},
		}},
	}}
}

func TestRestoreDryRun(t *testing.T) {
	var calls []string
	c := Client{Socket: "/tmp/s", run: func(args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		if args[0] == "has-session" && args[2] == "=existing" {
			return "", nil
		}
		return "", errors.New("no session")
	}}
	var log bytes.Buffer
	command := func(p snapshot.Pane) string { return p.Command }
	if err := c.Restore(testSnapshot(), command, true, &log); err != nil {
		t.Fatal(err)
	}
	if want := []string{"has-session -t =existing", "has-session -t =dev"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("executed = %v, want %v", calls, want)
	}
	f := "'#{session_id}\t#{window_id}\t#{pane_id}'"
	want := []string{
		`session "existing" already exists, skipped`,
		"tmux -S /tmp/s new-session -d -s dev -n code -c /src -P -F " + f,
		"tmux -S /tmp/s split-window -t @1 -c /src/b -P -F " + f,
		"tmux -S /tmp/s select-layout -t @1 tiled",
		"tmux -S /tmp/s select-layout -t @1 L0",
		"tmux -S /tmp/s send-keys -t %1 -l vim",
		"tmux -S /tmp/s send-keys -t %1 Enter",
		"tmux -S /tmp/s select-pane -t %2",
		"tmux -S /tmp/s new-window -t '$1:' -n logs -c /var/log -P -F " + f,
		"tmux -S /tmp/s select-layout -t @3 L1",
		"tmux -S /tmp/s select-pane -t %3",
		"tmux -S /tmp/s select-window -t @3",
	}
	got := strings.Split(strings.TrimRight(log.String(), "\n"), "\n")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("log =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestRestoreIntegration(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not found")
	}
	dir, err := os.MkdirTemp("/tmp", "tmux-revive-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	c := Client{Socket: filepath.Join(dir, "sock")}
	t.Cleanup(func() { c.exec("kill-server") })
	if c.Running() {
		t.Fatal("isolated server unexpectedly running")
	}

	cwd, _ := filepath.EvalSymlinks(dir)
	s := &snapshot.Snapshot{Sessions: []snapshot.Session{{Name: "it test", Windows: []snapshot.Window{
		{Name: "one", Panes: []snapshot.Pane{{Cwd: cwd}, {Cwd: cwd, Active: true}}},
		{Name: "two", Active: true, Panes: []snapshot.Pane{{Cwd: cwd, Active: true, Command: "echo hi"}}},
	}}}}
	var log bytes.Buffer
	command := func(p snapshot.Pane) string { return p.Command }
	if err := c.Restore(s, command, false, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if !c.Running() {
		t.Fatal("server not running after restore")
	}
	panes, err := c.Panes()
	if err != nil {
		t.Fatal(err)
	}
	got := Build(panes, nil)
	if len(got) != 1 || got[0].Name != "it test" || len(got[0].Windows) != 2 {
		t.Fatalf("unexpected structure: %+v", got)
	}
	w0, w1 := got[0].Windows[0], got[0].Windows[1]
	if w0.Name != "one" || len(w0.Panes) != 2 || w0.Active || !w0.Panes[1].Active {
		t.Fatalf("window one = %+v", w0)
	}
	if w1.Name != "two" || len(w1.Panes) != 1 || !w1.Active {
		t.Fatalf("window two = %+v", w1)
	}
	if w0.Panes[0].Cwd != cwd {
		t.Fatalf("cwd = %q, want %q", w0.Panes[0].Cwd, cwd)
	}

	log.Reset()
	if err := c.Restore(s, command, false, &log); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "already exists") {
		t.Fatalf("expected skip, log: %s", log.String())
	}

	if err := c.KillServer(); err != nil {
		t.Fatal(err)
	}
	if c.Running() {
		t.Fatal("server still running after KillServer")
	}
}

func TestBuildPrefersAgentCwd(t *testing.T) {
	panes := []PaneInfo{{Session: "a", PaneID: "%1", Cwd: "/shell"}}
	sessions := Build(panes, func(PaneInfo) (*snapshot.Agent, string) {
		return &snapshot.Agent{Binary: "tclaude", SessionID: "x", Cwd: "/project"}, ""
	})
	if got := sessions[0].Windows[0].Panes[0].Cwd; got != "/project" {
		t.Fatalf("cwd = %q, want /project", got)
	}
}
