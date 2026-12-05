package main

import (
	"os/exec"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kofj/tmux-revive/internal/agent"
	"github.com/kofj/tmux-revive/internal/tmux"
)

func TestConfirmed(t *testing.T) {
	for input, want := range map[string]bool{"y\n": true, "YES\n": true, " yes ": true, "n\n": false, "\n": false, "": false, "yep\n": false} {
		if got := confirmed(strings.NewReader(input)); got != want {
			t.Errorf("confirmed(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestForegroundPIDs(t *testing.T) {
	panes := []tmux.PaneInfo{{PanePID: 10}, {PanePID: 20}}
	procs := map[int]agent.Proc{
		10: {PID: 10, PPID: 1},
		11: {PID: 11, PPID: 10},
		12: {PID: 12, PPID: 11},
		21: {PID: 21, PPID: 20},
		22: {PID: 22, PPID: 20},
		30: {PID: 30, PPID: 1},
	}
	if got, want := foregroundPIDs(panes, procs), []int{11, 21, 22}; !reflect.DeepEqual(got, want) {
		t.Fatalf("foregroundPIDs = %v, want %v", got, want)
	}
}

func TestWaitExit(t *testing.T) {
	cmd := exec.Command("sleep", "1000")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	t.Cleanup(func() { cmd.Process.Kill(); <-done })
	pid := cmd.Process.Pid
	if alive := waitExit([]int{pid}, 200*time.Millisecond); !reflect.DeepEqual(alive, []int{pid}) {
		t.Fatalf("alive = %v, want [%d]", alive, pid)
	}
	syscall.Kill(pid, syscall.SIGTERM)
	if alive := waitExit([]int{pid}, 2*time.Second); len(alive) != 0 {
		t.Fatalf("alive = %v, want none", alive)
	}
}
