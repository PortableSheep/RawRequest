package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// recorded runs runInstallerUpdate with steps that only note what happened.
func recorded(t *testing.T, opts options, verifyErr, waitErr, installErr error, code uint32) (exit int, calls []string, parameters string) {
	t.Helper()
	steps := installerSteps{
		lock: func(string, string) (func(), error) {
			calls = append(calls, "verify")
			return func() { calls = append(calls, "release") }, verifyErr
		},
		waitExit: func(int, time.Duration) error { calls = append(calls, "wait"); return waitErr },
		install: func(_, p string, _ time.Duration) (uint32, error) {
			calls = append(calls, "install")
			parameters = p
			return code, installErr
		},
		relaunch:  func(string) error { calls = append(calls, "relaunch"); return nil },
		clearPrep: func() { calls = append(calls, "clear") },
	}
	return runInstallerUpdate(opts, `C:\Program Files\RawRequest`, steps), calls, parameters
}

func installerFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "setup.exe")
	if err := os.WriteFile(path, []byte("setup"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestInstallerUpdateRunsInOrder(t *testing.T) {
	file := installerFile(t)
	exit, calls, parameters := recorded(t, options{installerPath: file, expectedSHA: "x", pid: 42, relaunch: true}, nil, nil, nil, 0)
	if exit != 0 {
		t.Fatalf("exit %d", exit)
	}
	want := []string{"wait", "verify", "install", "release", "clear", "relaunch"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("got %v want %v", calls, want)
	}
	if parameters != `/S /D=C:\Program Files\RawRequest` {
		t.Fatalf("parameters %q", parameters)
	}
	if exists(file) {
		t.Fatal("the setup program should be removed once it has run")
	}
}

func TestInstallerIsNeverRunWhenItFailsItsChecksum(t *testing.T) {
	file := installerFile(t)
	exit, calls, _ := recorded(t, options{installerPath: file, expectedSHA: "x", pid: 42, relaunch: true}, errors.New("mismatch"), nil, nil, 0)
	if exit == 0 {
		t.Fatal("should fail")
	}
	for _, c := range calls {
		if c == "install" {
			t.Fatalf("a setup program that failed its checksum was run: %v", calls)
		}
	}
	if exists(file) {
		t.Fatal("the bad file should be deleted so the next attempt downloads again")
	}
	if calls[len(calls)-1] != "relaunch" {
		t.Fatalf("the installed version should be started again: %v", calls)
	}
}

func TestDeclinedOrFailedInstallReopensTheInstalledApp(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		code uint32
	}{
		"permission prompt declined": {errors.New("The operation was canceled by the user."), 0},
		"setup program failed":       {nil, 2},
	} {
		file := installerFile(t)
		exit, calls, _ := recorded(t, options{installerPath: file, expectedSHA: "x", relaunch: true}, nil, nil, c.err, c.code)
		if exit == 0 {
			t.Errorf("%s: should report failure", name)
		}
		if want := []string{"verify", "install", "release", "relaunch"}; !reflect.DeepEqual(calls, want) {
			t.Errorf("%s: got %v want %v", name, calls, want)
		}
		if !exists(file) {
			t.Errorf("%s: the download should be kept so the user can try again", name)
		}
	}
}

func TestInstallerUpdateWithoutRelaunch(t *testing.T) {
	exit, calls, _ := recorded(t, options{installerPath: installerFile(t), expectedSHA: "x"}, nil, nil, nil, 0)
	if exit != 0 || !reflect.DeepEqual(calls, []string{"verify", "install", "release", "clear"}) {
		t.Fatalf("exit %d calls %v", exit, calls)
	}
}

func TestNothingHappensWhileTheAppIsStillOpen(t *testing.T) {
	file := installerFile(t)
	exit, calls, _ := recorded(t, options{installerPath: file, expectedSHA: "x", pid: 42, relaunch: true}, nil, errors.New("waited 2m0s"), nil, 0)
	if exit == 0 {
		t.Fatal("should report failure")
	}
	if !reflect.DeepEqual(calls, []string{"wait"}) {
		t.Fatalf("with the app still open nothing may be run, and no second copy started: %v", calls)
	}
	if !exists(file) {
		t.Fatal("the download should be kept for the next attempt")
	}
}

func TestAppIsNotStartedWhileSetupMayStillBeRunning(t *testing.T) {
	exit, calls, _ := recorded(t, options{installerPath: installerFile(t), expectedSHA: "x", relaunch: true}, nil, nil, errInstallerStillRunning, 0)
	if exit == 0 {
		t.Fatal("should report failure")
	}
	for _, c := range calls {
		if c == "relaunch" {
			t.Fatalf("the app was started while its files may be half replaced: %v", calls)
		}
	}
}

func TestLockVerifiedChecksTheFile(t *testing.T) {
	file := installerFile(t)                       // holds "setup"
	const sum = "4b3a9b8a9e0a7a0b5d1e1d6c0f1f3a4b" // not its checksum
	if _, err := lockVerified(file, sum); err == nil {
		t.Fatal("a wrong checksum was accepted")
	}
	release, err := lockVerified(file, "SHA256:"+sha256Of("setup"))
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func sha256Of(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
