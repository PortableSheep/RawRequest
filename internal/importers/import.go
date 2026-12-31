package importers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DetectFormat names the format of a file or folder: "postman",
// "postman-env", "insomnia", "openapi" or "bruno".
func DetectFormat(path string) (string, error) {
	format, _, err := detect(path)
	return format, err
}

func detect(path string) (format string, data []byte, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", nil, fmt.Errorf("cannot access path: %w", err)
	}
	if info.IsDir() {
		if isBrunoFolder(path) {
			return "bruno", nil, nil
		}
		return "", nil, errors.New("this folder is not a Bruno collection (no .bru files or opencollection.yml)")
	}
	if data, err = os.ReadFile(path); err != nil {
		return "", nil, fmt.Errorf("cannot read file: %w", err)
	}
	root, err := decode(data)
	if err != nil {
		return "", nil, fmt.Errorf("this file is not valid JSON or YAML: %w", err)
	}
	switch {
	case root["openapi"] != nil || root["swagger"] != nil:
		return "openapi", data, nil
	case root.str("_type") == "export" || strings.Contains(root.str("type"), "insomnia"):
		return "insomnia", data, nil
	case root["info"] != nil && root["item"] != nil:
		return "postman", data, nil
	case root["values"] != nil:
		return "postman-env", data, nil
	case root["collection"] != nil && root.obj("collection")["item"] != nil:
		return "", nil, errors.New("this Postman file comes from the API; export the collection from the Postman app instead")
	}
	return "", nil, errors.New("unrecognized format: expected a Postman, Insomnia, Bruno or OpenAPI export")
}

func isBrunoFolder(dir string) bool {
	for _, pattern := range []string{"*.bru", "bruno.json", "opencollection.yml", "*/*.bru"} {
		if found, _ := filepath.Glob(filepath.Join(dir, pattern)); len(found) > 0 {
			return true
		}
	}
	return false
}

// ImportFromPath detects the format of one export and converts it.
func ImportFromPath(path string) (*ImportResult, error) { return ImportPaths([]string{path}) }

// ImportPaths converts exports selected together. Postman environments and
// globals are merged into the collections they were selected with.
func ImportPaths(paths []string) (*ImportResult, error) {
	var docs, environments []*document
	out := &ImportResult{}
	for _, path := range paths {
		format, data, err := detect(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		if format == "bruno" {
			result, err := ImportBrunoCollection(path)
			if err != nil {
				return nil, err
			}
			out.Files = append(out.Files, result.Files...)
			out.Warnings = append(out.Warnings, result.Warnings...)
			continue
		}
		var doc *document
		switch format {
		case "postman":
			doc, err = readPostman(data)
		case "postman-env":
			if doc, err = readPostmanEnvironment(data); err == nil {
				environments = append(environments, doc)
				continue
			}
		default:
			root, _ := decode(data)
			if format == "insomnia" {
				doc = readInsomnia(root)
			} else {
				doc = readOpenAPI(root)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		docs = append(docs, doc)
	}
	if len(docs) == 0 && len(environments) > 0 {
		docs, environments = environments[:1], environments[1:]
	}
	for i, doc := range docs {
		for _, env := range environments {
			doc.addVars(env.Vars)
			doc.Envs = append(doc.Envs, env.Envs...)
			if i == 0 {
				doc.warnings = append(doc.warnings, env.warnings...)
			}
		}
		result := doc.result()
		out.Files = append(out.Files, result.Files...)
		out.Warnings = append(out.Warnings, result.Warnings...)
	}
	return out, nil
}
