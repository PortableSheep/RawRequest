package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	rc "rawrequest/internal/requestchain"
	tpl "rawrequest/internal/templating"
)

// LintOptions says what Lint may assume about a file's surroundings.
type LintOptions struct {
	File string
	// Workspace holds the environment files around File, if any.
	Workspace *WorkspaceEnv
	// Environment limits "unknown variable" to one environment. Empty accepts
	// a name defined in any of them.
	Environment string
	// Known are further variable names that will have values (-V, data rows).
	Known []string
	// SyntaxOnly leaves out the checks an editor already makes as you type:
	// duplicate names, @depends targets and unknown variables.
	SyntaxOnly bool
}

// Lint returns everything wrong or doubtful in a .http file, in file order.
func Lint(content string, opts LintOptions) []Diagnostic {
	parsed := ParseHttpFile(content)
	out := append([]Diagnostic(nil), parsed.Diagnostics...)
	if !opts.SyntaxOnly {
		lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
		at := func(line int, severity, code, message string) {
			if line >= 1 && line <= len(lines) {
				out = append(out, lineDiagnostic(lines[line-1], line, severity, code, message))
			}
		}
		lintNames(parsed, at)
		lintDepends(parsed, at)
		out = append(out, lintVariables(parsed, lines, opts)...)
		if opts.Workspace != nil {
			for _, problem := range opts.Workspace.Problem {
				out = append(out, Diagnostic{Line: 1, Column: 1, EndLine: 1, EndColumn: 2, Severity: SeverityWarning, Code: "env-file", Message: problem})
			}
		}
	}
	for i := range out {
		out[i].File = opts.File
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Column < out[j].Column
	})
	return out
}

func lintNames(parsed *ParsedHttpFile, at func(int, string, string, string)) {
	first := map[string]int{}
	for _, req := range parsed.Requests {
		key := strings.ToLower(req.Name)
		if key == "" {
			continue
		}
		if line, seen := first[key]; seen {
			at(req.NameLine, SeverityWarning, "duplicate-name", fmt.Sprintf("Another request is already named %q (line %d); @depends and -n will use the first", req.Name, line))
		} else {
			first[key] = req.NameLine
		}
	}
}

func lintDepends(parsed *ParsedHttpFile, at func(int, string, string, string)) {
	refs := make([]rc.ChainRef, len(parsed.Requests))
	for i, req := range parsed.Requests {
		refs[i] = rc.ChainRef{Name: req.Name, Depends: req.Depends}
	}
	for i, req := range parsed.Requests {
		for _, dep := range rc.DependenciesOf(refs, i) {
			if dep.Index < 0 && !isExternalRef(dep.Name) {
				at(req.DependsLine, SeverityError, "unknown-depends", fmt.Sprintf("No request in this file is named %q; for one in another file write its path, as in ./login.http#%s", dep.Name, dep.Name))
			}
		}
		if req.Depends == "" {
			continue
		}
		if _, err := rc.ResolveOrder(refs, []int{i}); err != nil {
			at(req.DependsLine, SeverityError, "depends-cycle", "This @depends leads back to the same request")
		}
	}
}

// Names given a value by a script, in any of the script dialects understood.
var scriptAssigns = regexp.MustCompile(`(?:setVar|setEnvVar|setGlobalVar|\.set)\(\s*['"` + "`" + `]([\w.-]+)['"` + "`" + `]`)

var placeholder = regexp.MustCompile(`\{\{\s*([^{}\r\n]+?)\s*\}\}`)

