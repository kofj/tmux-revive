package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServiceConfigResolvesPaths(t *testing.T) {
	t.Chdir(t.TempDir())
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("TMUX_TMPDIR", "tmux with spaces")
	t.Setenv("CODEX_HOME", "codex")
	t.Setenv("CLAUDE_CONFIG_DIR", "claude")
	config, err := newServiceConfig("socket", "state/save.log", 60)
	if err != nil {
		t.Fatal(err)
	}
	if config.socket != filepath.Join(dir, "socket") ||
		config.file != filepath.Join(dir, "state/save.log") ||
		config.logPath != filepath.Join(dir, "state/save.log.stderr") {
		t.Errorf("unexpected service paths: %+v", config)
	}
	for name, value := range map[string]string{
		"PATH":              dir + ":/usr/bin:/bin:/usr/sbin:/sbin",
		"TMUX_TMPDIR":       filepath.Join(dir, "tmux with spaces"),
		"CODEX_HOME":        filepath.Join(dir, "codex"),
		"CLAUDE_CONFIG_DIR": filepath.Join(dir, "claude"),
	} {
		if config.environment[name] != value {
			t.Errorf("%s = %q, want %q", name, config.environment[name], value)
		}
	}
}

func TestSystemdTimerLifecycle(t *testing.T) {
	temp := t.TempDir()
	configDir := filepath.Join(temp, "config")
	t.Setenv("XDG_CONFIG_HOME", configDir)
	t.Setenv("PATH", temp)
	calls := filepath.Join(temp, "calls")
	t.Setenv("TEST_SYSTEMCTL_CALLS", calls)
	systemctlPath := filepath.Join(temp, "systemctl")
	if err := os.WriteFile(systemctlPath, []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$TEST_SYSTEMCTL_CALLS\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	config := serviceConfig{
		executable: "/usr/local/bin/tmux-revive",
		socket:     "/tmp/tmux test/%u-$HOME",
		file:       "/tmp/test's snapshot.json",
		interval:   10,
		environment: map[string]string{
			"PATH":              "/usr/local/bin:/usr/bin",
			"CLAUDE_CONFIG_DIR": "/tmp/\"100%\"",
		},
	}
	var out bytes.Buffer
	if err := installSystemd(config, &out); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(configDir, "systemd", "user")
	assertUnitContains(t, filepath.Join(dir, systemdService),
		"Type=oneshot", "LogLevelMax=warning", "SyslogLevel=err",
		`ExecStart=":/usr/local/bin/tmux-revive" "save" "--quiet" "--file" "/tmp/test's snapshot.json" "--socket=/tmp/tmux test/%%u-$HOME"`,
		`Environment="PATH=/usr/local/bin:/usr/bin"`, `Environment="CLAUDE_CONFIG_DIR=/tmp/\"100%%\""`)
	assertUnitContains(t, filepath.Join(dir, systemdTimer),
		"OnActiveSec=10s", "OnUnitInactiveSec=10s", "AccuracySec=1s", "WantedBy=timers.target")
	config.interval = 20
	if err := installSystemd(config, &out); err != nil {
		t.Fatal(err)
	}
	assertUnitContains(t, filepath.Join(dir, systemdTimer), "OnActiveSec=20s", "OnUnitInactiveSec=20s")
	for range 2 {
		if err := uninstallSystemd(&out); err != nil {
			t.Fatal(err)
		}
	}
	for _, unit := range []string{systemdService, systemdTimer} {
		_, err := os.Stat(filepath.Join(dir, unit))
		if !os.IsNotExist(err) {
			t.Errorf("%s still present after uninstall: %v", unit, err)
		}
	}
	raw, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	want := `--user show --property=Version --value
--user enable tmux-revive.timer
--user restart tmux-revive.timer
--user show --property=Version --value
--user enable tmux-revive.timer
--user restart tmux-revive.timer
--user disable --now tmux-revive.timer
--user daemon-reload
`
	if string(raw) != want {
		t.Errorf("systemctl calls = %q, want %q", raw, want)
	}
}

func assertUnitContains(t *testing.T, path string, expected ...string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range expected {
		if !strings.Contains(string(raw), line+"\n") {
			t.Errorf("missing %q in %s", line, raw)
		}
	}
}
