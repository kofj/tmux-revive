package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/kofj/tmux-revive/internal/agent"
	"github.com/kofj/tmux-revive/internal/snapshot"
	"github.com/kofj/tmux-revive/internal/tmux"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func currentTmuxSocket() string {
	socket, _, _ := strings.Cut(os.Getenv("TMUX"), ",")
	return socket
}

func socketOrSnapshot(socket, file string) string {
	if socket != "" {
		return socket
	}
	if snap, err := snapshot.Load(file); err == nil {
		return snap.Socket
	}
	return ""
}

type tmuxState struct {
	socket   string
	panes    []tmux.PaneInfo
	detector agent.Detector
}

func loadState(client tmux.Client) (*tmuxState, error) {
	panes, err := client.Panes()
	if err != nil {
		return nil, err
	}
	if len(panes) == 0 {
		return &tmuxState{socket: client.Socket}, nil
	}
	registry, err := agent.LoadRegistry(agent.ConfigDirs())
	if err != nil {
		return nil, err
	}
	procs, err := agent.ProcessTable()
	if err != nil {
		return nil, err
	}
	return &tmuxState{socket: client.Socket, panes: panes, detector: agent.Detector{Procs: procs, Registry: registry}}, nil
}

func (st *tmuxState) snapshot() *snapshot.Snapshot {
	return &snapshot.Snapshot{
		SavedAt: time.Now(),
		Socket:  st.socket,
		Sessions: tmux.Build(st.panes, func(p tmux.PaneInfo) (*snapshot.Agent, string) {
			return st.detector.Detect(p.PanePID, p.PaneID)
		}),
	}
}

func save(socket, file string, quiet bool, errOut io.Writer) error {
	client := tmux.Client{Socket: socketOrSnapshot(socket, file)}
	st, err := loadState(client)
	if errors.Is(err, tmux.ErrNoServer) {
		if !quiet {
			fmt.Fprintln(errOut, "tmux not running, snapshot kept")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if len(st.panes) == 0 {
		if !quiet {
			fmt.Fprintln(errOut, "no panes, snapshot kept")
		}
		return nil
	}
	return st.snapshot().Save(file)
}

func paneCommand(p snapshot.Pane) string {
	if p.Agent != nil {
		return agent.ResumeCommand(p.Agent)
	}
	return p.Command
}

func restore(socket, file string, dryRun bool, out io.Writer) error {
	snap, err := snapshot.Load(file)
	if err != nil {
		return err
	}
	if socket == "" {
		socket = snap.Socket
	}
	return tmux.Client{Socket: socket}.Restore(snap, paneCommand, dryRun, out)
}

func show(file string, out io.Writer) error {
	snap, err := snapshot.Load(file)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "saved at: %s\nsocket:   %s\n", snap.SavedAt.Local().Format(time.DateTime), snap.Socket)
	for _, s := range snap.Sessions {
		fmt.Fprintf(out, "\n%s\n", s.Name)
		for _, w := range s.Windows {
			fmt.Fprintf(out, "  %d:%s\n", w.Index, w.Name)
			for _, p := range w.Panes {
				fmt.Fprintf(out, "    %d %s", p.Index, p.Cwd)
				if cmd := paneCommand(p); cmd != "" {
					fmt.Fprintf(out, "  $ %s", cmd)
				}
				fmt.Fprintln(out)
			}
		}
	}
	return nil
}

func (st *tmuxState) reportAgents(w io.Writer) (busy, unknown int) {
	home, _ := os.UserHomeDir()
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "SESSION\tPANE\tTOOL\tSESSION_ID\tSTATE\tBASIS\tCWD")
	total := 0
	for _, p := range st.panes {
		a, _ := st.detector.Detect(p.PanePID, p.PaneID)
		if a == nil {
			continue
		}
		activity := st.detector.Activity(p.PanePID, p.PaneID, a)
		total++
		switch activity.State {
		case agent.Busy:
			busy++
		case agent.Unknown:
			unknown++
		}
		cwd := p.Cwd
		if home != "" && (cwd == home || strings.HasPrefix(cwd, home+"/")) {
			cwd = "~" + cwd[len(home):]
		}
		fmt.Fprintf(table, "%s\t%s:%d.%d\t%s\t%.8s\t%s\t%s\t%s\n",
			p.Session, p.Session, p.WindowIndex, p.PaneIndex, a.Binary, a.SessionID, activity.State, activity.Basis, cwd)
	}
	if total == 0 {
		fmt.Fprintln(w, "no tclaude/claude/codex sessions in tmux")
	} else {
		table.Flush()
		fmt.Fprintln(w)
	}
	return busy, unknown
}

