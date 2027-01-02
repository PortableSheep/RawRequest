package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"rawrequest/cmd/rawrequest-updater/internal/updaterlogic"
)

// errInstallerStillRunning means the setup program did not finish in time
// and may still be changing files.
var errInstallerStillRunning = errors.New("the setup program is still running")

// installerSteps are the things an installer update does to the machine, so
// the order and the failure handling can be tested without doing them.
type installerSteps struct {
	// lock checks the file against its checksum and keeps it from being
	// changed or replaced until release is called.
	lock      func(path, expectedHex string) (release func(), err error)
	waitExit  func(pid int, timeout time.Duration) error
	install   func(installer, parameters string, timeout time.Duration) (exitCode uint32, err error)
	relaunch  func(installPath string) error
	clearPrep func()
}

// runInstallerUpdate updates an install made by the Windows setup program by
// running the new setup program: it is the only thing allowed to write to
// Program Files, and it also keeps the uninstaller and the version Windows
// shows up to date. Returns the process exit code.
//
// Once the app has closed, whatever goes wrong the installed version is
// started again, so a declined permission prompt leaves the user where they
// were. It is not started while the app or the setup program may still be
// running.
func runInstallerUpdate(opts options, installPath string, steps installerSteps) int {
	report := func(format string, args ...any) {
		fmt.Fprintln(os.Stderr, "rawrequest-updater:", fmt.Sprintf(format, args...))
	}
	reopen := func() {
		if !opts.relaunch {
			return
		}
		fmt.Printf("Starting the version that is installed...\n")
		if err := steps.relaunch(installPath); err != nil {
			report("relaunch failed: %v", err)
		}
	}

	if opts.pid != 0 {
		fmt.Printf("Waiting for PID %d to exit...\n", opts.pid)
		if err := steps.waitExit(opts.pid, opts.waitTimeout); err != nil {
			// The app is still open (an unsaved-changes question, perhaps):
			// starting it again would only open a second copy.
			report("the app did not close, so nothing was changed: %v", err)
			return 1
		}
	}

	// Checked, and held so it cannot be swapped, before anything is run with
	// administrator rights.
	fmt.Printf("Verifying sha256 of %s...\n", opts.installerPath)
	release, err := steps.lock(opts.installerPath, opts.expectedSHA)
	if err != nil {
		_ = os.Remove(opts.installerPath)
		steps.clearPrep()
		report("the setup program was not run: %v", err)
		reopen()
		return 1
	}

	parameters := updaterlogic.InstallerParameters(installPath)
	fmt.Printf("Running the setup program (%s)...\n", parameters)
	code, err := steps.install(opts.installerPath, parameters, 15*time.Minute)
	release()
	switch {
	case errors.Is(err, errInstallerStillRunning):
		report("%v; not starting the app while it may be changing files", err)
		return 1
	case err != nil:
		report("the setup program did not run (was the permission prompt declined?): %v", err)
		reopen()
		return 1
	case code != 0:
		report("the setup program ended with code %d (is another copy of RawRequest still running?)", code)
		reopen()
		return 1
	}

	_ = os.Remove(opts.installerPath)
	steps.clearPrep()
	fmt.Printf("Update applied successfully.\n")
	if opts.relaunch {
		fmt.Printf("Relaunching...\n")
		if err := steps.relaunch(installPath); err != nil {
			report("relaunch failed: %v", err)
			return 1
		}
	}
	return 0
}
