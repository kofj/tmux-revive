package main

import (
	"bytes"
	"encoding/xml"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/kofj/tmux-revive/internal/agent"
	"github.com/kofj/tmux-revive/internal/snapshot"
	"github.com/kofj/tmux-revive/internal/tmux"
)

const label = "com.kofj.tmux-revive"

const usage = `usage: tmux-revive <command> [flags]

commands:
  save       [-socket S] [-file F]
  restore    [-socket S] [-file F] [-dry-run]
  show       [-file F]
  status     [-socket S] [-file F]
  install    [-socket S] [-interval 60]
  uninstall
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	commands := map[string]func([]string) error{
		"save":      save,
		"restore":   restore,
		"show":      show,
		"status":    status,
		"install":   install,
		"uninstall": uninstall,
	}
	run, ok := commands[os.Args[1]]
	if !ok {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := run(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "tmux-revive:", err)
		os.Exit(1)
	}
}

func newFlags(name string) *flag.FlagSet {
	return flag.NewFlagSet(name, flag.ExitOnError)
}

func socketFlag(fs *flag.FlagSet) *string {
	return fs.String("socket", defaultSocket(), "tmux socket path (default: $TMUX_REVIVE_SOCKET, current $TMUX, then snapshot)")
}

func defaultSocket() string {
	if socket := os.Getenv("TMUX_REVIVE_SOCKET"); socket != "" {
		return socket
	}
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

func fileFlag(fs *flag.FlagSet) *string {
	return fs.String("file", snapshot.DefaultPath(), "snapshot file")
}

func save(args []string) error {
	fs := newFlags("save")
	socket, file := socketFlag(fs), fileFlag(fs)
	fs.Parse(args)
	*socket = socketOrSnapshot(*socket, *file)

	client := tmux.Client{Socket: *socket}
	if !client.Running() {
		fmt.Fprintln(os.Stderr, "tmux not running, snapshot kept")
		return nil
	}
	panes, err := client.Panes()
	if err != nil {
		return err
	}
	if len(panes) == 0 {
		fmt.Fprintln(os.Stderr, "no panes, snapshot kept")
		return nil
	}
	registry, err := agent.LoadRegistry(agent.ConfigDirs())
	if err != nil {
		return err
	}
	procs, err := agent.ProcessTable()
	if err != nil {
		return err
	}
	detector := agent.Detector{Procs: procs, Registry: registry}
	snap := snapshot.Snapshot{
		SavedAt: time.Now(),
		Socket:  *socket,
		Sessions: tmux.Build(panes, func(p tmux.PaneInfo) (*snapshot.Agent, string) {
			return detector.Detect(p.PanePID, p.PaneID)
		}),
	}
	return snap.Save(*file)
}

func paneCommand(p snapshot.Pane) string {
	if p.Agent != nil {
		return agent.ResumeCommand(p.Agent)
	}
	return p.Command
}

func restore(args []string) error {
	fs := newFlags("restore")
	socket, file := socketFlag(fs), fileFlag(fs)
	dryRun := fs.Bool("dry-run", false, "print tmux commands without executing")
	fs.Parse(args)

	snap, err := snapshot.Load(*file)
	if err != nil {
		return err
	}
	if *socket == "" {
		*socket = snap.Socket
	}
	return tmux.Client{Socket: *socket}.Restore(snap, paneCommand, *dryRun, os.Stdout)
}

func show(args []string) error {
	fs := newFlags("show")
	file := fileFlag(fs)
	fs.Parse(args)

	snap, err := snapshot.Load(*file)
	if err != nil {
		return err
	}
	fmt.Printf("saved at: %s\nsocket:   %s\n", snap.SavedAt.Local().Format(time.DateTime), snap.Socket)
	for _, s := range snap.Sessions {
		fmt.Printf("\n%s\n", s.Name)
		for _, w := range s.Windows {
			fmt.Printf("  %d:%s\n", w.Index, w.Name)
			for _, p := range w.Panes {
				fmt.Printf("    %d %s", p.Index, p.Cwd)
				if cmd := paneCommand(p); cmd != "" {
					fmt.Printf("  $ %s", cmd)
				}
				fmt.Println()
			}
		}
	}
	return nil
}

func status(args []string) error {
	fs := newFlags("status")
	socket := socketFlag(fs)
	file := fileFlag(fs)
	fs.Parse(args)
	*socket = socketOrSnapshot(*socket, *file)

	client := tmux.Client{Socket: *socket}
	if !client.Running() {
		fmt.Println("tmux not running")
		return nil
	}
	panes, err := client.Panes()
	if err != nil {
		return err
	}
	registry, err := agent.LoadRegistry(agent.ConfigDirs())
	if err != nil {
		return err
	}
	procs, err := agent.ProcessTable()
	if err != nil {
		return err
	}
	detector := agent.Detector{Procs: procs, Registry: registry}
	home, _ := os.UserHomeDir()
	table := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "SESSION\tPANE\tTOOL\tSESSION_ID\tSTATE\tBASIS\tCWD")
	busy, unknown, total := 0, 0, 0
	for _, p := range panes {
		a, _ := detector.Detect(p.PanePID, p.PaneID)
		if a == nil {
			continue
		}
		activity := detector.Activity(p.PanePID, p.PaneID, a)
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
		fmt.Println("no tclaude/claude/codex sessions in tmux")
	} else {
		table.Flush()
		fmt.Println()
	}
	if busy > 0 {
		fmt.Printf("%d session(s) still running, finish them before restarting\n", busy)
		os.Exit(1)
	}
	if unknown > 0 {
		fmt.Printf("%d session(s) in unknown state, check them manually\n", unknown)
	}
	fmt.Print("no running sessions, safe to restart")
	if snap, err := snapshot.Load(*file); err == nil {
		fmt.Printf(" (last snapshot %s)\n", snap.SavedAt.Local().Format(time.DateTime))
	} else {
		fmt.Println(" (no snapshot found, run tmux-revive save first)")
	}
	return nil
}

func plistPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

func domain() string {
	return "gui/" + strconv.Itoa(os.Getuid())
}

func loaded() bool {
	return exec.Command("launchctl", "print", domain()+"/"+label).Run() == nil
}

func launchctl(args ...string) error {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %v: %w: %s", args, err, bytes.TrimSpace(out))
	}
	return nil
}

func install(args []string) error {
	fs := newFlags("install")
	socket := socketFlag(fs)
	interval := fs.Int("interval", 60, "save interval in seconds")
	fs.Parse(args)

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		return err
	}
	if tmuxPath, err = filepath.Abs(tmuxPath); err != nil {
		return err
	}
	logDir := filepath.Dir(snapshot.DefaultPath())
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return err
	}
	programArgs := []string{exe, "save"}
	if *socket != "" {
		programArgs = append(programArgs, "-socket", *socket)
	}
	plist := renderPlist(programArgs, *interval, filepath.Dir(tmuxPath)+":/usr/bin:/bin:/usr/sbin:/sbin", filepath.Join(logDir, "save.log"))

	path := plistPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if loaded() {
		if err := launchctl("bootout", domain()+"/"+label); err != nil {
			return err
		}
	}
	if err := os.WriteFile(path, plist, 0o644); err != nil {
		return err
	}
	if err := launchctl("bootstrap", domain(), path); err != nil {
		return err
	}
	fmt.Println("installed", path)
	return nil
}

func uninstall(args []string) error {
	newFlags("uninstall").Parse(args)
	if loaded() {
		if err := launchctl("bootout", domain()+"/"+label); err != nil {
			return err
		}
	}
	if err := os.Remove(plistPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	fmt.Println("uninstalled")
	return nil
}

func escape(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func renderPlist(programArgs []string, interval int, path, logPath string) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + label + `</string>
	<key>ProgramArguments</key>
	<array>
`)
	for _, a := range programArgs {
		b.WriteString("\t\t<string>" + escape(a) + "</string>\n")
	}
	fmt.Fprintf(&b, `	</array>
	<key>StartInterval</key>
	<integer>%d</integer>
	<key>RunAtLoad</key>
	<false/>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>%s</string>
	</dict>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, interval, escape(path), escape(logPath))
	return b.Bytes()
}
