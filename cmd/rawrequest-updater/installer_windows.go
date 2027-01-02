//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	seeMaskNoCloseProcess = 0x00000040 // give us the process, so we can wait for it
	seeMaskNoAsync        = 0x00000100
	seeMaskFlagNoUI       = 0x00000400 // no error boxes; the permission prompt still shows
	swShowNormal          = 1
)

// shellExecuteInfo is SHELLEXECUTEINFOW.
type shellExecuteInfo struct {
	cbSize       uint32
	fMask        uint32
	hwnd         uintptr
	lpVerb       *uint16
	lpFile       *uint16
	lpParameters *uint16
	lpDirectory  *uint16
	nShow        int32
	hInstApp     uintptr
	lpIDList     uintptr
	lpClass      *uint16
	hkeyClass    uintptr
	dwHotKey     uint32
	hIcon        uintptr
	hProcess     uintptr
}

var procShellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// runInstallerElevated starts a program with administrator rights (Windows
// asks the user first) and waits for it to finish.
func runInstallerElevated(file, parameters string, timeout time.Duration) (uint32, error) {
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return 0, err
	}
	filePtr, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return 0, err
	}
	paramPtr, err := windows.UTF16PtrFromString(parameters)
	if err != nil {
		return 0, err
	}

	info := shellExecuteInfo{
		fMask:        seeMaskNoCloseProcess | seeMaskNoAsync | seeMaskFlagNoUI,
		lpVerb:       verb,
		lpFile:       filePtr,
		lpParameters: paramPtr,
		nShow:        swShowNormal,
	}
	info.cbSize = uint32(unsafe.Sizeof(info))

	ok, _, callErr := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0, fmt.Errorf("could not start %s: %w", file, callErr)
	}
	if info.hProcess == 0 {
		return 0, errors.New("the setup program started but cannot be waited for")
	}
	process := windows.Handle(info.hProcess)
	defer windows.CloseHandle(process)

	status, err := windows.WaitForSingleObject(process, uint32(timeout/time.Millisecond))
	if err != nil {
		return 0, err
	}
	if status == uint32(windows.WAIT_TIMEOUT) {
		return 0, fmt.Errorf("%w after %s", errInstallerStillRunning, timeout)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(process, &code); err != nil {
		return 0, err
	}
	return code, nil
}

// lockVerified opens the file so that nothing else can write to it, delete
// it or rename it, checks its SHA-256 through that same handle, and keeps it
// open until release is called. The file sits in a folder the user can
// write to and is about to be run with administrator rights: without the
// hold, it could be swapped between the check and the run.
func lockVerified(path, expectedHex string) (func(), error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Others may read (Windows has to, to run it) but not write or delete.
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("could not open %s: %w", path, err)
	}
	file := os.NewFile(uintptr(handle), path)
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		file.Close()
		return nil, err
	}
	want := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(expectedHex)), "sha256:")
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		file.Close()
		return nil, fmt.Errorf("sha256 mismatch: expected %s, got %s", want, got)
	}
	return func() { file.Close() }, nil
}
