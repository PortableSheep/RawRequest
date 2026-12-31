package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// skipDirs contains directory names to exclude from file discovery.
var skipDirs = map[string]bool{
	"node_modules": true,
	".git":         true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	".next":        true,
	"__pycache__":  true,
}

// DiscoverHttpFiles finds all .http files under the given root directory,
// skipping common non-source directories. Returns paths relative to root.
func DiscoverHttpFiles(root string) ([]string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}

	var files []string
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			name := info.Name()
			if skipDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(info.Name()), ".http") {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				rel = path
			}
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Strings(files)
	return files, nil
}

// ResolveFilePath resolves file against the workspace root. Paths that leave
// the workspace (including through symlinks) and files that are not .http are
// refused, so an assistant cannot be talked into touching other files.
//
// The result is for display and as a key. Open it through workspaceFiles,
// which holds the workspace boundary even if a link changes in between.
func ResolveFilePath(workspace, file string) (string, error) {
	root, rel, err := locate(workspace, file)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(rel), ".http") {
		return "", fmt.Errorf("%s is not a .http file", file)
	}
	return filepath.Join(root, rel), nil
}

// locate returns the real workspace folder and file's path within it.
func locate(workspace, file string) (root, rel string, err error) {
	if root, err = filepath.Abs(workspace); err != nil {
		return "", "", err
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	path := file
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	path = filepath.Clean(path)
	// The file may not exist yet, so resolve links on its directory.
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	} else if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("%s is a broken link", file)
	} else if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		path = filepath.Join(dir, filepath.Base(path))
	}
	rel, err = filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", "", fmt.Errorf("%s is outside the workspace %s", file, root)
	}
	return root, rel, nil
}

// workspaceFiles reads and writes only inside the workspace folder. It opens
// files relative to that folder, so a link swapped in after a path was
// checked still cannot lead outside.
type workspaceFiles string

func (w workspaceFiles) open(path string) (*os.Root, string, error) {
	dir, rel, err := locate(string(w), path)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(dir)
	return root, rel, err
}

func (w workspaceFiles) ReadFile(path string) ([]byte, error) {
	root, rel, err := w.open(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(rel)
}

func (w workspaceFiles) WriteFile(path string, data []byte, mode os.FileMode) error {
	root, rel, err := w.open(path)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.WriteFile(rel, data, mode)
}
