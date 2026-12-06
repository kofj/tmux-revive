package tmux

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"github.com/kofj/tmux-revive/internal/snapshot"
)

type Client struct {
	Socket string
	run    func(args ...string) (string, error)
}

type PaneInfo struct {
	Session      string
	WindowIndex  int
	WindowName   string
	WindowLayout string
	WindowActive bool
	PaneIndex    int
	PaneID       string
	PanePID      int
	Cwd          string
	PaneActive   bool
}

const paneFormat = "#{session_name}\t#{window_index}\t#{window_name}\t#{window_layout}\t#{window_active}\t#{pane_index}\t#{pane_id}\t#{pane_pid}\t#{pane_current_path}\t#{pane_active}"

const createdFormat = "#{session_id}\t#{window_id}\t#{pane_id}"

// ErrNoServer indicates that no tmux server is listening on the selected socket.
var ErrNoServer = errors.New("tmux server is not running")

func (c Client) args(args []string) []string {
	if c.Socket == "" {
		return args
	}
	return append([]string{"-S", c.Socket}, args...)
}

func (c Client) exec(args ...string) (string, error) {
	if c.run != nil {
		return c.run(args...)
	}
	cmd := exec.Command("tmux", append([]string{"-u"}, c.args(args)...)...)
	if args[0] == "list-panes" {
		// Keep socket error messages stable without changing the environment of restored panes.
		cmd.Env = append(os.Environ(), "LC_ALL=C")
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		if args[0] == "list-panes" && (strings.HasPrefix(message, "no server running on ") ||
			(strings.HasPrefix(message, "error connecting to ") &&
				(strings.HasSuffix(message, " (No such file or directory)") || strings.HasSuffix(message, " (Connection refused)")))) {
			return "", fmt.Errorf("%w: %s", ErrNoServer, message)
		}
		return "", fmt.Errorf("tmux %s: %w: %s", strings.Join(args, " "), err, message)
	}
	return strings.TrimRight(string(out), "\n"), nil
}

func (c Client) Running() bool {
	_, err := c.exec("list-sessions")
	return err == nil
}

func (c Client) Panes() ([]PaneInfo, error) {
	out, err := c.exec("list-panes", "-a", "-F", paneFormat)
	if err != nil {
		return nil, err
	}
	return parsePanes(out)
}

func parsePanes(out string) ([]PaneInfo, error) {
	var panes []PaneInfo
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 10 {
			return nil, fmt.Errorf("unexpected list-panes line: %q", line)
		}
		windowIndex, err1 := strconv.Atoi(f[1])
		paneIndex, err2 := strconv.Atoi(f[5])
		pid, err3 := strconv.Atoi(f[7])
		if err1 != nil || err2 != nil || err3 != nil {
			return nil, fmt.Errorf("unexpected list-panes line: %q", line)
		}
		panes = append(panes, PaneInfo{
			Session:      f[0],
			WindowIndex:  windowIndex,
			WindowName:   f[2],
			WindowLayout: f[3],
			WindowActive: f[4] == "1",
			PaneIndex:    paneIndex,
			PaneID:       f[6],
			PanePID:      pid,
			Cwd:          f[8],
			PaneActive:   f[9] == "1",
		})
	}
	sort.SliceStable(panes, func(i, j int) bool {
		a, b := panes[i], panes[j]
		if a.Session != b.Session {
			return a.Session < b.Session
		}
		if a.WindowIndex != b.WindowIndex {
			return a.WindowIndex < b.WindowIndex
		}
		return a.PaneIndex < b.PaneIndex
	})
	return panes, nil
}

func Build(panes []PaneInfo, detect func(PaneInfo) (*snapshot.Agent, string)) []snapshot.Session {
	var sessions []snapshot.Session
	sessionPos := map[string]int{}
	windowPos := map[string]map[int]int{}
	for _, p := range panes {
		si, ok := sessionPos[p.Session]
		if !ok {
			si = len(sessions)
			sessionPos[p.Session] = si
			windowPos[p.Session] = map[int]int{}
			sessions = append(sessions, snapshot.Session{Name: p.Session})
		}
		s := &sessions[si]
		wi, ok := windowPos[p.Session][p.WindowIndex]
		if !ok {
			wi = len(s.Windows)
			windowPos[p.Session][p.WindowIndex] = wi
			s.Windows = append(s.Windows, snapshot.Window{
				Index:  p.WindowIndex,
				Name:   p.WindowName,
				Layout: p.WindowLayout,
				Active: p.WindowActive,
			})
		}
		pane := snapshot.Pane{Index: p.PaneIndex, Cwd: p.Cwd, Active: p.PaneActive}
		if detect != nil {
			pane.Agent, pane.Command = detect(p)
			if pane.Agent != nil && pane.Agent.Cwd != "" {
				pane.Cwd = pane.Agent.Cwd
			}
		}
		s.Windows[wi].Panes = append(s.Windows[wi].Panes, pane)
	}
	return sessions
}

