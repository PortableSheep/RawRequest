//go:build !windows

package app

import "os/exec"

func hideCommandWindow(*exec.Cmd) {}
