package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
)

const launchdLabel = "com.kofj.tmux-revive"

func launchdPlistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", launchdLabel+".plist"), nil
}

func launchdDomain() string {
	return "gui/" + strconv.Itoa(os.Getuid())
}

func launchdLoaded(target string) bool {
	return exec.Command("launchctl", "print", target).Run() == nil
}

func runLaunchctl(args ...string) error {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %v: %w: %s", args, err, bytes.TrimSpace(out))
	}
	return nil
}

func installLaunchd(config serviceConfig, out io.Writer) error {
	path, err := launchdPlistPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(config.logPath), 0o755); err != nil {
		return err
	}
	previous, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	hadPlist := err == nil
	domain := launchdDomain()
	target := domain + "/" + launchdLabel
	wasLoaded := launchdLoaded(target)
	if wasLoaded && !hadPlist {
		return fmt.Errorf("cannot replace loaded launchd agent without its plist at %s", path)
	}
	if err := writeLaunchdPlist(path, renderLaunchdPlist(config)); err != nil {
		return err
	}
	if wasLoaded {
		if err := runLaunchctl("bootout", target); err != nil {
			return errors.Join(err, writeLaunchdPlist(path, previous))
		}
	}
	if err := runLaunchctl("bootstrap", domain, path); err != nil {
		if !hadPlist {
			return errors.Join(err, os.Remove(path))
		}
		if restoreErr := writeLaunchdPlist(path, previous); restoreErr != nil {
			return errors.Join(err, restoreErr)
		}
		if wasLoaded {
			return errors.Join(err, runLaunchctl("bootstrap", domain, path))
		}
		return err
	}
	fmt.Fprintln(out, "installed", path)
	return nil
}

func uninstallLaunchd(out io.Writer) error {
	path, err := launchdPlistPath()
	if err != nil {
		return err
	}
	target := launchdDomain() + "/" + launchdLabel
	if launchdLoaded(target) {
		if err := runLaunchctl("bootout", target); err != nil {
			return err
		}
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fmt.Fprintln(out, "uninstalled")
	return nil
}

func writeLaunchdPlist(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".tmux-revive-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func escapePlist(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func renderLaunchdPlist(config serviceConfig) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
`, launchdLabel)
	args := []string{config.executable, "watch", "--interval", strconv.Itoa(config.interval), "--file", config.file, "--socket", config.socket}
	for _, arg := range args {
		fmt.Fprintf(&b, "\t\t<string>%s</string>\n", escapePlist(arg))
	}
	b.WriteString(`	</array>
	<key>KeepAlive</key>
	<true/>
	<key>EnvironmentVariables</key>
	<dict>
`)
	keys := make([]string, 0, len(config.environment))
	for key := range config.environment {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		fmt.Fprintf(&b, "\t\t<key>%s</key>\n\t\t<string>%s</string>\n", escapePlist(key), escapePlist(config.environment[key]))
	}
	fmt.Fprintf(&b, `	</dict>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, escapePlist(config.logPath))
	return b.Bytes()
}
