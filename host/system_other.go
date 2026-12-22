//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

func hideWindow(*exec.Cmd) {}

func autostartFile(name string) string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "autostart", name+".desktop")
}

func startsAtLogin(name string) bool { return fileExists(autostartFile(name)) }

func setStartAtLogin(name string, on bool) error {
	f := autostartFile(name)
	if !on {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	return os.WriteFile(f, []byte("[Desktop Entry]\nType=Application\nName="+name+"\nExec=\""+exe+"\" -no-open\n"), 0o644)
}
