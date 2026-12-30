package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"rawrequest/internal/importers"
)

// runImport converts exports from other API clients into .http files.
func runImport(opts *Options) int {
	if len(opts.Args) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: rawrequest import <file or folder>... [--dir <folder>] [--force]")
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
