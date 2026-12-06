package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

type serviceConfig struct {
	executable  string
	socket      string
	file        string
	interval    int
	logPath     string
	environment map[string]string
}

func newServiceConfig(socket, file string, interval int) (serviceConfig, error) {
	if interval < 1 {
		return serviceConfig{}, fmt.Errorf("save interval must be at least 1 second")
	}
	executable, err := os.Executable()
	if err != nil {
		return serviceConfig{}, err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return serviceConfig{}, err
	}
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		return serviceConfig{}, err
	}
	tmuxPath, err = filepath.Abs(tmuxPath)
	if err != nil {
		return serviceConfig{}, err
	}
	file, err = filepath.Abs(file)
	if err != nil {
		return serviceConfig{}, err
	}
	if socket != "" {
		socket, err = filepath.Abs(socket)
		if err != nil {
			return serviceConfig{}, err
		}
	}
	environment := map[string]string{
		"PATH": filepath.Dir(tmuxPath) + ":/usr/bin:/bin:/usr/sbin:/sbin",
	}
	for _, name := range []string{"TMUX_TMPDIR", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		value := os.Getenv(name)
		if value == "" {
			continue
		}
		environment[name], err = filepath.Abs(value)
		if err != nil {
			return serviceConfig{}, err
		}
	}
	logPath := filepath.Join(filepath.Dir(file), "save.log")
	if logPath == file {
		logPath += ".stderr"
	}
	return serviceConfig{
		executable:  executable,
		socket:      socket,
		file:        file,
		interval:    interval,
		logPath:     logPath,
		environment: environment,
	}, nil
}

func installService(socket, file string, interval int, out io.Writer) error {
	switch runtime.GOOS {
	case "darwin", "linux":
	default:
		return fmt.Errorf("background saves are unsupported on %s", runtime.GOOS)
	}
	config, err := newServiceConfig(socket, file, interval)
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		return installLaunchd(config, out)
	}
	return installSystemd(config, out)
}

func uninstallService(out io.Writer) error {
	switch runtime.GOOS {
	case "darwin":
		return uninstallLaunchd(out)
	case "linux":
		return uninstallSystemd(out)
	default:
		return fmt.Errorf("background saves are unsupported on %s", runtime.GOOS)
	}
}
