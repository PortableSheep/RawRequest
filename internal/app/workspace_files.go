package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"time"
)

const (
	workspaceTrashDir   = ".rawrequest-trash"
	maxWorkspaceFolders = 2000
	gitStatusTimeout    = 3 * time.Second
)

// A workspaceEntry is a path that was checked to be inside the folder.
type workspaceEntry struct {
	root string // the folder, with symlinks resolved
	real string // the path, with the symlinks in its parent folders resolved
	rel  string // real, relative to root
	dir  string // the folder as the caller named it
}

// shown is the path in the form ListWorkspace reports it.
func (e workspaceEntry) shown() string { return filepath.Join(e.dir, e.rel) }

func (e workspaceEntry) sibling(name string) workspaceEntry {
	next := e
	next.real = filepath.Join(filepath.Dir(e.real), name)
	next.rel = filepath.Join(filepath.Dir(e.rel), name)
	return next
}

func isRequestFileName(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".http" || ext == ".rest"
}

// hiddenWorkspaceDir reports folders that ListWorkspace does not look into.
func hiddenWorkspaceDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules" || strings.HasSuffix(name, ".responses")
}

func workspaceRoot(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("no folder is open")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(root); err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", errors.New("this is not a folder")
	}
	return root, nil
}

// insideWorkspace returns real relative to root, or false when it is not below it.
func insideWorkspace(root, real string) (string, bool) {
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", false
	}
	return rel, true
}

// workspaceFile checks that path is a request file inside dir. The path may be
// absolute or relative to dir. Symlinks are resolved before the check, and a
// symlink is never accepted as the file itself.
func workspaceFile(dir, path string) (workspaceEntry, error) {
	outside := errors.New("that file is not in this folder")
	root, err := workspaceRoot(dir)
	if err != nil {
		return workspaceEntry{}, err
	}
	if strings.TrimSpace(path) == "" || strings.ContainsRune(path, 0) {
		return workspaceEntry{}, errors.New("no file was given")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return workspaceEntry{}, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return workspaceEntry{}, errors.New("that file no longer exists")
		}
		return workspaceEntry{}, err
	}
	real := filepath.Join(parent, filepath.Base(abs))
	rel, ok := insideWorkspace(root, real)
	if !ok {
		return workspaceEntry{}, outside
	}
	info, err := os.Lstat(real)
	if errors.Is(err, fs.ErrNotExist) {
		return workspaceEntry{}, errors.New("that file no longer exists")
	}
	if err != nil {
		return workspaceEntry{}, err
	}
	switch {
	case info.IsDir():
		return workspaceEntry{}, errors.New("that is a folder, not a request file")
	case !info.Mode().IsRegular():
		return workspaceEntry{}, errors.New("links and special files cannot be changed here")
	case !isRequestFileName(real):
		return workspaceEntry{}, errors.New("only .http and .rest files can be changed here")
	}
	return workspaceEntry{root: root, real: real, rel: rel, dir: dir}, nil
}

// workspaceFolderParts splits a folder path relative to the workspace and
// rejects anything that leaves it or that the sidebar would not show.
func workspaceFolderParts(folder string) ([]string, error) {
	folder = strings.TrimSpace(strings.ReplaceAll(folder, "\\", "/"))
	if folder == "" || folder == "." {
		return nil, nil
	}
	if strings.HasPrefix(folder, "/") || strings.ContainsRune(folder, 0) || !filepath.IsLocal(filepath.FromSlash(folder)) {
		return nil, errors.New("that is not a valid folder name")
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(filepath.FromSlash(folder))), "/")
	for _, part := range parts {
		if part != strings.TrimSpace(part) || part == "" || hiddenWorkspaceDir(part) {
			return nil, fmt.Errorf("%q cannot be used as a folder name", part)
		}
	}
	return parts, nil
}

// ensureWorkspaceDir walks into root one folder at a time, making the missing
// ones. A symlink on the way is followed only when it stays inside root.
func ensureWorkspaceDir(root string, parts []string) (string, error) {
	current := root
	for _, part := range parts {
		next := filepath.Join(current, part)
		info, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) {
			if err := os.Mkdir(next, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				return "", err
			}
			current = next
			continue
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			if next, err = filepath.EvalSymlinks(next); err != nil {
				return "", err
			}
			if _, ok := insideWorkspace(root, next); !ok {
				return "", errors.New("that folder is outside this folder")
			}
			if info, err = os.Stat(next); err != nil {
				return "", err
			}
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%q is a file, not a folder", part)
		}
		current = next
	}
	return current, nil
}

