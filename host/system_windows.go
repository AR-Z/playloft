package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// hideWindow keeps a console from flashing up when a helper program runs.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | 0x00004000} // no window, below-normal priority
}

const runKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

func startsAtLogin(name string) bool {
	cmd := exec.Command("reg", "query", runKey, "/v", name)
	hideWindow(cmd)
	return cmd.Run() == nil
}

func setStartAtLogin(name string, on bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"delete", runKey, "/v", name, "/f"}
	if on {
		args = []string{"add", runKey, "/v", name, "/t", "REG_SZ", "/d", `"` + exe + `" -no-open`, "/f"}
	} else if !startsAtLogin(name) {
		return nil
	}
	cmd := exec.Command("reg", args...)
	hideWindow(cmd)
	if cmd.Run() != nil {
		return errors.New("Windows did not accept the change")
	}
	return nil
}
