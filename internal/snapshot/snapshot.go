package snapshot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

type Snapshot struct {
	SavedAt  time.Time `json:"saved_at"`
	Socket   string    `json:"socket"`
	Sessions []Session `json:"sessions"`
}

type Session struct {
	Name    string   `json:"name"`
	Windows []Window `json:"windows"`
}

type Window struct {
	Index  int    `json:"index"`
	Name   string `json:"name"`
	Layout string `json:"layout"`
	Active bool   `json:"active"`
	Panes  []Pane `json:"panes"`
}

type Pane struct {
	Index   int    `json:"index"`
	Cwd     string `json:"cwd"`
	Active  bool   `json:"active"`
	Command string `json:"command,omitempty"`
	Agent   *Agent `json:"agent,omitempty"`
}

type Agent struct {
	Binary    string   `json:"binary"`
	Args      []string `json:"args,omitempty"`
	SessionID string   `json:"session_id"`
	ConfigDir string   `json:"config_dir"`
	Cwd       string   `json:"cwd,omitempty"`
}

func DefaultPath() string {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "tmux-revive", "snapshot.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "tmux-revive", "snapshot.json")
}

func Load(path string) (*Snapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Snapshot
	return &s, json.Unmarshal(data, &s)
}

func (s *Snapshot) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmux-revive-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}
