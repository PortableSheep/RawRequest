//go:build windows

package app

import (
	"os/exec"
	"syscall"
)

// hideCommandWindow stops a console window from flashing up for a command.
func hideCommandWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
