//go:build !windows

package main

import (
	"errors"
	"time"
)

func runInstallerElevated(string, string, time.Duration) (uint32, error) {
	return 0, errors.New("setup programs are only used on Windows")
}
