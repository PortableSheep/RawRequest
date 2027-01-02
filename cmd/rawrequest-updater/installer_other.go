//go:build !windows

package main

import (
	"errors"
	"time"
)

func runInstallerElevated(string, string, time.Duration) (uint32, error) {
	return 0, errors.New("setup programs are only used on Windows")
}

// lockVerified checks the file; only Windows runs setup programs, so there
// is nothing to hold here.
func lockVerified(path, expectedHex string) (func(), error) {
	return func() {}, verifySHA256(path, expectedHex)
}
