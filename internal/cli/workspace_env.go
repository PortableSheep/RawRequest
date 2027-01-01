package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Files that hold variables for every request file in their folder and the
// folders below it. Within one folder, later names override earlier ones.
const (
	DotEnvFile        = ".env"
	DotEnvLocalFile   = ".env.local"
	SharedEnvHTTPFile = "_env.http"
	EnvJSONFile       = "http-client.env.json"         // JetBrains HTTP Client
	PrivateEnvFile    = "http-client.private.env.json" // not meant for version control
)

// WorkspaceEnvFiles lists those names in the order they are applied.
var WorkspaceEnvFiles = []string{DotEnvFile, DotEnvLocalFile, SharedEnvHTTPFile, EnvJSONFile, PrivateEnvFile}

// sharedEnvKey holds variables for every environment in a JSON file, as in
// the VS Code REST Client.
const sharedEnvKey = "$shared"

// maxEnvDepth bounds the walk from a request file up to the workspace root.
const maxEnvDepth = 32

// WorkspaceEnv is what the environment files around a request file define.
type WorkspaceEnv struct {
	Environments map[string]map[string]string `json:"environments"`
	Variables    map[string]string            `json:"variables"` // for every environment
	// Private names the values read from PrivateEnvFile: "env\x00key".
	Private map[string]bool `json:"-"`
	Files   []string        `json:"files"`    // the files that were read, outermost first
	Problem []string        `json:"problems"` // files that could not be understood
}

func newWorkspaceEnv() *WorkspaceEnv {
	return &WorkspaceEnv{
		Environments: map[string]map[string]string{},
		Variables:    map[string]string{},
		Private:      map[string]bool{},
		Files:        []string{},
		Problem:      []string{},
	}
}

// LoadWorkspaceEnv reads the environment files that apply to file: those in
// root, then in each folder down to the one holding file, so that nearer
// files win. With no root, the enclosing git repository is used, or failing
// that only the file's own folder. read defaults to os.ReadFile.
func LoadWorkspaceEnv(file, root string, read func(string) ([]byte, error)) *WorkspaceEnv {
	ws := newWorkspaceEnv()
	if file == "" {
		return ws
	}
	if read == nil {
		read = os.ReadFile
	}
	for _, dir := range envDirs(filepath.Dir(file), root) {
		for _, name := range WorkspaceEnvFiles {
			path := filepath.Join(dir, name)
			data, err := read(path)
			if err != nil {
				continue // absent, or outside what this caller may read
			}
			ws.Files = append(ws.Files, path)
			if err := ws.apply(name, data); err != nil {
				ws.Problem = append(ws.Problem, fmt.Sprintf("%s: %s", path, err))
			}
		}
	}
	return ws
}

// envDirs returns the folders to search, outermost first.
func envDirs(dir, root string) []string {
	dir = absClean(dir)
	if root != "" {
		root = absClean(root)
		if rel, err := filepath.Rel(root, dir); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			root = "" // the file is not inside root
		}
	}
	dirs := []string{dir}
	for cur, depth := dir, 0; depth < maxEnvDepth; depth++ {
		if root != "" && cur == root {
			return reversed(dirs)
		}
		if root == "" {
			if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
				return reversed(dirs)
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
		dirs = append(dirs, cur)
	}
	return dirs[:1] // no boundary found: stay in the file's own folder
}

func absClean(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return filepath.Clean(path)
}

func reversed(in []string) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[len(in)-1-i] = v
	}
	return out
}

func (ws *WorkspaceEnv) apply(name string, data []byte) error {
	switch name {
	case DotEnvFile, DotEnvLocalFile:
		for k, v := range parseDotEnv(string(data)) {
			ws.Variables[k] = v
		}
	case SharedEnvHTTPFile:
		parsed := ParseHttpFile(string(data))
		for k, v := range parsed.Variables {
			ws.Variables[k] = v
		}
		for env, vars := range parsed.Environments {
			for k, v := range vars {
				ws.set(env, k, v, false)
			}
		}
	default:
		return ws.applyJSON(data, name == PrivateEnvFile)
	}
	return nil
}

func (ws *WorkspaceEnv) set(env, key, value string, private bool) {
	if ws.Environments[env] == nil {
		ws.Environments[env] = map[string]string{}
	}
	ws.Environments[env][key] = value
	if private {
		ws.Private[env+"\x00"+key] = true
	} else {
		delete(ws.Private, env+"\x00"+key)
	}
}

func (ws *WorkspaceEnv) applyJSON(data []byte, private bool) error {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("not a JSON object of environments (%s)", jsonErrorText(err))
	}
	for env, raw := range doc {
		var vars map[string]json.RawMessage
		if err := json.Unmarshal(raw, &vars); err != nil {
			return fmt.Errorf("environment %q is not an object", env)
		}
		for key, rawValue := range vars {
			// JetBrains keeps TLS and OAuth settings here; they are not variables.
			if key == "SSLConfiguration" || key == "Security" {
				continue
			}
			value, ok := envValue(rawValue)
			if !ok {
				continue
			}
			if env == sharedEnvKey {
				ws.Variables[key] = value
				if private {
					ws.Private[sharedEnvKey+"\x00"+key] = true
				}
			} else {
				ws.set(env, key, value, private)
			}
		}
	}
	return nil
}

