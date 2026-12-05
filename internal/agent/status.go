package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/kofj/tmux-revive/internal/snapshot"
)

const (
	Busy    = "busy"
	Idle    = "idle"
	Unknown = "unknown"
)

const (
	rolloutTailBytes = 1 << 20
	recentWrite      = 30 * time.Second
)

type Activity struct {
	State string
	Basis string
}

func (d Detector) Activity(panePID int, paneID string, a *snapshot.Agent) Activity {
	if a.Binary == "codex" {
		path, err := CodexRollout(a.ConfigDir, a.SessionID)
		if err != nil {
			return Activity{Unknown, "no rollout"}
		}
		return codexActivity(path, time.Now())
	}
	entry, ok := d.match(panePID, paneID)
	if !ok {
		return Activity{Unknown, "no registry"}
	}
	return claudeActivity(filepath.Join(entry.ConfigDir, "sessions", strconv.Itoa(entry.PID)+".json"))
}

func claudeActivity(path string) Activity {
	data, err := os.ReadFile(path)
	if err != nil {
		return Activity{Unknown, "no registry"}
	}
	var record struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(data, &record) != nil || record.Status == "" {
		return Activity{Unknown, "no status"}
	}
	basis := "status=" + record.Status
	switch record.Status {
	case "idle":
		return Activity{Idle, basis}
	case "busy", "shell", "waiting":
		return Activity{Busy, basis}
	}
	return Activity{Unknown, basis}
}

func codexActivity(path string, now time.Time) Activity {
	f, err := os.Open(path)
	if err != nil {
		return Activity{Unknown, "no rollout"}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Activity{Unknown, "no rollout"}
	}
	offset := max(info.Size()-rolloutTailBytes, 0)
	tail, err := io.ReadAll(io.NewSectionReader(f, offset, info.Size()-offset))
	if err != nil {
		return Activity{Unknown, "no rollout"}
	}
	switch event := lastTurnEvent(tail); event {
	case "task_started":
		return Activity{Busy, event}
	case "task_complete", "turn_aborted":
		return Activity{Idle, event}
	}
	age := now.Sub(info.ModTime()).Round(time.Second)
	basis := fmt.Sprintf("mtime %s ago", age)
	if age < recentWrite {
		return Activity{Busy, basis}
	}
	return Activity{Idle, basis}
}

func lastTurnEvent(data []byte) string {
	lines := bytes.Split(data, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if !bytes.Contains(line, []byte(`"event_msg"`)) {
			continue
		}
		var event struct {
			Type    string `json:"type"`
			Payload struct {
				Type string `json:"type"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &event) != nil || event.Type != "event_msg" {
			continue
		}
		switch event.Payload.Type {
		case "task_started", "task_complete", "turn_aborted":
			return event.Payload.Type
		}
	}
	return ""
}
