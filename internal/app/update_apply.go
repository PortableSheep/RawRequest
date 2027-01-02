package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"rawrequest/internal/updateapplylogic"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

type preparedUpdateState struct {
	Version  string `json:"version"`
	Artifact string `json:"artifact"`
	Sha256   string `json:"sha256"`
	// Kind is "installer" when the download is the Windows setup program.
	Kind       string `json:"kind,omitempty"`
	UpdatedAt  string `json:"updatedAt"`
	Downloaded bool   `json:"downloaded"`
}

func (a *App) preparedUpdateStatePath() string {
	configDir, err := os.UserConfigDir()
	if err != nil || configDir == "" {
		configDir = os.TempDir()
	}
	return filepath.Join(configDir, "rawrequest", "update", "prepared_update.json")
}

func (a *App) loadPreparedUpdateState() (*preparedUpdateState, error) {
	path := a.preparedUpdateStatePath()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var st preparedUpdateState
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, err
	}
	if !updateapplylogic.PreparedUpdateFieldsComplete(st.Version, st.Artifact, st.Sha256) {
		return nil, nil
	}
	if _, err := os.Stat(st.Artifact); err != nil {
		return nil, nil
	}
	return &st, nil
}

func (a *App) savePreparedUpdateState(st preparedUpdateState) error {
	path := a.preparedUpdateStatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (a *App) clearPreparedUpdateState() {
	path := a.preparedUpdateStatePath()
	data, err := os.ReadFile(path)
	if err == nil {
		var st preparedUpdateState
		if json.Unmarshal(data, &st) == nil {
			if strings.TrimSpace(st.Artifact) != "" {
				_ = os.Remove(st.Artifact)
			}
		}
	}
	_ = os.Remove(path)
}

func (a *App) StartUpdateAndRestart(latestVersion string) error {
	latestVersion = strings.TrimSpace(latestVersion)
	if latestVersion == "" {
		return errors.New("missing latest version")
	}

	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to resolve executable path: %w", err)
	}
	exePath = filepath.Clean(exePath)
	kind := installKind(runtime.GOOS, exePath)

	// If we already have a prepared update for this version, apply it now.
	if st, err := a.loadPreparedUpdateState(); err == nil && st != nil && st.Version == latestVersion && updateapplylogic.Kind(st.Kind) == kind {
		a.emitEvent("update:status", map[string]any{"message": "Applying update…"})

		installPath, err := updateapplylogic.DetermineInstallPath(runtime.GOOS, exePath)
		if err != nil {
			return err
		}
		updaterPath, err := updateapplylogic.DetermineUpdaterPath(runtime.GOOS, exePath)
		if err != nil {
			return err
		}
		if _, err := os.Stat(updaterPath); err != nil {
			return fmt.Errorf("updater helper not found at %s: %w", updaterPath, err)
		}

		args := []string{
			"--pid", strconv.Itoa(os.Getpid()),
			"--install-path", installPath,
			"--sha256", st.Sha256,
			"--relaunch=true",
		}
		if kind == updateapplylogic.KindInstaller {
			// The setup program replaces the helper too, and Windows will not
			// overwrite a program that is running: run a copy from elsewhere.
			copyPath := filepath.Join(filepath.Dir(a.preparedUpdateStatePath()), "rawrequest-updater-run.exe")
			if err := copyFileContents(updaterPath, copyPath); err != nil {
				return fmt.Errorf("could not prepare the updater: %w", err)
			}
			updaterPath = copyPath
			args = append(args, "--installer-path", st.Artifact)
		} else {
			if err := ensureInstallParentDirWritable(installPath); err != nil {
				msg := fmt.Sprintf("RawRequest cannot update itself here because it may not change %s (%v). Download the new version from the releases page instead.", filepath.Dir(installPath), err)
				a.emitEvent("update:error", map[string]any{"message": msg})
				return errors.New(msg)
			}
			args = append(args, "--artifact-path", st.Artifact)
		}

		cmd := exec.Command(updaterPath, args...)
		// On Windows the updater must not inherit a CWD inside the install
		// directory, otherwise os.Rename on that directory fails with
		// ERROR_ACCESS_DENIED.
		cmd.Dir = os.TempDir()
		// App stdout/stderr are often not visible in GUI builds; capture helper logs.
		logPath := filepath.Join(filepath.Dir(a.preparedUpdateStatePath()), "updater.log")
		if f, ferr := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); ferr == nil {
			cmd.Stdout = f
			cmd.Stderr = f
			// Best-effort close after start.
			defer f.Close()
		} else {
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
		}

		if err := startUpdaterProcess(cmd); err != nil {
			return fmt.Errorf("failed to launch updater: %w", err)
		}

		// Do not delete the prepared artifact/state here.
		// The helper process still needs the artifact path to apply the update.
		// Cleanup is best-effort after a successful apply/relaunch.
		wailsruntime.Quit(a.ctx)
		return nil
	}

	// If another version was prepared previously, discard it and download fresh.
	a.clearPreparedUpdateState()

	a.emitEvent("update:status", map[string]any{"message": "Starting update…"})

	updaterPath, err := updateapplylogic.DetermineUpdaterPath(runtime.GOOS, exePath)
	if err != nil {
		return err
	}
	if _, err := os.Stat(updaterPath); err != nil {
		return fmt.Errorf("updater helper not found at %s: %w", updaterPath, err)
	}

	asset, err := updateapplylogic.AssetName(runtime.GOOS, latestVersion, kind)
	if err != nil {
		return err
	}

	a.emitEvent("update:status", map[string]any{"message": "Downloading update…"})
	artifactDir := filepath.Dir(a.preparedUpdateStatePath())
	if err := os.MkdirAll(artifactDir, 0o755); err != nil {
		return err
	}

	artifactPath, shaHex, err := downloadVerifiedRelease(releaseDownloadBase, latestVersion, asset, artifactDir, func(written, total int64) {
		a.emitEvent("update:progress", updateapplylogic.BuildDownloadProgressPayload(written, total))
	})
	if err != nil {
		a.emitEvent("update:error", map[string]any{"message": err.Error()})
		return err
	}

	// Persist prepared update on disk so we can apply it later.
	_ = a.savePreparedUpdateState(preparedUpdateState{
		Version:    latestVersion,
		Artifact:   artifactPath,
		Sha256:     shaHex,
		Kind:       string(kind),
		UpdatedAt:  time.Now().Format(time.RFC3339),
		Downloaded: true,
	})

	a.emitEvent("update:ready", map[string]any{"version": latestVersion})
	a.emitEvent("update:status", map[string]any{"message": "Update downloaded. Restart to install."})
	return nil
}

