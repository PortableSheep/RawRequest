package main

import (
	"fmt"
	"os"
	"time"

	"rawrequest/cmd/rawrequest-updater/internal/updaterlogic"
)

// installerSteps are the things an installer update does to the machine, so
// the order and the failure handling can be tested without doing them.
type installerSteps struct {
	verify    func(path, expectedHex string) error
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
// Whatever goes wrong, the app that was running is started again, so a
// declined permission prompt leaves the user where they were.
func runInstallerUpdate(opts options, installPath string, steps installerSteps) int {
	fail := func(format string, args ...any) int {
		fmt.Fprintln(os.Stderr, "rawrequest-updater:", fmt.Sprintf(format, args...))
		if opts.relaunch {
			fmt.Printf("Starting the version that is installed...\n")
			if err := steps.relaunch(installPath); err != nil {
				fmt.Fprintln(os.Stderr, "rawrequest-updater: relaunch failed:", err)
			}
		}
		return 1
	}

	// Checked before anything is run with administrator rights.
	fmt.Printf("Verifying sha256 of %s...\n", opts.installerPath)
	if err := steps.verify(opts.installerPath, opts.expectedSHA); err != nil {
		_ = os.Remove(opts.installerPath)
		steps.clearPrep()
		return fail("the setup program was not run: %v", err)
	}

	if opts.pid != 0 {
		fmt.Printf("Waiting for PID %d to exit...\n", opts.pid)
		if err := steps.waitExit(opts.pid, opts.waitTimeout); err != nil {
			return fail("timed out waiting for app to exit: %v", err)
		}
	}

	parameters := updaterlogic.InstallerParameters(installPath)
	fmt.Printf("Running the setup program (%s)...\n", parameters)
	code, err := steps.install(opts.installerPath, parameters, 10*time.Minute)
	if err != nil {
		return fail("the setup program did not run (was the permission prompt declined?): %v", err)
	}
	if code != 0 {
		return fail("the setup program ended with code %d", code)
	}

	_ = os.Remove(opts.installerPath)
	steps.clearPrep()
	fmt.Printf("Update applied successfully.\n")
	if opts.relaunch {
		fmt.Printf("Relaunching...\n")
		if err := steps.relaunch(installPath); err != nil {
			fmt.Fprintln(os.Stderr, "rawrequest-updater: relaunch failed:", err)
			return 1
		}
	}
	return 0
}