// moveNoReplace renames a file and fails when the destination exists.
func moveNoReplace(src, dst string) error {
	exists := errors.New("a file with that name already exists")
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if dstInfo, err := os.Lstat(dst); err == nil {
		// On a case-insensitive disk, a.http and A.http are one file.
		if os.SameFile(srcInfo, dstInfo) && src != dst && strings.EqualFold(filepath.Base(src), filepath.Base(dst)) && filepath.Dir(src) == filepath.Dir(dst) {
			return os.Rename(src, dst)
		}
		return exists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// A hard link cannot replace a file, so nothing made in the meantime is lost.
	if err := os.Link(src, dst); err == nil {
		if err := os.Remove(src); err != nil {
			_ = os.Remove(dst)
			return err
		}
		return nil
	} else if errors.Is(err, fs.ErrExist) {
		return exists
	}
	// Not every disk has hard links.
	if _, err := os.Lstat(dst); err == nil {
		return exists
	}
	return os.Rename(src, dst)
}

// moveResponses keeps the saved responses next to their request file. They
// stay behind when another file shares them or the new place is taken.
func moveResponses(from, to string) {
	stem := func(p string) string { return strings.TrimSuffix(p, filepath.Ext(p)) }
	src, dst := stem(from)+".responses", stem(to)+".responses"
	if src == dst {
		return
	}
	if info, err := os.Lstat(src); err != nil || !info.IsDir() {
		return
	}
	for _, ext := range []string{".http", ".rest"} {
		if _, err := os.Lstat(stem(from) + ext); err == nil {
			return
		}
	}
	if _, err := os.Lstat(dst); err == nil {
		return
	}
	_ = os.Rename(src, dst)
}

func validRequestFileName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && !strings.HasPrefix(name, ".") &&
		!strings.ContainsAny(name, "/\\\x00") && filepath.IsLocal(name) && name == filepath.Base(name) && isRequestFileName(name)
}

// RenameWorkspaceFile gives a request file a new name in the same folder and
// returns its new path. A name without an extension keeps the old one.
func (a *App) RenameWorkspaceFile(dir, path, newName string) (string, error) {
	file, err := workspaceFile(dir, path)
	if err != nil {
		return "", err
	}
	newName = strings.TrimSpace(newName)
	if newName != "" && !isRequestFileName(newName) {
		newName += filepath.Ext(file.real)
	}
	if !validRequestFileName(newName) {
		return "", errors.New("that is not a valid file name")
	}
	target := file.sibling(newName)
	if target.real == file.real {
		return file.shown(), nil
	}
	if err := moveNoReplace(file.real, target.real); err != nil {
		return "", err
	}
	moveResponses(file.real, target.real)
	return target.shown(), nil
}

// MoveWorkspaceFile moves a request file into another folder of the workspace,
// making the folder when needed, and returns its new path. An empty folder
// name is the top of the workspace.
func (a *App) MoveWorkspaceFile(dir, path, newRelativeFolder string) (string, error) {
	file, err := workspaceFile(dir, path)
	if err != nil {
		return "", err
	}
	parts, err := workspaceFolderParts(newRelativeFolder)
	if err != nil {
		return "", err
	}
	folder, err := ensureWorkspaceDir(file.root, parts)
	if err != nil {
		return "", err
	}
	target := filepath.Join(folder, filepath.Base(file.real))
	rel, ok := insideWorkspace(file.root, target)
	if !ok {
		return "", errors.New("that folder is outside this folder")
	}
	if target == file.real {
		return file.shown(), nil
	}
	if err := moveNoReplace(file.real, target); err != nil {
		return "", err
	}
	moveResponses(file.real, target)
	return filepath.Join(dir, rel), nil
}

// DuplicateWorkspaceFile copies a request file next to itself as "name copy"
// and returns the path of the copy.
func (a *App) DuplicateWorkspaceFile(dir, path string) (string, error) {
	file, err := workspaceFile(dir, path)
	if err != nil {
		return "", err
	}
	base := filepath.Base(file.real)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for n := 1; n <= 1000; n++ {
		name := stem + " copy" + ext
		if n > 1 {
			name = fmt.Sprintf("%s copy %d%s", stem, n, ext)
		}
		target := file.sibling(name)
		out, err := os.OpenFile(target.real, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := copyInto(out, file.real); err != nil {
			_ = os.Remove(target.real)
			return "", err
		}
		return target.shown(), nil
	}
	return "", errors.New("there are too many copies of this file")
}

func copyInto(out *os.File, src string) error {
	in, err := os.Open(src)
	if err != nil {
		return errors.Join(err, out.Close())
	}
	defer in.Close()
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// DeleteWorkspaceFile moves a request file to the trash and returns where it
// went, so that a mistake can be undone. On macOS that is ~/.Trash; elsewhere,
// or when the trash is on another disk, it is .rawrequest-trash in the folder.
func (a *App) DeleteWorkspaceFile(dir, path string) (string, error) {
	file, err := workspaceFile(dir, path)
	if err != nil {
		return "", err
	}
	if goruntime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil {
			if trashed, err := moveIntoTrash(file.real, filepath.Join(home, ".Trash"), false); err == nil {
				return trashed, nil
			}
		}
	}
	return moveIntoTrash(file.real, filepath.Join(file.root, workspaceTrashDir), true)
}

// moveIntoTrash moves a file into a trash folder under a name that is free.
func moveIntoTrash(src, trash string, create bool) (string, error) {
	if create {
		if err := os.MkdirAll(trash, 0o755); err != nil {
			return "", err
		}
		// Keeps deleted requests out of commits.
		ignore := filepath.Join(trash, ".gitignore")
		if _, err := os.Lstat(ignore); errors.Is(err, fs.ErrNotExist) {
			_ = os.WriteFile(ignore, []byte("*\n"), 0o644)
		}
	}
	if info, err := os.Stat(trash); err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", errors.New("the trash is not a folder")
	}
	base := filepath.Base(src)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for n := 1; n <= 1000; n++ {
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s %d%s", stem, n, ext)
		}
		target := filepath.Join(trash, name)
		if _, err := os.Lstat(target); err == nil {
			continue
		}
		err := moveNoReplace(src, target)
		if err == nil {
			return target, nil
		}
		if _, statErr := os.Lstat(target); statErr == nil {
			continue // taken in the meantime
		}
		return "", err
	}
	return "", errors.New("the trash is full of files with this name")
}