// ClearPreparedUpdate removes any downloaded-but-not-applied update artifact/state.
// Safe to call even if no update is prepared.
func (a *App) ClearPreparedUpdate() {
	a.clearPreparedUpdateState()
	a.emitEvent("update:status", map[string]any{"message": "Cleared prepared update."})
}

// releaseDownloadBase is where release files come from; tests point it at a
// local server.
var releaseDownloadBase = "https://github.com"

// installKind says whether this copy of the app was put in place by the
// Windows setup program, which then also has to be what updates it.
func installKind(goos, exePath string) updateapplylogic.Kind {
	if goos != "windows" {
		return updateapplylogic.KindArchive
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(exePath), updateapplylogic.InstallerMarker)); err == nil {
		return updateapplylogic.KindInstaller
	}
	return updateapplylogic.KindArchive
}

// downloadVerifiedRelease downloads one file of a release and keeps it only
// if its SHA-256 is the one the release publishes for it. A download that was
// cut short, damaged or swapped on the way is deleted and reported.
func downloadVerifiedRelease(base, version, asset, destDir string, onProgress func(written, total int64)) (path string, sha256Hex string, err error) {
	sums, err := fetchSmallFile(updateapplylogic.ReleaseAssetURL(base, githubOwner, githubRepo, version, updateapplylogic.ChecksumsAsset), 1<<20)
	if err != nil {
		return "", "", fmt.Errorf("could not read the checksums of this release, so the update was not downloaded: %w", err)
	}
	want, err := updateapplylogic.ChecksumFor(sums, asset)
	if err != nil {
		return "", "", fmt.Errorf("the update was not downloaded: %w", err)
	}
	path, got, err := downloadUpdateArtifact(updateapplylogic.ReleaseAssetURL(base, githubOwner, githubRepo, version, asset), destDir, onProgress)
	if err != nil {
		return "", "", err
	}
	if got != want {
		_ = os.Remove(path)
		return "", "", fmt.Errorf("the downloaded update does not match its published checksum and was deleted (expected %s, got %s)", want, got)
	}
	return path, got, nil
}

func fetchSmallFile(url string, limit int64) ([]byte, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "RawRequest-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func copyFileContents(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func downloadUpdateArtifact(url string, destDir string, onProgress func(written, total int64)) (path string, sha256Hex string, err error) {
	pattern := updateapplylogic.TempArtifactPattern(url)
	client := &http.Client{Timeout: 5 * time.Minute}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "RawRequest-Updater")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("download failed with HTTP %d", resp.StatusCode)
	}

	if strings.TrimSpace(destDir) == "" {
		destDir = ""
	}
	tmp, err := os.CreateTemp(destDir, pattern)
	if err != nil {
		return "", "", err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	defer tmp.Close()

	total := resp.ContentLength
	h := sha256.New()

	buf := make([]byte, 256*1024)
	var written int64
	lastEmit := time.Now().Add(-1 * time.Second)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				err = werr
				return "", "", err
			}
			_, _ = h.Write(buf[:n])
			written += int64(n)
			now := time.Now()
			if onProgress != nil && updateapplylogic.ShouldEmitProgress(lastEmit, now, written, total) {
				lastEmit = now
				onProgress(written, total)
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			err = rerr
			return "", "", err
		}
	}

	sha256Hex = hex.EncodeToString(h.Sum(nil))
	return tmp.Name(), sha256Hex, nil
}

func ensureInstallParentDirWritable(installPath string) error {
	parent, err := updateapplylogic.InstallParentDir(installPath)
	if err != nil {
		return err
	}
	probe := filepath.Join(parent, ".rawrequest-write-probe")
	f, err := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_ = f.Close()
	return os.Remove(probe)
}
