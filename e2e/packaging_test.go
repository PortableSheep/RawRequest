package e2e

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func bash(t *testing.T, env []string, args ...string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the packaging scripts run on the Linux release runner")
	}
	cmd := exec.Command("bash", args...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bash %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func sum(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// The manifests are what Scoop and winget install from, so a wrong address
// or checksum breaks every Windows install made through them.
func TestWindowsPackageManifests(t *testing.T) {
	artifacts, out := t.TempDir(), t.TempDir()
	zipPath := filepath.Join(artifacts, "RawRequest-1.4.0-windows-portable.zip")
	setupPath := filepath.Join(artifacts, "RawRequest-1.4.0-windows-setup.exe")
	write(t, zipPath, "portable zip bytes")
	write(t, setupPath, "installer bytes")

	bash(t, nil, "../scripts/package_manifests.sh", "v1.4.0", artifacts, out)

	var scoop struct {
		Version, License string
		Architecture     map[string]struct{ URL, Hash string }
		Bin              [][]string
		Autoupdate       struct {
			Architecture map[string]struct{ URL string }
		}
	}
	data, err := os.ReadFile(filepath.Join(out, "rawrequest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &scoop); err != nil {
		t.Fatalf("the Scoop manifest is not JSON: %v\n%s", err, data)
	}
	x64 := scoop.Architecture["64bit"]
	if scoop.Version != "1.4.0" || scoop.License != "MIT" ||
		x64.URL != "https://github.com/portablesheep/RawRequest/releases/download/v1.4.0/RawRequest-1.4.0-windows-portable.zip" ||
		x64.Hash != sum(t, zipPath) {
		t.Errorf("scoop manifest = %+v", scoop)
	}
	if len(scoop.Bin) != 1 || scoop.Bin[0][0] != "RawRequest.exe" || scoop.Bin[0][1] != "rawrequest" {
		t.Errorf("bin = %v", scoop.Bin)
	}
	if got := scoop.Autoupdate.Architecture["64bit"].URL; !strings.Contains(got, "v$version/RawRequest-$version-windows-portable.zip") {
		t.Errorf("autoupdate url = %q", got)
	}

	archive, err := zip.OpenReader(filepath.Join(out, "winget-manifests-1.4.0.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	files := map[string]string{}
	for _, f := range archive.File {
		if f.FileInfo().IsDir() {
			continue
		}
		r, _ := f.Open()
		body, _ := io.ReadAll(r)
		r.Close()
		files[f.Name] = string(body)
	}
	dir := "manifests/p/PortableSheep/RawRequest/1.4.0/"
	for name, want := range map[string][]string{
		"PortableSheep.RawRequest.yaml": {"PackageVersion: 1.4.0", "ManifestType: version", "DefaultLocale: en-US"},
		"PortableSheep.RawRequest.installer.yaml": {
			"InstallerType: nullsoft",
			"InstallerUrl: https://github.com/portablesheep/RawRequest/releases/download/v1.4.0/RawRequest-1.4.0-windows-setup.exe",
			"InstallerSha256: " + strings.ToUpper(sum(t, setupPath)),
		},
		"PortableSheep.RawRequest.locale.en-US.yaml": {"License: MIT", "PackageName: RawRequest", "ManifestType: defaultLocale"},
	} {
		body, ok := files[dir+name]
		if !ok {
			t.Errorf("%s is missing from the zip: %v", name, len(files))
			continue
		}
		for _, line := range want {
			if !strings.Contains(body, line+"\n") {
				t.Errorf("%s lacks %q:\n%s", name, line, body)
			}
		}
		if strings.Contains(body, "\t") {
			t.Errorf("%s contains a tab, which YAML does not allow for indentation", name)
		}
	}
	if len(files) != 3 {
		t.Errorf("expected exactly three winget files, got %d", len(files))
	}

	// With nothing to describe, the script writes nothing and still succeeds.
	empty, none := t.TempDir(), t.TempDir()
	bash(t, nil, "../scripts/package_manifests.sh", "1.4.0", empty, none)
	if left, _ := os.ReadDir(none); len(left) != 0 {
		t.Errorf("wrote %d files without any input", len(left))
	}
}

// The tarball is what scripts/install.sh downloads on Linux.
func TestLinuxTarball(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("no tar")
	}
	fake := filepath.Join(t.TempDir(), "RawRequest")
	write(t, fake, "#!/bin/sh\necho fake\n")
	bash(t, []string{"RAWREQUEST_LINUX_BINARY=" + fake}, "../scripts/package_linux.sh", "9.9.9", "amd64")
	tarball, _ := filepath.Abs("../dist/releases/RawRequest-v9.9.9-linux-amd64.tar.gz")
	t.Cleanup(func() {
		os.Remove(tarball)
		os.Remove(filepath.Join(filepath.Dir(tarball), "rawrequest_9.9.9_amd64.deb"))
	})
	listing, err := exec.Command("tar", "-tzf", tarball).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"rawrequest", "rawrequest.desktop", "rawrequest.png", "LICENSE", "README.txt"} {
		if !strings.Contains(string(listing), "RawRequest-v9.9.9-linux-amd64/"+name+"\n") {
			t.Errorf("the tarball lacks %s:\n%s", name, listing)
		}
	}
}
