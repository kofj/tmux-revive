package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestClaudeActivity(t *testing.T) {
	cases := []struct {
		content string
		want    Activity
	}{
		{`{"pid":1,"status":"busy","statusUpdatedAt":1}`, Activity{Busy, "status=busy"}},
		{`{"pid":1,"status":"waiting"}`, Activity{Busy, "status=waiting"}},
		{`{"pid":1,"status":"shell"}`, Activity{Busy, "status=shell"}},
		{`{"pid":1,"status":"idle"}`, Activity{Idle, "status=idle"}},
		{`{"pid":1,"status":"weird"}`, Activity{Unknown, "status=weird"}},
		{`{"pid":1}`, Activity{Unknown, "no status"}},
		{`{`, Activity{Unknown, "no status"}},
	}
	for _, c := range cases {
		if got := claudeActivity(writeFile(t, c.content)); got != c.want {
			t.Errorf("claudeActivity(%s) = %+v, want %+v", c.content, got, c.want)
		}
	}
	if got := claudeActivity(filepath.Join(t.TempDir(), "missing.json")); got != (Activity{Unknown, "no registry"}) {
		t.Errorf("missing registry = %+v", got)
	}
}

func TestCodexActivity(t *testing.T) {
	const (
		meta     = `{"type":"session_meta","payload":{"id":"x"}}`
		started  = `{"type":"event_msg","payload":{"type":"task_started","turn_id":"t"}}`
		complete = `{"type":"event_msg","payload":{"type":"task_complete","turn_id":"t"}}`
		aborted  = `{"type":"event_msg","payload":{"type":"turn_aborted","reason":"interrupted"}}`
		item     = `{"type":"event_msg","payload":{"type":"item_completed"}}`
		message  = `{"type":"response_item","payload":{"type":"message","content":"task_complete event_msg"}}`
	)
	cases := []struct {
		lines []string
		age   time.Duration
		want  Activity
	}{
		{[]string{meta, started, item, message}, time.Hour, Activity{Busy, "task_started"}},
		{[]string{meta, started, item, complete}, 0, Activity{Idle, "task_complete"}},
		{[]string{meta, started, complete, started, aborted, item}, 0, Activity{Idle, "turn_aborted"}},
		{[]string{meta, started, complete, started, message}, time.Hour, Activity{Busy, "task_started"}},
		{[]string{meta, message}, 5 * time.Second, Activity{Busy, "mtime 5s ago"}},
		{[]string{meta}, time.Minute, Activity{Idle, "mtime 1m0s ago"}},
	}
	for _, c := range cases {
		path := writeFile(t, strings.Join(c.lines, "\n")+"\n")
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := codexActivity(path, info.ModTime().Add(c.age)); got != c.want {
			t.Errorf("codexActivity(%v) = %+v, want %+v", c.lines, got, c.want)
		}
	}
	if got := codexActivity(filepath.Join(t.TempDir(), "missing"), time.Now()); got != (Activity{Unknown, "no rollout"}) {
		t.Errorf("missing rollout = %+v", got)
	}
}
