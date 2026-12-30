package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceListsRequestFiles(t *testing.T) {
	a, dir := &App{}, t.TempDir()
	if files, err := a.ListWorkspace(dir); err != nil || files == nil || len(files) != 0 {
		t.Fatalf("empty folder: %v %v", files, err)
	}
	for name, content := range map[string]string{
		"b.http":   "### One\nGET https://x.test/1\n\n### Mock\n@mock\nGET /m\n\n### Two\n@group Users\nPOST https://x.test/2\n",
		"A/c.rest": "", "notes.txt": "GET x", ".git/d.http": "GET x", "node_modules/e.http": "GET x",
	} {
		path := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := a.ListWorkspace(dir)
	if err != nil || len(files) != 2 || files[0].Name != "A/c.rest" || files[1].Name != "b.http" {
		t.Fatalf("files: %+v %v", files, err)
	}
	requests := files[1].Requests
	if len(requests) != 2 || requests[1].Index != 2 || requests[1].Group != "Users" || requests[1].Method != "POST" {
		t.Errorf("requests: %+v", requests)
	}
	if _, err := a.ListWorkspace(filepath.Join(dir, "b.http")); err == nil {
		t.Error("a file is not a workspace")
	}
}

func TestCreateHttpFileStaysInsideTheFolder(t *testing.T) {
	a, dir := &App{}, t.TempDir()
	path, err := a.CreateHttpFile(dir, " users/list ")
	if err != nil || path != filepath.Join(dir, "users", "list.http") {
		t.Fatalf("%q %v", path, err)
	}
	for _, name := range []string{"users/list.http", "../out", "/tmp/out", "", ".hidden"} {
		if path, err := a.CreateHttpFile(dir, name); err == nil {
			t.Errorf("%q created %s", name, path)
		}
	}
}
