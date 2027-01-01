package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"
)

// workspaceFixture makes a workspace and, next to it, a folder that must
// never be touched.
func workspaceFixture(t *testing.T, files map[string]string) (dir, outside string) {
	t.Helper()
	base := t.TempDir()
	dir, outside = filepath.Join(base, "work"), filepath.Join(base, "outside")
	for _, folder := range []string{dir, outside} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(outside, "secret.http"), "GET https://outside.test\n")
	for name, content := range files {
		writeTestFile(t, filepath.Join(dir, name), content)
	}
	return dir, outside
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
}

// assertOutsideUntouched fails when anything next to the workspace changed.
func assertOutsideUntouched(t *testing.T, outside string) {
	t.Helper()
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 1 || entries[0].Name() != "secret.http" {
		t.Errorf("the folder outside the workspace changed: %v %v", entries, err)
	}
	if got := readTestFile(t, filepath.Join(outside, "secret.http")); got != "GET https://outside.test\n" {
		t.Errorf("the file outside the workspace changed: %q", got)
	}
}

func TestRenameWorkspaceFile(t *testing.T) {
	a := &App{}
	dir, _ := workspaceFixture(t, map[string]string{
		"a.http": "A", "b.http": "B", "sub/c.rest": "C", "notes.txt": "N",
		"a.responses/1.json": "{}", "sub/c.responses/1.json": "{}", "sub/c.http": "C2",
	})

	path, err := a.RenameWorkspaceFile(dir, filepath.Join(dir, "a.http"), " renamed ")
	if err != nil || path != filepath.Join(dir, "renamed.http") || readTestFile(t, path) != "A" || exists(filepath.Join(dir, "a.http")) {
		t.Fatalf("rename keeps the extension: %q %v", path, err)
	}
	if !exists(filepath.Join(dir, "renamed.responses", "1.json")) || exists(filepath.Join(dir, "a.responses")) {
		t.Error("the saved responses did not follow the file")
	}

	// A relative path works too, and the extension may change between the two kinds.
	path, err = a.RenameWorkspaceFile(dir, "sub/c.rest", "d.http")
	if err != nil || path != filepath.Join(dir, "sub", "d.http") || readTestFile(t, path) != "C" {
		t.Fatalf("rename in a subfolder: %q %v", path, err)
	}
	if !exists(filepath.Join(dir, "sub", "c.responses")) {
		t.Error("responses shared with c.http must stay")
	}

	if path, err = a.RenameWorkspaceFile(dir, filepath.Join(dir, "b.http"), "b.http"); err != nil || path != filepath.Join(dir, "b.http") {
		t.Errorf("the same name is not an error: %q %v", path, err)
	}

	if _, err := a.RenameWorkspaceFile(dir, filepath.Join(dir, "b.http"), "renamed"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("an existing file must not be replaced: %v", err)
	}
	if readTestFile(t, filepath.Join(dir, "renamed.http")) != "A" || readTestFile(t, filepath.Join(dir, "b.http")) != "B" {
		t.Error("a refused rename changed a file")
	}

	for _, name := range []string{"", "  ", ".hidden", ".hidden.http", "../up", "x/y", `x\y`, "/abs", "..", ".", "bad\x00name"} {
		if path, err := a.RenameWorkspaceFile(dir, filepath.Join(dir, "b.http"), name); err == nil {
			t.Errorf("name %q was accepted as %s", name, path)
		}
	}
	for _, source := range []string{"notes.txt", "sub", "missing.http", "", "gone/missing.http"} {
		if path, err := a.RenameWorkspaceFile(dir, source, "x"); err == nil {
			t.Errorf("source %q was renamed to %s", source, path)
		}
	}
	if !exists(filepath.Join(dir, "b.http")) || !exists(filepath.Join(dir, "notes.txt")) {
		t.Error("a refused rename moved a file")
	}
}