// envValue turns a JSON value into variable text. Strings are used as they
// are, null is no value, and everything else keeps its JSON spelling.
func envValue(raw json.RawMessage) (string, bool) {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return "", false
	}
	if text[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return "", false
		}
		return s, true
	}
	return text, true
}

func jsonErrorText(err error) string {
	if syn, ok := err.(*json.SyntaxError); ok {
		return "syntax error at byte " + strconv.FormatInt(syn.Offset, 10)
	}
	return err.Error()
}

// parseDotEnv reads KEY=value lines. Quotes around a value are removed,
// "export " is allowed, and a # starts a comment outside quotes.
func parseDotEnv(content string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" || strings.ContainsAny(key, " \t\"'") {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
			if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
				quoted := value[1 : end+1]
				if value[0] == '"' {
					quoted = strings.NewReplacer(`\n`, "\n", `\t`, "\t", `\"`, `"`, `\\`, `\`).Replace(quoted)
				}
				out[key] = quoted
				continue
			}
		}
		if i := strings.Index(value, " #"); i >= 0 {
			value = strings.TrimSpace(value[:i])
		}
		out[key] = value
	}
	return out
}

// EnvironmentNames lists the environments in name order.
func (ws *WorkspaceEnv) EnvironmentNames() []string {
	names := make([]string, 0, len(ws.Environments))
	for name := range ws.Environments {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Masked returns a copy safe to show: private values are replaced, so they
// can be named and completed in an editor without being displayed.
func (ws *WorkspaceEnv) Masked() *WorkspaceEnv {
	out := newWorkspaceEnv()
	out.Files = append(out.Files, ws.Files...)
	out.Problem = append(out.Problem, ws.Problem...)
	for k, v := range ws.Variables {
		if ws.Private[sharedEnvKey+"\x00"+k] {
			v = redactedText
		}
		out.Variables[k] = v
	}
	for env, vars := range ws.Environments {
		out.Environments[env] = make(map[string]string, len(vars))
		for k, v := range vars {
			if ws.Private[env+"\x00"+k] {
				v = redactedText
			}
			out.Environments[env][k] = v
		}
	}
	return out
}

// MergeInto returns parsed with the workspace's environments and variables
// underneath its own: what a file defines itself always wins.
func (ws *WorkspaceEnv) MergeInto(parsed *ParsedHttpFile) *ParsedHttpFile {
	merged := *parsed
	merged.Variables = make(map[string]string, len(ws.Variables)+len(parsed.Variables))
	for k, v := range ws.Variables {
		merged.Variables[k] = v
	}
	for k, v := range parsed.Variables {
		merged.Variables[k] = v
	}
	merged.Environments = make(map[string]map[string]string, len(ws.Environments)+len(parsed.Environments))
	for _, source := range []map[string]map[string]string{ws.Environments, parsed.Environments} {
		for env, vars := range source {
			if merged.Environments[env] == nil {
				merged.Environments[env] = make(map[string]string, len(vars))
			}
			for k, v := range vars {
				merged.Environments[env][k] = v
			}
		}
	}
	return &merged
}

// UseWorkspace loads the environment files around the runner's file, and
// remembers where to look so requests it depends on in other files get
// theirs. root and read are as for LoadWorkspaceEnv.
func (r *Runner) UseWorkspace(root string, read func(string) ([]byte, error)) *WorkspaceEnv {
	r.wsRoot, r.wsRead = root, read
	ws := LoadWorkspaceEnv(r.secretFile, root, read)
	r.LoadWorkspace(ws)
	return ws
}

// LoadWorkspace adds the environment files around the runner's file. Call it
// after LoadFile. Values from the private file are treated as secrets: they
// are removed from output that may be shared.
func (r *Runner) LoadWorkspace(ws *WorkspaceEnv) {
	if ws == nil {
		return
	}
	merged := ws.MergeInto(&ParsedHttpFile{Variables: r.fileVars, Environments: r.envProfiles})
	own := r.envProfiles
	r.fileVars, r.envProfiles = merged.Variables, merged.Environments
	r.envVars = r.envProfiles[r.environment]
	for key := range ws.Private {
		env, name, _ := strings.Cut(key, "\x00")
		if env == sharedEnvKey {
			if r.fileVars[name] == ws.Variables[name] {
				r.hide(ws.Variables[name])
			}
			continue
		}
		if _, overridden := own[env][name]; !overridden {
			r.hide(ws.Environments[env][name])
		}
	}
}

// hide redacts a private value. Short ones ("true", a port) are left alone:
// removing them everywhere would garble unrelated output.
func (r *Runner) hide(value string) {
	if len(value) >= 8 {
		r.usedSecrets[value] = true
	}
}