// CreateWorkspaceFolder makes a folder inside the workspace and returns its
// path. The name may contain subfolders.
func (a *App) CreateWorkspaceFolder(dir, name string) (string, error) {
	root, err := workspaceRoot(dir)
	if err != nil {
		return "", err
	}
	parts, err := workspaceFolderParts(name)
	if err != nil {
		return "", err
	}
	if len(parts) == 0 {
		return "", errors.New("that is not a valid folder name")
	}
	parent, err := ensureWorkspaceDir(root, parts[:len(parts)-1])
	if err != nil {
		return "", err
	}
	target := filepath.Join(parent, parts[len(parts)-1])
	rel, ok := insideWorkspace(root, target)
	if !ok {
		return "", errors.New("that folder is outside this folder")
	}
	if err := os.Mkdir(target, 0o755); errors.Is(err, fs.ErrExist) {
		return "", errors.New("something with that name already exists")
	} else if err != nil {
		return "", err
	}
	return filepath.Join(dir, rel), nil
}

// ListWorkspaceFolders returns the folders of the workspace, relative to it
// and with forward slashes, including those without request files.
func (a *App) ListWorkspaceFolders(dir string) ([]string, error) {
	root, err := workspaceRoot(dir)
	if err != nil {
		return nil, err
	}
	folders := []string{}
	err = filepath.WalkDir(root, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil // a folder that cannot be read is left out
		}
		if !entry.IsDir() || p == root {
			return nil
		}
		if hiddenWorkspaceDir(entry.Name()) {
			return filepath.SkipDir
		}
		if len(folders) >= maxWorkspaceFolders {
			return filepath.SkipAll
		}
		if rel, err := filepath.Rel(root, p); err == nil {
			folders = append(folders, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(folders, func(i, j int) bool { return strings.ToLower(folders[i]) < strings.ToLower(folders[j]) })
	return folders, nil
}

// WorkspaceGitStatus maps the changed files of the workspace, relative to it
// and with forward slashes, to modified, added, untracked, deleted, renamed or
// conflicted. It is empty when the folder is not in a git repository or git
// is not installed.
func (a *App) WorkspaceGitStatus(dir string) (map[string]string, error) {
	empty := map[string]string{}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return empty, nil
	}
	if _, err := exec.LookPath("git"); err != nil {
		return empty, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitStatusTimeout)
	defer cancel()
	// The prefix is where dir lies below the top of the repository.
	prefix, err := runGit(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return empty, nil
	}
	out, err := runGit(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		return empty, nil
	}
	return parseGitStatus(out, strings.TrimRight(string(prefix), "\r\n")), nil
}

func runGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	// A repository must not be able to make a status check run its own
	// program, and a check in the background must not hold the index lock.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	cmd.Stderr = io.Discard
	hideCommandWindow(cmd)
	return cmd.Output()
}

// parseGitStatus reads `git status --porcelain=v1 -z`. Its paths are relative
// to the top of the repository; prefix is the workspace's place below that
// ("" or "sub/dir/"), and paths outside the workspace are dropped.
func parseGitStatus(out []byte, prefix string) map[string]string {
	result := map[string]string{}
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		entry := string(fields[i])
		if len(entry) < 4 || entry[2] != ' ' {
			continue
		}
		x, y, path := entry[0], entry[1], entry[3:]
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++ // the next field is the path it was renamed or copied from
		}
		status := gitStatusName(x, y)
		if status == "" || !strings.HasPrefix(path, prefix) {
			continue
		}
		if rel := strings.TrimPrefix(path, prefix); rel != "" && !strings.HasSuffix(rel, "/") {
			result[rel] = status
		}
	}
	return result
}

func gitStatusName(x, y byte) string {
	has := func(c byte) bool { return x == c || y == c }
	switch {
	case x == '!':
		return ""
	case x == '?':
		return "untracked"
	case has('U'), x == 'A' && y == 'A', x == 'D' && y == 'D':
		return "conflicted"
	case has('D'):
		return "deleted"
	case has('R'):
		return "renamed"
	case has('A'), has('C'):
		return "added"
	default:
		return "modified"
	}
}