func TestRenameChangesOnlyTheCaseOfAName(t *testing.T) {
	a := &App{}
	dir, _ := workspaceFixture(t, map[string]string{"users.http": "U"})
	path, err := a.RenameWorkspaceFile(dir, filepath.Join(dir, "users.http"), "Users.http")
	if err != nil || path != filepath.Join(dir, "Users.http") {
		t.Fatalf("%q %v", path, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "Users.http" || readTestFile(t, path) != "U" {
		t.Errorf("entries: %v", entries)
	}
}

func TestMoveWorkspaceFile(t *testing.T) {
	a := &App{}
	dir, _ := workspaceFixture(t, map[string]string{
		"a.http": "A", "b.http": "B", "api/a.http": "taken", "a.responses/1.json": "{}", "plain.txt": "P", "file.http": "F",
	})

	path, err := a.MoveWorkspaceFile(dir, filepath.Join(dir, "b.http"), "api/v2/")
	if err != nil || path != filepath.Join(dir, "api", "v2", "b.http") || readTestFile(t, path) != "B" || exists(filepath.Join(dir, "b.http")) {
		t.Fatalf("move into a new folder: %q %v", path, err)
	}

	if _, err := a.MoveWorkspaceFile(dir, filepath.Join(dir, "a.http"), "api"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("an existing file must not be replaced: %v", err)
	}
	if readTestFile(t, filepath.Join(dir, "api", "a.http")) != "taken" || readTestFile(t, filepath.Join(dir, "a.http")) != "A" {
		t.Error("a refused move changed a file")
	}

	// Back to the top with an empty folder name; the responses come along.
	path, err = a.MoveWorkspaceFile(dir, path, "")
	if err != nil || path != filepath.Join(dir, "b.http") {
		t.Fatalf("move to the top: %q %v", path, err)
	}
	path, err = a.MoveWorkspaceFile(dir, filepath.Join(dir, "a.http"), `api\v2`)
	if err != nil || path != filepath.Join(dir, "api", "v2", "a.http") || !exists(filepath.Join(dir, "api", "v2", "a.responses", "1.json")) {
		t.Fatalf("move with its responses: %q %v", path, err)
	}
	if path, err = a.MoveWorkspaceFile(dir, path, "api/v2"); err != nil || path != filepath.Join(dir, "api", "v2", "a.http") {
		t.Errorf("moving to where it is: %q %v", path, err)
	}

	for _, folder := range []string{"..", "../outside", "api/../../outside", "/tmp", filepath.Join(dir, "api"), ".git", "api/.hidden", "node_modules", "x.responses", "file.http/deeper", "plain.txt", " spaced /x"} {
		if path, err := a.MoveWorkspaceFile(dir, filepath.Join(dir, "b.http"), folder); err == nil {
			t.Errorf("folder %q was accepted as %s", folder, path)
		}
	}
	if !exists(filepath.Join(dir, "b.http")) {
		t.Error("a refused move moved the file")
	}
	if path, err := a.MoveWorkspaceFile(dir, filepath.Join(dir, "plain.txt"), "api"); err == nil {
		t.Errorf("a file that is not a request file was moved to %s", path)
	}
}

func TestDuplicateWorkspaceFile(t *testing.T) {
	a := &App{}
	dir, _ := workspaceFixture(t, map[string]string{"sub/a.http": "A", "plain.txt": "P"})
	source := filepath.Join(dir, "sub", "a.http")
	for _, want := range []string{"a copy.http", "a copy 2.http", "a copy 3.http"} {
		path, err := a.DuplicateWorkspaceFile(dir, source)
		if err != nil || path != filepath.Join(dir, "sub", want) || readTestFile(t, path) != "A" {
			t.Fatalf("want %s: %q %v", want, path, err)
		}
	}
	if readTestFile(t, source) != "A" {
		t.Error("the original changed")
	}
	if path, err := a.DuplicateWorkspaceFile(dir, filepath.Join(dir, "plain.txt")); err == nil {
		t.Errorf("a file that is not a request file was copied to %s", path)
	}
}

func TestDeleteWorkspaceFileMovesItToTheTrash(t *testing.T) {
	a := &App{}
	dir, _ := workspaceFixture(t, map[string]string{"a.http": "first", "sub/a.http": "second", "keep.txt": "K", "folder.http/x.http": "X"})

	// Without a system trash the file goes to a trash folder in the workspace.
	home := t.TempDir()
	t.Setenv("HOME", home)
	trashed, err := a.DeleteWorkspaceFile(dir, filepath.Join(dir, "a.http"))
	want := filepath.Join(dir, workspaceTrashDir, "a.http")
	if err != nil || !sameFilePath(t, trashed, want) || readTestFile(t, want) != "first" || exists(filepath.Join(dir, "a.http")) {
		t.Fatalf("delete: %q %v", trashed, err)
	}
	if readTestFile(t, filepath.Join(dir, workspaceTrashDir, ".gitignore")) != "*\n" {
		t.Error("the trash folder should be ignored by git")
	}
	// A second file with the same name does not replace the first.
	trashed, err = a.DeleteWorkspaceFile(dir, "sub/a.http")
	if err != nil || filepath.Base(trashed) != "a 2.http" || readTestFile(t, trashed) != "second" || readTestFile(t, want) != "first" {
		t.Fatalf("second delete: %q %v", trashed, err)
	}
	if files, err := a.ListWorkspace(dir); err != nil || len(files) != 1 || files[0].Name != "folder.http/x.http" {
		t.Errorf("deleted files must not be listed: %+v %v", files, err)
	}

	for _, source := range []string{"keep.txt", "sub", "folder.http", "missing.http", ".", "", workspaceTrashDir} {
		if trashed, err := a.DeleteWorkspaceFile(dir, source); err == nil {
			t.Errorf("%q was deleted to %s", source, trashed)
		}
	}
	if !exists(filepath.Join(dir, "keep.txt")) || !exists(filepath.Join(dir, "folder.http", "x.http")) || !exists(filepath.Join(dir, "sub")) {
		t.Error("a refused delete removed something")
	}

	if goruntime.GOOS != "darwin" {
		return
	}
	// On macOS the file goes to the user's trash, again without replacing.
	if err := os.Mkdir(filepath.Join(home, ".Trash"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(home, ".Trash", "x.http"), "older")
	trashed, err = a.DeleteWorkspaceFile(dir, filepath.Join(dir, "folder.http", "x.http"))
	if err != nil || !sameFilePath(t, trashed, filepath.Join(home, ".Trash", "x 2.http")) || readTestFile(t, trashed) != "X" {
		t.Fatalf("delete to ~/.Trash: %q %v", trashed, err)
	}
	if readTestFile(t, filepath.Join(home, ".Trash", "x.http")) != "older" {
		t.Error("a file already in the trash was replaced")
	}
}

func sameFilePath(t *testing.T, a, b string) bool {
	t.Helper()
	resolve := func(p string) string {
		if dir, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
			return filepath.Join(dir, filepath.Base(p))
		}
		return p
	}
	return resolve(a) == resolve(b)
}

func TestCreateWorkspaceFolder(t *testing.T) {
	a := &App{}
	dir, outside := workspaceFixture(t, map[string]string{"a.http": "A"})
	path, err := a.CreateWorkspaceFolder(dir, " api/users ")
	if info, statErr := os.Stat(path); err != nil || path != filepath.Join(dir, "api", "users") || statErr != nil || !info.IsDir() {
		t.Fatalf("%q %v", path, err)
	}
	folders, err := a.ListWorkspaceFolders(dir)
	if err != nil || !reflect.DeepEqual(folders, []string{"api", "api/users"}) {
		t.Errorf("folders: %v %v", folders, err)
	}
	symlink(t, outside, filepath.Join(dir, "link"))
	for _, name := range []string{"api/users", "a.http", "a.http/x", "", ".", "..", "../outside/new", "/tmp/rawrequest-x", filepath.Join(outside, "new"), ".hidden", "api/.git", "node_modules", "link/new", "api/../../outside/new"} {
		if path, err := a.CreateWorkspaceFolder(dir, name); err == nil {
			t.Errorf("folder %q was made at %s", name, path)
		}
	}
	assertOutsideUntouched(t, outside)
}

func TestWorkspaceFilesStayInsideTheFolder(t *testing.T) {
	a := &App{}
	dir, outside := workspaceFixture(t, map[string]string{"a.http": "A", "sub/b.http": "B"})
	secret := filepath.Join(outside, "secret.http")

	// The same attempts for every operation that takes a source file.
	sources := []string{
		secret,
		"../outside/secret.http",
		filepath.Join(dir, "..", "outside", "secret.http"),
		filepath.Join(dir, "sub", "..", "..", "outside", "secret.http"),
		"sub/../../outside/secret.http",
		dir,
		filepath.Dir(dir),
		"..",
	}
	operations := map[string]func(source string) (string, error){
		"rename":    func(s string) (string, error) { return a.RenameWorkspaceFile(dir, s, "stolen.http") },
		"move":      func(s string) (string, error) { return a.MoveWorkspaceFile(dir, s, "sub") },
		"duplicate": func(s string) (string, error) { return a.DuplicateWorkspaceFile(dir, s) },
		"delete":    func(s string) (string, error) { return a.DeleteWorkspaceFile(dir, s) },
	}
	attempt := func(sources []string) {
		t.Helper()
		for name, operation := range operations {
			for _, source := range sources {
				if path, err := operation(source); err == nil {
					t.Errorf("%s accepted %q and gave %s", name, source, path)
				}
			}
		}
		assertOutsideUntouched(t, outside)
	}
	attempt(sources)

	// A folder that is not a workspace at all.
	for _, bad := range []string{"", filepath.Join(dir, "a.http"), filepath.Join(dir, "missing")} {
		if path, err := a.RenameWorkspaceFile(bad, filepath.Join(dir, "a.http"), "x"); err == nil {
			t.Errorf("workspace %q was accepted: %s", bad, path)
		}
		if path, err := a.CreateWorkspaceFolder(bad, "x"); err == nil {
			t.Errorf("workspace %q was accepted: %s", bad, path)
		}
	}

	// Symlinks: to a file outside, to a folder outside, and to a file inside.
	symlink(t, secret, filepath.Join(dir, "link.http"))
	symlink(t, outside, filepath.Join(dir, "escape"))
	symlink(t, filepath.Join(dir, "a.http"), filepath.Join(dir, "alias.http"))
	attempt([]string{
		filepath.Join(dir, "link.http"), "link.http",
		filepath.Join(dir, "escape", "secret.http"), "escape/secret.http",
		filepath.Join(dir, "alias.http"),
	})
	for _, link := range []string{"link.http", "escape", "alias.http"} {
		if info, err := os.Lstat(filepath.Join(dir, link)); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("the link %s was changed: %v", link, err)
		}
	}

	// A symlinked folder must not be a way out as a destination either.
	for _, folder := range []string{"escape", "escape/deeper", "sub/../escape"} {
		if path, err := a.MoveWorkspaceFile(dir, filepath.Join(dir, "a.http"), folder); err == nil {
			t.Errorf("moved through a symlink to %s", path)
		}
	}
	assertOutsideUntouched(t, outside)
	if readTestFile(t, filepath.Join(dir, "a.http")) != "A" || readTestFile(t, filepath.Join(dir, "sub", "b.http")) != "B" {
		t.Error("the workspace files changed")
	}

	// A symlinked folder that stays inside the workspace is fine.
	symlink(t, filepath.Join(dir, "sub"), filepath.Join(dir, "inner"))
	path, err := a.MoveWorkspaceFile(dir, filepath.Join(dir, "a.http"), "inner")
	if err != nil || path != filepath.Join(dir, "sub", "a.http") || readTestFile(t, path) != "A" {
		t.Errorf("move through a symlink that stays inside: %q %v", path, err)
	}
}

func TestWorkspaceReachedThroughASymlink(t *testing.T) {
	a := &App{}
	dir, _ := workspaceFixture(t, map[string]string{"a.http": "A"})
	link := filepath.Join(filepath.Dir(dir), "work-link")
	symlink(t, dir, link)
	// Paths come back in the form the caller used for the folder.
	path, err := a.RenameWorkspaceFile(link, filepath.Join(link, "a.http"), "b")
	if err != nil || path != filepath.Join(link, "b.http") || readTestFile(t, filepath.Join(dir, "b.http")) != "A" {
		t.Fatalf("%q %v", path, err)
	}
}

func TestParseGitStatus(t *testing.T) {
	porcelain := func(entries ...string) []byte { return []byte(strings.Join(entries, "\x00") + "\x00") }
	tests := []struct {
		name   string
		out    []byte
		prefix string
		want   map[string]string
	}{
		{name: "nothing", out: nil, want: map[string]string{}},
		{
			name: "every kind",
			out: porcelain(
				" M modified.http", "M  staged.http", "MM both.http", "T  type.http",
				"A  added.http", "AM added-then-edited.http", "?? new.http", "!! ignored.http",
				" D gone.http", "D  staged-gone.http", "AD added-gone.http",
				"UU conflict.http", "AA both-added.http", "DD both-deleted.http", "DU theirs.http",
			),
			want: map[string]string{
				"modified.http": "modified", "staged.http": "modified", "both.http": "modified", "type.http": "modified",
				"added.http": "added", "added-then-edited.http": "added", "new.http": "untracked",
				"gone.http": "deleted", "staged-gone.http": "deleted", "added-gone.http": "deleted",
				"conflict.http": "conflicted", "both-added.http": "conflicted", "both-deleted.http": "conflicted", "theirs.http": "conflicted",
			},
		},
		{
			name: "renames and copies carry the old path in the next field",
			out:  porcelain("R  new name.http", "old name.http", " M after.http", "RM moved/edited.http", "M  decoy.http", "C  copy.http", "source.http", "?? last.http"),
			want: map[string]string{"new name.http": "renamed", "after.http": "modified", "moved/edited.http": "renamed", "copy.http": "added", "last.http": "untracked"},
		},
		{
			name: "spaces, unicode and arrows in paths",
			out:  porcelain(" M my requests/list users.http", "??  leading space.http", "R  a -> b.http", "was -> here.http", " M caf\u00e9/\u65e5\u672c.http"),
			want: map[string]string{"my requests/list users.http": "modified", " leading space.http": "untracked", "a -> b.http": "renamed", "caf\u00e9/\u65e5\u672c.http": "modified"},
		},
		{
			name:   "paths become relative to the workspace and those outside are dropped",
			out:    porcelain(" M api/requests/users.http", "?? api/requests/deep/new.http", " M api/other.http", " M README.md", "R  api/requests/in.http", "elsewhere/out.http", "R  elsewhere/out2.http", "api/requests/was-in.http", " M api/requests-old/x.http"),
			prefix: "api/requests/",
			want:   map[string]string{"users.http": "modified", "deep/new.http": "untracked", "in.http": "renamed"},
		},
		{name: "a prefix without its slash", out: porcelain(" M api/a.http", " M apiary/b.http"), prefix: "api", want: map[string]string{"a.http": "modified"}},
		{name: "untracked folders and broken entries are skipped", out: porcelain("?? folder/", "x", "", " M", "MMnospace.http", " M ok.http"), want: map[string]string{"ok.http": "modified"}},
	}
	for _, test := range tests {
		if got := parseGitStatus(test.out, test.prefix); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s:\n got %v\nwant %v", test.name, got, test.want)
		}
	}
}

