package main

import (
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	systemdService = "tmux-revive.service"
	systemdTimer   = "tmux-revive.timer"
)

func systemdUnitDir() (string, error) {
	configDir := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(configDir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		configDir = filepath.Join(home, ".config")
	}
	return filepath.Join(configDir, "systemd", "user"), nil
}

func systemctl(args ...string) error {
	output, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		if message := strings.TrimSpace(string(output)); message != "" {
			return fmt.Errorf("systemctl --user %s: %w: %s", strings.Join(args, " "), err, message)
		}
		return fmt.Errorf("systemctl --user %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

// systemd expands percent specifiers even inside quoted values.
func quoteSystemd(value string) string {
	return strconv.Quote(strings.ReplaceAll(value, "%", "%%"))
}

func renderSystemdService(config serviceConfig) string {
	var unit strings.Builder
	unit.WriteString(`[Unit]
Description=Save tmux sessions
StartLimitIntervalSec=0

[Service]
Type=oneshot
StandardOutput=null
StandardError=journal
SyslogLevel=err
LogLevelMax=warning
`)
	for _, name := range slices.Sorted(maps.Keys(config.environment)) {
		fmt.Fprintf(&unit, "Environment=%s\n", quoteSystemd(name+"="+config.environment[name]))
	}
	// The ":" prefix disables systemd's dollar-variable expansion.
	unit.WriteString("ExecStart=")
	args := []string{":" + config.executable, "save", "--quiet", "--file", config.file, "--socket=" + config.socket}
	for i, arg := range args {
		if i > 0 {
			unit.WriteByte(' ')
		}
		unit.WriteString(quoteSystemd(arg))
	}
	unit.WriteByte('\n')
	return unit.String()
}

func renderSystemdTimer(interval int) string {
	return fmt.Sprintf(`[Unit]
Description=Save tmux sessions periodically

[Timer]
OnActiveSec=%ds
OnUnitInactiveSec=%ds
AccuracySec=1s

[Install]
WantedBy=timers.target
`, interval, interval)
}

func writeSystemdUnit(path, contents string) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".tmux-revive-unit-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(contents)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

func installSystemd(config serviceConfig, out io.Writer) error {
	dir, err := systemdUnitDir()
	if err != nil {
		return err
	}
	if err := systemctl("show", "--property=Version", "--value"); err != nil {
		return fmt.Errorf("a running systemd user manager is required: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	timer := filepath.Join(dir, systemdTimer)
	if err := writeSystemdUnit(filepath.Join(dir, systemdService), renderSystemdService(config)); err != nil {
		return err
	}
	if err := writeSystemdUnit(timer, renderSystemdTimer(config.interval)); err != nil {
		return err
	}
	if err := systemctl("enable", systemdTimer); err != nil {
		return err
	}
	if err := systemctl("restart", systemdTimer); err != nil {
		return err
	}
	fmt.Fprintln(out, "installed", timer)
	return nil
}

func uninstallSystemd(out io.Writer) error {
	dir, err := systemdUnitDir()
	if err != nil {
		return err
	}
	timer := filepath.Join(dir, systemdTimer)
	service := filepath.Join(dir, systemdService)
	_, timerErr := os.Lstat(timer)
	_, serviceErr := os.Lstat(service)
	for _, err := range []error{timerErr, serviceErr} {
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if timerErr == nil {
		if err := systemctl("disable", "--now", systemdTimer); err != nil {
			return err
		}
	}
	if timerErr == nil || serviceErr == nil {
		for _, path := range []string{service, timer} {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		if err := systemctl("daemon-reload"); err != nil {
			return err
		}
	}
	fmt.Fprintln(out, "uninstalled")
	return nil
}
