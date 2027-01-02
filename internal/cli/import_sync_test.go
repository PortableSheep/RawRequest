package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rawrequest/internal/importers"
)

const syncFixtures = "../importers/testdata/sync"

func copySyncFixture(t *testing.T, from string) string {
	t.Helper()
	dir := t.TempDir()
	entries, err := os.ReadDir(filepath.Join(syncFixtures, from))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(syncFixtures, from, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, entry.Name()), data, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func sameFiles(t *testing.T, dir, fixture string) bool {
	t.Helper()
	want, err := os.ReadDir(filepath.Join(syncFixtures, fixture))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadDir(dir)
	if len(got) != len(want) {
		t.Errorf("%d files in the folder, want %d", len(got), len(want))
		return false
	}
	same := true
	for _, entry := range want {
		a, _ := os.ReadFile(filepath.Join(dir, entry.Name()))
		b, _ := os.ReadFile(filepath.Join(syncFixtures, fixture, entry.Name()))
		same = same && bytes.Equal(a, b)
	}
	return same
}

func TestImportSyncFlagsParse(t *testing.T) {
	opts := Parse([]string{"rawrequest", "import", "spec.yaml", "--dir", "./api", "--sync", "--dry-run"})
	if opts.Command != CommandImport || !opts.Sync || !opts.DryRun || opts.OutputDir != "./api" || opts.File != "spec.yaml" {
		t.Errorf("%+v", opts)
	}
	if opts := Parse([]string{"rawrequest", "import", "spec.yaml"}); opts.Sync || opts.DryRun {
		t.Errorf("flags are on by default: %+v", opts)
	}
}

func TestImportSyncDryRunWritesNothing(t *testing.T) {
	dir := copySyncFixture(t, "edited")
	var out, errs bytes.Buffer
	code := runImportSync(&Options{Args: []string{filepath.Join(syncFixtures, "v2.yaml")}, OutputDir: dir, Sync: true, DryRun: true}, &out, &errs)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	if !sameFiles(t, dir, "edited") {
		t.Error("the dry run changed files")
	}
	for _, want := range []string{
		"3 added, 3 updated, 1 removed in spec, 2 unchanged",
		"Dry run: nothing was written.",
		"added     POST /animals/{id}/photo",
		"updated   PUT /pets",
		"was POST /pets",
		"removed   DELETE /pets/{petId}",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestImportSyncWritesTheGoldenFiles(t *testing.T) {
	dir := copySyncFixture(t, "edited")
	opts := &Options{Args: []string{filepath.Join(syncFixtures, "v2.yaml")}, OutputDir: dir, Sync: true}
	var out, errs bytes.Buffer
	if code := runImportSync(opts, &out, &errs); code != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	if strings.Contains(out.String(), "Dry run") || !strings.Contains(out.String(), "3 added, 3 updated, 1 removed in spec, 2 unchanged") {
		t.Errorf("output:\n%s", out.String())
	}
	// The removal comment carries today's date; the golden one has a fixed date.
	path := filepath.Join(dir, "Pet Shop.http")
	data, _ := os.ReadFile(path)
	lines := strings.Split(string(data), "\n")
	dated := 0
	for i, line := range lines {
		if strings.HasPrefix(line, "# Removed from the OpenAPI document on ") {
			lines[i] = "# Removed from the OpenAPI document on 2026-12-31"
			dated++
		}
	}
	if dated != 1 {
		t.Fatalf("%d removal comments", dated)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o640 {
		t.Errorf("permissions became %v", info.Mode().Perm())
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o640); err != nil {
		t.Fatal(err)
	}
	if !sameFiles(t, dir, "synced") {
		t.Error("the synced folder differs from testdata/sync/synced")
	}

	// Again: nothing to do, nothing rewritten.
	before, _ := os.Stat(path)
	out.Reset()
	if code := runImportSync(opts, &out, &errs); code != 0 || !strings.Contains(out.String(), "0 added, 0 updated, 1 removed in spec, 8 unchanged") || !strings.Contains(out.String(), "Everything is up to date.") {
		t.Errorf("exit %d:\n%s", code, out.String())
	}
	if after, _ := os.Stat(path); !after.ModTime().Equal(before.ModTime()) {
		t.Error("an unchanged file was rewritten")
	}
}

func TestImportSyncCreatesTheFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "api")
	var out, errs bytes.Buffer
	if code := runImportSync(&Options{Args: []string{filepath.Join(syncFixtures, "v1.yaml")}, OutputDir: dir, Sync: true}, &out, &errs); code != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	got, _ := os.ReadFile(filepath.Join(dir, "Pet Shop.http"))
	want, _ := os.ReadFile(filepath.Join(syncFixtures, "v1.http"))
	if !bytes.Equal(got, want) || !strings.Contains(out.String(), "6 added, 0 updated, 0 removed in spec, 0 unchanged") {
		t.Errorf("output:\n%s\nfile:\n%s", out.String(), got)
	}
}

func TestImportSyncErrors(t *testing.T) {
	var out, errs bytes.Buffer
	if code := runImportSync(&Options{Args: []string{"a.yaml", "b.yaml"}, OutputDir: t.TempDir(), Sync: true}, &out, &errs); code != 2 {
		t.Errorf("two documents: exit %d", code)
	}
	if code := runImportSync(&Options{Args: []string{filepath.Join(t.TempDir(), "missing.yaml")}, OutputDir: t.TempDir(), Sync: true}, &out, &errs); code != 1 {
		t.Errorf("missing document: exit %d", code)
	}
	if code := runImport(&Options{Args: []string{filepath.Join(syncFixtures, "v1.yaml")}, OutputDir: t.TempDir(), DryRun: true}); code != 2 {
		t.Errorf("--dry-run without --sync: exit %d", code)
	}
}

func TestImportSyncRefusesAFileThatChangedMeanwhile(t *testing.T) {
	dir := copySyncFixture(t, "edited")
	result, err := importers.SyncOpenAPI(filepath.Join(syncFixtures, "v2.yaml"), dir, importers.SyncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "owners.http")
	if err := os.WriteFile(path, []byte("### saved by the editor\nGET https://example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeSynced(dir, result.Files); err == nil || !strings.Contains(err.Error(), "changed while") {
		t.Errorf("err = %v", err)
	}
	data, _ := os.ReadFile(path)
	pets, _ := os.ReadFile(filepath.Join(dir, "Pet Shop.http"))
	untouched, _ := os.ReadFile(filepath.Join(syncFixtures, "edited", "Pet Shop.http"))
	if !strings.HasPrefix(string(data), "### saved by the editor") || !bytes.Equal(pets, untouched) {
		t.Error("files were written although one had changed")
	}
}

func TestImportHelpListsSync(t *testing.T) {
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	PrintHelp("test")
	w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	for _, flag := range []string{"--sync ", "--dry-run "} {
		if !strings.Contains(buf.String(), flag) {
			t.Errorf("help lacks %s", flag)
		}
	}
}
