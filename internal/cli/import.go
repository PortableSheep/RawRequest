package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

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
	if err := os.MkdirAll(opts.OutputDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", err)
		return 1
	}
	for _, file := range result.Files {
		path := filepath.Join(opts.OutputDir, file.Name)
		if err := writeImported(path, file.Content, opts.Force); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %s\n", err)
			return 1
		}
		fmt.Printf("%s: %d requests\n", path, len(ParseHttpFile(file.Content).Requests))
	}
	for _, w := range result.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	return 0
}

func writeImported(path, content string, force bool) error {
	mode := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		mode = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	file, err := os.OpenFile(path, mode, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s already exists; use --force to replace it", path)
	}
	if err != nil {
		return err
	}
	_, err = file.WriteString(content)
	return errors.Join(err, file.Close())
}