func status(socket, file string, out io.Writer) error {
	socket = socketOrSnapshot(socket, file)

	client := tmux.Client{Socket: socket}
	if !client.Running() {
		fmt.Fprintln(out, "tmux not running")
		return nil
	}
	st, err := loadState(client)
	if err != nil {
		return err
	}
	busy, unknown := st.reportAgents(out)
	if busy > 0 {
		fmt.Fprintf(out, "%d session(s) still running, finish them before restarting\n", busy)
		return errBusy
	}
	if unknown > 0 {
		fmt.Fprintf(out, "%d session(s) in unknown state, check them manually\n", unknown)
	}
	fmt.Fprint(out, "no running sessions, safe to restart")
	if snap, err := snapshot.Load(file); err == nil {
		fmt.Fprintf(out, " (last snapshot %s)\n", snap.SavedAt.Local().Format(time.DateTime))
	} else {
		fmt.Fprintln(out, " (no snapshot found, run tmux-revive save first)")
	}
	return nil
}

func shutdown(socket, file string, force, yes bool, timeout time.Duration, in io.Reader, out io.Writer) error {
	socket = socketOrSnapshot(socket, file)

	client := tmux.Client{Socket: socket}
	if !client.Running() {
		fmt.Fprintln(out, "tmux not running")
		return nil
	}
	st, err := loadState(client)
	if err != nil {
		return err
	}
	if busy, _ := st.reportAgents(out); busy > 0 && !force {
		fmt.Fprintf(out, "%d session(s) still running, finish them first or use --force\n", busy)
		return errBusy
	}

	snap := st.snapshot()
	if err := snap.Save(file); err != nil {
		return fmt.Errorf("save snapshot: %w", err)
	}
	fmt.Fprintf(out, "saved %d session(s) to %s\n", len(snap.Sessions), file)

	if !yes {
		fmt.Fprintln(out, "sessions to close:")
		for _, s := range snap.Sessions {
			fmt.Fprintln(out, "  "+s.Name)
		}
		fmt.Fprint(out, "shut down tmux? [y/N] ")
		if !confirmed(in) {
			fmt.Fprintln(out, "cancelled")
			return nil
		}
	}

	panes, err := client.Panes()
	if err != nil {
		return err
	}
	procs, err := agent.ProcessTable()
	if err != nil {
		return err
	}
	pids := foregroundPIDs(panes, procs)
	for _, pid := range pids {
		syscall.Kill(pid, syscall.SIGTERM)
	}
	for _, pid := range waitExit(pids, timeout) {
		fmt.Fprintf(out, "warning: process %d (%s) still running after %s\n", pid, strings.Join(procs[pid].Args, " "), timeout)
	}
	if err := client.KillServer(); err != nil {
		return err
	}
	fmt.Fprintln(out, "tmux shut down, run `tmux-revive restore` to bring sessions back")
	return nil
}

func confirmed(r io.Reader) bool {
	line, _ := bufio.NewReader(r).ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

func foregroundPIDs(panes []tmux.PaneInfo, procs map[int]agent.Proc) []int {
	shells := map[int]bool{}
	for _, p := range panes {
		shells[p.PanePID] = true
	}
	var pids []int
	for _, p := range procs {
		if shells[p.PPID] {
			pids = append(pids, p.PID)
		}
	}
	sort.Ints(pids)
	return pids
}

func waitExit(pids []int, timeout time.Duration) []int {
	deadline := time.Now().Add(timeout)
	for {
		var alive []int
		for _, pid := range pids {
			if syscall.Kill(pid, 0) == nil {
				alive = append(alive, pid)
			}
		}
		if len(alive) == 0 || time.Now().After(deadline) {
			return alive
		}
		pids = alive
		time.Sleep(100 * time.Millisecond)
	}
}
