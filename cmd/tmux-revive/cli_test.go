package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kofj/tmux-revive/internal/snapshot"
)

func TestRestoreCLIOptions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir()) // Dry-run can exercise the CLI without a tmux server.
	snap := &snapshot.Snapshot{
		Socket: "snapshot.sock",
		Sessions: []snapshot.Session{{
			Name: "saved",
			Windows: []snapshot.Window{{
				Name:  "window",
				Panes: []snapshot.Pane{{Cwd: "/"}},
			}},
		}},
	}
	if err := snap.Save("-socket"); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, env, current, wantSocket string
		args                           []string
	}{
		{"legacy and literal flag as path", "env.sock", "current.sock,1,0", "flag.sock",
			[]string{"restore", "-file", "-socket", "-dry-run", "-socket=flag.sock"}},
		{"alias and short flags", "env.sock", "current.sock,1,0", "flag.sock",
			[]string{"r", "-nf", "-socket", "-s", "flag.sock"}},
		{"environment beats current socket", "env.sock", "current.sock,1,0", "env.sock",
			[]string{"restore", "--file=-socket", "--dry-run"}},
		{"current socket beats snapshot", "", "current.sock,1,0", "current.sock",
			[]string{"restore", "--file=-socket", "--dry-run"}},
		{"explicit empty socket uses snapshot", "env.sock", "current.sock,1,0", "snapshot.sock",
			[]string{"restore", "--file=-socket", "--dry-run", "--socket="}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TMUX_REVIVE_SOCKET", tc.env)
			t.Setenv("TMUX", tc.current)

			var out, errOut bytes.Buffer
			if code := run(tc.args, nil, &out, &errOut); code != 0 {
				t.Fatalf("exit %d: %s", code, errOut.String())
			}
			if !strings.Contains(out.String(), "tmux -S "+tc.wantSocket+" new-session") {
				t.Fatalf("dry-run output did not use %s: %s", tc.wantSocket, out.String())
			}
		})
	}
}

func TestQuietSaveReportsTmuxErrors(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var out, errOut bytes.Buffer
	if code := run([]string{"s", "-q"}, nil, &out, &errOut); code != 1 ||
		!strings.Contains(errOut.String(), "executable file not found") {
		t.Fatalf("quiet save exit %d, stderr %q", code, errOut.String())
	}
}
