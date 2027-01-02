package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"rawrequest/internal/importers"
)

// runImport converts exports from other API clients into .http files.
func runImport(opts *Options) int {
	if len(opts.Args) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: rawrequest import <file or folder>... [--dir <folder>] [--force] [--sync [--dry-run]]")
		return 2
	}
	if opts.Sync {
		return runImportSync(opts, os.Stdout, os.Stderr)
	}
	if opts.DryRun {
		fmt.Fprintln(os.Stderr, "Error: --dry-run is used together with --sync")
		return 2
	}
	result, err := importers.ImportPaths(opts.Args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", err)
		return 1
	}
	if err := writeImports(opts.OutputDir, result.Files, opts.Force); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", err)
		return 1
	}
	for _, w := range result.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	return 0
}

// writeImports checks every destination before it writes the first file, so a
// conflict leaves the folder as it was.
func writeImports(dir string, files []importers.ImportedFile, force bool) error {
	seen := map[string]bool{}
	for _, file := range files {
		// Names that differ only in case are one file on macOS and Windows.
		key := strings.ToLower(file.Name)
		if seen[key] {
			return fmt.Errorf("more than one import would be written to %s; nothing was imported. Import them into separate folders with --dir", filepath.Join(dir, file.Name))
		}
		seen[key] = true
		if _, err := os.Lstat(filepath.Join(dir, file.Name)); err == nil && !force {
			return existsError(filepath.Join(dir, file.Name))
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, file := range files {
		path := filepath.Join(dir, file.Name)
		if err := writeImported(path, file.Content, force); err != nil {
			return err
		}
		fmt.Printf("%s: %d requests\n", path, len(ParseHttpFile(file.Content).Requests))
	}
	return nil
}

func existsError(path string) error {
	return fmt.Errorf("%s already exists; use --force to replace it", path)
}

// writeImported writes a file only its owner can read, because exports often
// contain credentials. Replacing swaps in a new file, so neither the old
// permissions nor a link at that path carry over.
func writeImported(path, content string, force bool) error {
	if !force {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			return existsError(path)
		}
		if err != nil {
			return err
		}
		_, err = file.WriteString(content)
		return errors.Join(err, file.Close())
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".rawrequest-import-*") // 0600
	if err != nil {
		return err
	}
	_, err = file.WriteString(content)
	if err = errors.Join(err, file.Close()); err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		_ = os.Remove(file.Name())
	}
	return err
}

// runImportSync brings the .http files of an earlier OpenAPI import up to
// date with the document, keeping everything that was edited since.
func runImportSync(opts *Options, stdout, stderr io.Writer) int {
	if len(opts.Args) != 1 {
		fmt.Fprintln(stderr, "Error: --sync takes one OpenAPI document")
		return 2
	}
	result, err := importers.SyncOpenAPI(opts.Args[0], opts.OutputDir, importers.SyncOptions{})
	if err != nil {
		fmt.Fprintf(stderr, "Error: %s\n", err)
		return 1
	}
	if !opts.DryRun {
		if err := writeSynced(opts.OutputDir, result.Files); err != nil {
			fmt.Fprintf(stderr, "Error: %s\n", err)
			return 1
		}
	}
	printSync(stdout, opts.OutputDir, result, opts.DryRun)
	for _, w := range result.Warnings {
		fmt.Fprintf(stderr, "Warning: %s\n", w)
	}
	return 0
}

func printSync(out io.Writer, dir string, result *importers.SyncResult, dryRun bool) {
	list := func(label string, changes []importers.SyncChange) {
		for _, c := range changes {
			line := fmt.Sprintf("  %-9s %s  (%s)", label, c.Operation, filepath.Join(dir, filepath.FromSlash(c.File)))
			if c.Detail != "" {
				line += "  " + c.Detail
			}
			fmt.Fprintln(out, line)
		}
	}
	list("added", result.Added)
	list("updated", result.Updated)
	list("removed", result.Removed)
	list("marked", result.Marked)
	fmt.Fprintf(out, "%d added, %d updated, %d removed in spec, %d unchanged\n",
		len(result.Added), len(result.Updated), len(result.Removed), result.Unchanged)
	if len(result.Marked) > 0 {
		fmt.Fprintf(out, "%d requests from an earlier import got a \"# @operation\" comment, so later syncs find them.\n", len(result.Marked))
	}
	switch {
	case len(result.Files) == 0:
		fmt.Fprintln(out, "Everything is up to date.")
	case dryRun:
		fmt.Fprintln(out, "Dry run: nothing was written.")
	}
}

// writeSynced checks that no file changed since the sync read it, then
// replaces each one, keeping its permissions.
func writeSynced(dir string, files []importers.SyncedFile) error {
	paths := make([]string, len(files))
	for i, file := range files {
		path := filepath.Join(dir, filepath.FromSlash(file.Name))
		current, err := os.ReadFile(path)
		switch {
		case file.Created && err == nil:
			return existsError(path)
		case file.Created && !errors.Is(err, fs.ErrNotExist), !file.Created && err != nil:
			return err
		case !file.Created && string(current) != file.Original:
			return fmt.Errorf("%s changed while it was being synced; nothing was written. Run the command again", path)
		}
		if !file.Created { // write through a link instead of replacing it
			if path, err = filepath.EvalSymlinks(path); err != nil {
				return err
			}
		}
		paths[i] = path
	}
	for i, file := range files {
		if file.Created {
			if err := os.MkdirAll(filepath.Dir(paths[i]), 0o755); err != nil {
				return err
			}
			if err := writeImported(paths[i], file.Content, false); err != nil {
				return err
			}
			continue
		}
		if err := replaceKeepingMode(paths[i], file.Content); err != nil {
			return err
		}
	}
	return nil
}

func replaceKeepingMode(path, content string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".rawrequest-sync-*")
	if err != nil {
		return err
	}
	_, err = file.WriteString(content)
	if err = errors.Join(err, file.Close()); err == nil {
		err = os.Chmod(file.Name(), info.Mode().Perm())
	}
	if err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		_ = os.Remove(file.Name())
	}
	return err
}