func lintVariables(parsed *ParsedHttpFile, lines []string, opts LintOptions) []Diagnostic {
	known := map[string]bool{}
	merged := parsed
	if opts.Workspace != nil {
		merged = opts.Workspace.MergeInto(parsed)
	}
	for k := range merged.Variables {
		known[k] = true
	}
	for env, vars := range merged.Environments {
		if opts.Environment == "" || env == opts.Environment {
			for k := range vars {
				known[k] = true
			}
		}
	}
	for _, k := range opts.Known {
		known[k] = true
	}
	names := map[string]bool{}
	for _, req := range parsed.Requests {
		names[req.Name] = req.Name != ""
		for _, m := range scriptAssigns.FindAllStringSubmatch(req.PreScript+"\n"+req.PostScript, -1) {
			known[m[1]] = true
		}
	}

	// A request in another file that this one depends on may set variables too.
	for _, req := range parsed.Requests {
		for _, dep := range strings.Split(req.Depends, ",") {
			path, _, ok := strings.Cut(strings.TrimSpace(dep), "#")
			if !ok || opts.File == "" {
				continue
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(filepath.Dir(opts.File), path)
			}
			if other, err := os.ReadFile(path); err == nil {
				for _, m := range scriptAssigns.FindAllStringSubmatch(string(other), -1) {
					known[m[1]] = true
				}
			}
		}
	}

	var out []Diagnostic
	for _, req := range parsed.Requests {
		if req.IsMock || req.Line == 0 {
			continue // a mock's {{id}} is a path parameter
		}
		imported := map[string]bool{}
		for _, dep := range strings.Split(req.Depends, ",") {
			if _, name, ok := strings.Cut(strings.TrimSpace(dep), "#"); ok {
				imported[strings.TrimSpace(name)] = true
			}
		}
		first := req.Line
		for _, l := range []int{req.NameLine, req.DependsLine} {
			if l > 0 && l < first {
				first = l
			}
		}
		for line := first; line <= req.EndLine && line <= len(lines); line++ {
			if inScript(req, line) {
				continue
			}
			text := lines[line-1]
			if t := strings.TrimSpace(text); line != req.Line && isComment(t) && !commentedName.MatchString(t) {
				continue
			}
			for _, m := range placeholder.FindAllStringSubmatchIndex(text, -1) {
				expr := text[m[2]:m[3]]
				if variableKnown(expr, known, names, imported) {
					continue
				}
				out = append(out, Diagnostic{
					Line: line, Column: m[0] + 1, EndLine: line, EndColumn: m[1] + 1,
					Severity: SeverityWarning, Code: "unknown-variable",
					Message: fmt.Sprintf("Nothing defines {{%s}}; unless an earlier response or -V provides it, this request will not be sent", expr),
				})
			}
		}
	}
	return out
}

func inScript(req Request, line int) bool {
	for _, span := range req.ScriptLines {
		if line >= span[0] && line <= span[1] {
			return true
		}
	}
	return false
}

func variableKnown(expr string, known, names, imported map[string]bool) bool {
	switch {
	case strings.HasPrefix(expr, "$"), strings.HasPrefix(expr, "secret:"), strings.HasPrefix(expr, "env."):
		return true
	case known[expr], known[strings.TrimPrefix(expr, "variables.")]:
		return true
	}
	if name, _, ok := strings.Cut(expr, ".response."); ok {
		return names[name] || imported[name] || regexp.MustCompile(`^request\d+$`).MatchString(name)
	}
	return tpl.ResolveDynamic("{{"+expr+"}}") != "{{"+expr+"}}"
}

// runLint implements "rawrequest lint".
func runLint(opts *Options) int {
	paths := opts.Args
	if len(paths) == 0 {
		paths = []string{opts.File}
	}
	files, err := FindHttpFiles(paths)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", err)
		return 2
	}
	known := make([]string, 0, len(opts.Variables))
	for k := range opts.Variables {
		known = append(known, k)
	}
	all := []Diagnostic{}
	errors := 0
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %s\n", err)
			return 2
		}
		env := opts.Environment
		if !opts.EnvironmentSet {
			env = ""
		}
		for _, d := range Lint(string(content), LintOptions{File: file, Workspace: LoadWorkspaceEnv(file, opts.Root, nil), Environment: env, Known: known}) {
			all = append(all, d)
			if d.Severity == SeverityError {
				errors++
			}
		}
	}
	if opts.JSON || opts.Output == OutputJSON {
		data, _ := json.MarshalIndent(all, "", "  ")
		fmt.Println(string(data))
	} else {
		for _, d := range all {
			fmt.Printf("%s:%d:%d: %s: %s\n", d.File, d.Line, d.Column, d.Severity, d.Message)
		}
		if opts.Output != OutputQuiet {
			fmt.Fprintf(os.Stderr, "%d file(s) checked: %d error(s), %d warning(s)\n", len(files), errors, len(all)-errors)
		}
	}
	if errors > 0 || opts.Strict && len(all) > 0 {
		return 1
	}
	return 0
}
