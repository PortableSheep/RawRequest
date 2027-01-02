// Command stubapp stands in for RawRequest.exe in the Windows installer
// test (scripts/test-windows-installer-update.ps1), which needs a program
// that can be installed, be "running", and show that it was started again,
// without building the whole desktop app.
package main

import (
	"os"
	"strconv"
	"time"
)

// version is set when the test builds this program.
var version = "dev"

func main() {
	// RR_STUB_MARKER: write our version there, to show which build ran.
	if path := os.Getenv("RR_STUB_MARKER"); path != "" {
		_ = os.WriteFile(path, []byte(version), 0o644)
	}
	// RR_STUB_SLEEP: stay running this many seconds.
	if seconds, _ := strconv.Atoi(os.Getenv("RR_STUB_SLEEP")); seconds > 0 {
		time.Sleep(time.Duration(seconds) * time.Second)
	}
}