type restorer struct {
	Client
	dryRun bool
	log    io.Writer
	nextID int
}

func (r *restorer) do(args ...string) (string, error) {
	if !r.dryRun {
		return r.exec(args...)
	}
	fmt.Fprintln(r.log, formatCommand(r.args(args)))
	return "", nil
}

func (r *restorer) create(args ...string) (sessionID, windowID, paneID string, err error) {
	out, err := r.do(append(args, "-P", "-F", createdFormat)...)
	if err != nil {
		return "", "", "", err
	}
	if r.dryRun {
		r.nextID++
		out = fmt.Sprintf("$%d\t@%d\t%%%d", r.nextID, r.nextID, r.nextID)
	}
	f := strings.Split(strings.TrimSpace(out), "\t")
	if len(f) != 3 {
		return "", "", "", fmt.Errorf("unexpected tmux output: %q", out)
	}
	return f[0], f[1], f[2], nil
}

func (c Client) Restore(s *snapshot.Snapshot, command func(snapshot.Pane) string, dryRun bool, log io.Writer) error {
	r := &restorer{Client: c, dryRun: dryRun, log: log}
	for _, session := range s.Sessions {
		if len(session.Windows) == 0 || len(session.Windows[0].Panes) == 0 {
			continue
		}
		if _, err := c.exec("has-session", "-t", "="+session.Name); err == nil {
			fmt.Fprintf(log, "session %q already exists, skipped\n", session.Name)
			continue
		}
		if err := r.restoreSession(session, command); err != nil {
			return fmt.Errorf("restore session %q: %w", session.Name, err)
		}
	}
	return nil
}

func (r *restorer) restoreSession(session snapshot.Session, command func(snapshot.Pane) string) error {
	var sessionID, activeWindow string
	for _, w := range session.Windows {
		if len(w.Panes) == 0 {
			continue
		}
		var windowID, paneID string
		var err error
		if sessionID == "" {
			sessionID, windowID, paneID, err = r.create("new-session", "-d", "-s", session.Name, "-n", w.Name, "-c", w.Panes[0].Cwd)
		} else {
			_, windowID, paneID, err = r.create("new-window", "-t", sessionID+":", "-n", w.Name, "-c", w.Panes[0].Cwd)
		}
		if err != nil {
			return err
		}
		paneIDs := []string{paneID}
		for _, p := range w.Panes[1:] {
			_, _, paneID, err := r.create("split-window", "-t", windowID, "-c", p.Cwd)
			if err != nil {
				return err
			}
			paneIDs = append(paneIDs, paneID)
			if _, err := r.do("select-layout", "-t", windowID, "tiled"); err != nil {
				return err
			}
		}
		if w.Layout != "" {
			if _, err := r.do("select-layout", "-t", windowID, w.Layout); err != nil {
				fmt.Fprintf(r.log, "window %s:%d: %v\n", session.Name, w.Index, err)
			}
		}
		activePane := paneIDs[0]
		for i, p := range w.Panes {
			if p.Active {
				activePane = paneIDs[i]
			}
			if cmd := command(p); cmd != "" {
				if _, err := r.do("send-keys", "-t", paneIDs[i], "-l", cmd); err != nil {
					return err
				}
				if _, err := r.do("send-keys", "-t", paneIDs[i], "Enter"); err != nil {
					return err
				}
			}
		}
		if _, err := r.do("select-pane", "-t", activePane); err != nil {
			return err
		}
		if w.Active || activeWindow == "" {
			activeWindow = windowID
		}
	}
	_, err := r.do("select-window", "-t", activeWindow)
	return err
}

func formatCommand(args []string) string {
	parts := []string{"tmux"}
	for _, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\n'\"\\$#{}*?;&|<>()") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		parts = append(parts, a)
	}
	return strings.Join(parts, " ")
}

func (c Client) KillServer() error {
	_, err := c.exec("kill-server")
	return err
}