func TestWorkspaceGitStatus(t *testing.T) {
	a := &App{}
	plain := t.TempDir()
	for _, dir := range []string{plain, filepath.Join(plain, "missing"), ""} {
		if status, err := a.WorkspaceGitStatus(dir); err != nil || status == nil || len(status) != 0 {
			t.Errorf("%q outside a repository: %v %v", dir, status, err)
		}
	}

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for name, content := range map[string]string{
		"requests/edit me.http": "one", "requests/remove.http": "two", "requests/old.http": "three three three\n", "top.http": "top",
	} {
		writeTestFile(t, filepath.Join(repo, name), content)
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-q", "-m", "first")

	writeTestFile(t, filepath.Join(repo, "requests", "edit me.http"), "changed")
	writeTestFile(t, filepath.Join(repo, "requests", "new folder", "fresh.http"), "new")
	writeTestFile(t, filepath.Join(repo, "requests", "staged.http"), "staged")
	writeTestFile(t, filepath.Join(repo, "top.http"), "changed")
	if err := os.Remove(filepath.Join(repo, "requests", "remove.http")); err != nil {
		t.Fatal(err)
	}
	git("add", "requests/staged.http")
	git("mv", "requests/old.http", "requests/renamed.http")

	status, err := a.WorkspaceGitStatus(filepath.Join(repo, "requests"))
	want := map[string]string{
		"edit me.http": "modified", "new folder/fresh.http": "untracked", "staged.http": "added",
		"remove.http": "deleted", "renamed.http": "renamed",
	}
	if err != nil || !reflect.DeepEqual(status, want) {
		t.Errorf("in a subfolder of the repository:\n got %v %v\nwant %v", status, err, want)
	}

	status, err = a.WorkspaceGitStatus(repo)
	if err != nil || status["top.http"] != "modified" || status["requests/edit me.http"] != "modified" || len(status) != len(want)+1 {
		t.Errorf("at the top of the repository: %v %v", status, err)
	}
}
