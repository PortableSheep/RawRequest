package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDialogAnswersComeFromTheTestFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "dialogs.json")
	t.Setenv(TestDialogsEnv, file)
	a := NewApp()

	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"openFolder": "/ws", "openFiles": ["/ws/a.http"], "save": "/ws/new.http"}`)
	if got, err := a.OpenFolderDialog(); err != nil || got != "/ws" {
		t.Errorf("folder = %q, %v", got, err)
	}
	if got, err := a.OpenFileDialog(); err != nil || len(got) != 1 || got[0] != "/ws/a.http" {
		t.Errorf("files = %v, %v", got, err)
	}
	if got, err := a.ShowSaveDialog("x.http"); err != nil || got != "/ws/new.http" {
		t.Errorf("save = %q, %v", got, err)
	}

	// Read again on every call, and an empty answer is "the user cancelled".
	write(`{"openFolder": ""}`)
	if got, _ := a.OpenFolderDialog(); got != "" {
		t.Errorf("a rewritten file should win, got %q", got)
	}
}

func TestDialogsAreUntouchedWithoutTheVariable(t *testing.T) {
	t.Setenv(TestDialogsEnv, "")
	if readTestDialogs() != nil {
		t.Error("no variable must mean no test answers")
	}
	t.Setenv(TestDialogsEnv, filepath.Join(t.TempDir(), "missing.json"))
	if readTestDialogs() != nil {
		t.Error("an unreadable file must mean no test answers")
	}
}

func TestVaultLeavesTheKeychainAloneWhenTold(t *testing.T) {
	t.Setenv(NoKeyringEnv, "1")
	vault, err := NewSecretVault(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if vault.keyringService != "" || vault.keyringUser != "" {
		t.Fatalf("keychain still in use: %q %q", vault.keyringService, vault.keyringUser)
	}
	if _, err := vault.readKeyring(); err == nil {
		t.Fatal("reading the keychain should be refused")
	}
}
