package app

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rawrequest/internal/updateapplylogic"
)

// releaseServer serves one release the way GitHub does: files under
// /<owner>/<repo>/releases/download/v<version>/.
func releaseServer(t *testing.T, files map[string]string) string {
	t.Helper()
	prefix := "/" + githubOwner + "/" + githubRepo + "/releases/download/v9.9.9/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[strings.TrimPrefix(r.URL.Path, prefix)]
		if !ok || !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func sumOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

const testAsset = "RawRequest-9.9.9-windows-portable.zip"

func TestUpdateIsKeptWhenItMatchesThePublishedChecksum(t *testing.T) {
	base := releaseServer(t, map[string]string{
		testAsset:        "the real update",
		"SHA256SUMS.txt": "aaaa  ./other\n" + sumOf("the real update") + "  ./" + testAsset + "\n",
	})
	dir := t.TempDir()
	path, sum, err := downloadVerifiedRelease(base, "9.9.9", testAsset, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sum != sumOf("the real update") {
		t.Fatalf("sum %s", sum)
	}
	if data, _ := os.ReadFile(path); string(data) != "the real update" {
		t.Fatalf("kept %q", data)
	}
	if !strings.HasSuffix(path, ".zip") {
		t.Fatalf("the file should keep its ending: %s", path)
	}
}

func TestUpdateIsDeletedWhenItDoesNotMatch(t *testing.T) {
	base := releaseServer(t, map[string]string{
		testAsset:        "something else entirely",
		"SHA256SUMS.txt": sumOf("the real update") + "  ./" + testAsset + "\n",
	})
	dir := t.TempDir()
	_, _, err := downloadVerifiedRelease(base, "9.9.9", testAsset, dir, nil)
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("got %v", err)
	}
	if left := leftovers(t, dir); len(left) != 0 {
		t.Fatalf("the bad download was left behind: %v", left)
	}
}

func TestUpdateIsRefusedWithoutAPublishedChecksum(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"no checksums file": {testAsset: "x"},
		"file not listed":   {testAsset: "x", "SHA256SUMS.txt": sumOf("x") + "  ./another-file.zip\n"},
	} {
		dir := t.TempDir()
		if _, _, err := downloadVerifiedRelease(releaseServer(t, files), "9.9.9", testAsset, dir, nil); err == nil {
			t.Errorf("%s: the update was accepted", name)
		}
		if left := leftovers(t, dir); len(left) != 0 {
			t.Errorf("%s: nothing should have been downloaded, found %v", name, left)
		}
	}
}

func TestInstallKindFollowsTheSetupProgramsMarker(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "RawRequest.exe")
	if got := installKind("windows", exe); got != updateapplylogic.KindArchive {
		t.Fatalf("a portable copy: got %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, updateapplylogic.InstallerMarker), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := installKind("windows", exe); got != updateapplylogic.KindInstaller {
		t.Fatalf("a setup-program install: got %q", got)
	}
	if got := installKind("darwin", exe); got != updateapplylogic.KindArchive {
		t.Fatalf("macOS never uses the setup program: got %q", got)
	}
}

func TestCopyFileContentsReplacesAnOlderCopy(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "a"), filepath.Join(dir, "sub", "b")
	_ = os.WriteFile(src, []byte("new helper"), 0o755)
	_ = os.MkdirAll(filepath.Dir(dst), 0o755)
	_ = os.WriteFile(dst, []byte("a much longer older helper"), 0o755)
	if err := copyFileContents(src, dst); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(dst); string(data) != "new helper" {
		t.Fatalf("got %q", data)
	}
}

func TestADownloadFromBeforeChecksumsIsNeverTakenForAVerifiedOne(t *testing.T) {
	// Older versions saved no kind. Whatever this install is, it must not match.
	for _, kind := range []updateapplylogic.Kind{updateapplylogic.KindArchive, updateapplylogic.KindInstaller} {
		if updateapplylogic.Kind("") == kind {
			t.Fatalf("an old saved download would be applied unchecked as %q", kind)
		}
	}
}
