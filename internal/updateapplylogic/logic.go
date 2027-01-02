package updateapplylogic

import (
	"fmt"
	"path/filepath"
	"strings"
)

func ArchiveSuffixFromURL(url string) string {
	lower := strings.ToLower(strings.TrimSpace(url))
	switch {
	case strings.HasSuffix(lower, ".tar.gz"):
		return ".tar.gz"
	case strings.HasSuffix(lower, ".tgz"):
		return ".tgz"
	case strings.HasSuffix(lower, ".zip"):
		return ".zip"
	case strings.HasSuffix(lower, ".exe"):
		return ".exe"
	default:
		return ""
	}
}

func DetermineInstallPath(goos string, exePath string) (string, error) {
	switch goos {
	case "darwin":
		// Expect: /path/RawRequest.app/Contents/MacOS/RawRequest
		exeDir := filepath.Dir(exePath)
		contentsDir := filepath.Dir(exeDir)
		appPath := filepath.Dir(contentsDir)
		if !strings.HasSuffix(strings.ToLower(appPath), ".app") {
			return "", fmt.Errorf("could not determine app bundle path from %s", exePath)
		}
		return appPath, nil
	case "windows":
		// Treat install path as directory containing RawRequest.exe
		return filepath.Dir(exePath), nil
	default:
		return "", fmt.Errorf("auto-update not supported on %s", goos)
	}
}

func DetermineUpdaterPath(goos string, exePath string) (string, error) {
	exeDir := filepath.Dir(exePath)
	switch goos {
	case "darwin":
		return filepath.Join(exeDir, "rawrequest-updater"), nil
	case "windows":
		return filepath.Join(exeDir, "rawrequest-updater.exe"), nil
	default:
		return "", fmt.Errorf("auto-update not supported on %s", goos)
	}
}

// Kind says how an update is applied.
type Kind string

const (
	// KindArchive replaces the app's files with the ones in an archive.
	// Not empty on purpose: a download saved by a version from before
	// checksums were checked has no kind, so it is never taken for one.
	KindArchive Kind = "archive"
	// KindInstaller runs the Windows setup program, which is what put the
	// app in Program Files and is the only thing allowed to change it there.
	KindInstaller Kind = "installer"
)

// InstallerMarker is the file the Windows setup program leaves next to the
// app. A portable, Scoop or install.ps1 copy does not have it.
const InstallerMarker = "uninstall.exe"

// AssetName is the name of the release file that updates this kind of install.
func AssetName(goos string, latestVersion string, kind Kind) (string, error) {
	v := strings.TrimPrefix(strings.TrimSpace(latestVersion), "v")
	if v == "" {
		return "", fmt.Errorf("missing version")
	}
	switch {
	case goos == "darwin" && kind == KindArchive:
		return fmt.Sprintf("RawRequest-v%s-macos-universal.tar.gz", v), nil
	case goos == "windows" && kind == KindArchive:
		return fmt.Sprintf("RawRequest-%s-windows-portable.zip", v), nil
	case goos == "windows" && kind == KindInstaller:
		return fmt.Sprintf("RawRequest-%s-windows-setup.exe", v), nil
	default:
		return "", fmt.Errorf("auto-update not supported on %s", goos)
	}
}

// ChecksumsAsset is the file every release publishes with the SHA-256 of
// each of its other files.
const ChecksumsAsset = "SHA256SUMS.txt"

// ReleaseAssetURL is where a file of a release is downloaded from.
func ReleaseAssetURL(base, owner, repo, latestVersion, asset string) string {
	tag := "v" + strings.TrimPrefix(strings.TrimSpace(latestVersion), "v")
	return fmt.Sprintf("%s/%s/%s/releases/download/%s/%s", strings.TrimRight(base, "/"), owner, repo, tag, asset)
}

func BuildArtifactURL(goos string, latestVersion string, owner string, repo string) (string, error) {
	asset, err := AssetName(goos, latestVersion, KindArchive)
	if err != nil {
		return "", err
	}
	return ReleaseAssetURL("https://github.com", owner, repo, latestVersion, asset), nil
}

// ChecksumFor finds the SHA-256 a checksums file (the output of sha256sum)
// lists for one file.
func ChecksumFor(sums []byte, asset string) (string, error) {
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")
		if name != asset {
			continue
		}
		sum := strings.ToLower(fields[0])
		if len(sum) != 64 || strings.Trim(sum, "0123456789abcdef") != "" {
			return "", fmt.Errorf("the published checksum of %s is not a SHA-256", asset)
		}
		return sum, nil
	}
	return "", fmt.Errorf("the release publishes no checksum for %s", asset)
}

func PreparedUpdateFieldsComplete(version, artifactPath, sha256 string) bool {
	return strings.TrimSpace(version) != "" && strings.TrimSpace(artifactPath) != "" && strings.TrimSpace(sha256) != ""
}
