package app

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"rawrequest/internal/cli"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	maxWorkspaceFiles    = 2000
	maxWorkspaceFileSize = 2 << 20
)

// WorkspaceFile is a request file in the folder shown in the sidebar.
type WorkspaceFile struct {
	Path     string             `json:"path"`
	Name     string             `json:"name"` // relative to the folder, with forward slashes
	Requests []WorkspaceRequest `json:"requests"`
}

type WorkspaceRequest struct {
	Index  int    `json:"index"`
	Name   string `json:"name"`
	Method string `json:"method"`
	URL    string `json:"url"`
	Group  string `json:"group"`
}

func (a *App) OpenFolderDialog() (string, error) {
	if t := readTestDialogs(); t != nil && t.OpenFolder != nil {
		return *t.OpenFolder, nil
	}
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Open Folder", CanCreateDirectories: true})
}

// ListWorkspace returns the request files in a folder and its subfolders.
func (a *App) ListWorkspace(dir string) ([]WorkspaceFile, error) {
	if info, err := os.Stat(dir); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, errors.New("this is not a folder")
	}
	paths, err := cli.FindHttpFiles([]string{dir})
	if err != nil && !errors.Is(err, cli.ErrNoHttpFiles) {
		return nil, err
	}
	if len(paths) > maxWorkspaceFiles {
		paths = paths[:maxWorkspaceFiles]
	}
	files := make([]WorkspaceFile, 0, len(paths))
	for _, path := range paths {
		name, err := filepath.Rel(dir, path)
		if err != nil {
			continue
		}
		files = append(files, WorkspaceFile{Path: path, Name: filepath.ToSlash(name), Requests: workspaceRequests(path)})
	}
	sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name) })
	return files, nil
}

func workspaceRequests(path string) []WorkspaceRequest {
	out := []WorkspaceRequest{}
	info, err := os.Stat(path)
	if err != nil || info.Size() > maxWorkspaceFileSize {
		return out
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for i, req := range cli.ParseHttpFile(string(content)).Requests {
		if !req.IsMock {
			out = append(out, WorkspaceRequest{Index: i, Name: cmp.Or(req.Name, req.Title), Method: req.Method, URL: req.URL, Group: req.Group})
		}
	}
	return out
}

// CreateHttpFile makes an empty request file inside a folder. The name may
// contain subfolders.
func (a *App) CreateHttpFile(dir, name string) (string, error) {
	name = strings.TrimSpace(name)
	if ext := strings.ToLower(filepath.Ext(name)); ext != ".http" && ext != ".rest" {
		name += ".http"
	}
	if !filepath.IsLocal(name) || strings.HasPrefix(filepath.Base(name), ".") {
		return "", errors.New("that is not a valid file name")
	}
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return "", errors.New("a file with that name already exists")
	}
	if err != nil {
		return "", err
	}
	_, err = file.WriteString("### New request\nGET https://example.com\n")
	return path, errors.Join(err, file.Close())
}
