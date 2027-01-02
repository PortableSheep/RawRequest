package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	rc "rawrequest/internal/requestchain"
)

// A request can depend on one in another file:
//
//	@depends ../auth/login.http#login
//
// The path is relative to the file that says so. The other request runs once
// per run, with its own file's variables and environments but this run's
// cookies, secrets and script variables, and its response is available as
// {{login.response...}}.

type externalRun struct {
	response map[string]interface{}
	failed   string // why it did not succeed; empty if it did
	running  bool
}

func isExternalRef(name string) bool {
	path, request, ok := strings.Cut(name, "#")
	return ok && path != "" && request != ""
}

// runExternalDependencies runs the requests in other files that refs[idx]
// depends on. It returns the results of those that ran now, and why the
// request cannot run if one of them did not succeed.
func (r *Runner) runExternalDependencies(refs []rc.ChainRef, idx int, responses map[string]map[string]interface{}) ([]ResponseResult, string) {
	var results []ResponseResult
	for _, dep := range rc.DependenciesOf(refs, idx) {
		if dep.Index >= 0 || !isExternalRef(dep.Name) {
			continue
		}
		path, name, _ := strings.Cut(dep.Name, "#")
		path, name = strings.TrimSpace(path), strings.TrimSpace(name)
		if !filepath.IsAbs(path) {
			path = filepath.Join(r.baseDir, path)
		}
		path = filepath.Clean(path)
		key := path + "#" + strings.ToLower(name)

		run := r.external[key]
		if run == nil {
			run = &externalRun{running: true}
			if r.external == nil {
				r.external = map[string]*externalRun{}
			}
			r.external[key] = run
			var ran []ResponseResult
			ran, run.response, run.failed = r.runExternal(path, name, dep.Name)
			run.running = false
			results = append(results, ran...)
		} else if run.running {
			return results, fmt.Sprintf("@depends %s leads back to itself", dep.Name)
		}
		if run.failed != "" {
			return results, fmt.Sprintf("dependency %q did not succeed: %s", dep.Name, run.failed)
		}
		responses[name] = run.response
	}
	return results, ""
}

func (r *Runner) runExternal(path, name, label string) (results []ResponseResult, response map[string]interface{}, failed string) {
	read := r.wsRead
	if read == nil {
		read = r.transport.Options.ReadFile
	}
	if read == nil {
		read = os.ReadFile
	}
	content, err := read(path)
	if err != nil {
		return nil, nil, "cannot read " + label
	}
	parsed := ParseHttpFile(string(content))
	seeds := parsed.findIndexesByName([]string{name})
	if len(seeds) == 0 {
		return nil, nil, fmt.Sprintf("no request named %q in that file", name)
	}

	// Run it as that file would: its variables, its folder for relative
	// paths. Runtime variables, cookies and secrets stay this run's.
	saved := struct {
		fileVars, envVars map[string]string
		envProfiles       map[string]map[string]string
		baseDir, file     string
	}{r.fileVars, r.envVars, r.envProfiles, r.baseDir, r.secretFile}
	defer func() {
		r.fileVars, r.envVars, r.envProfiles, r.baseDir, r.secretFile = saved.fileVars, saved.envVars, saved.envProfiles, saved.baseDir, saved.file
	}()
	r.baseDir, r.secretFile = filepath.Dir(path), path
	r.LoadFile(parsed)
	r.LoadWorkspace(LoadWorkspaceEnv(path, r.wsRoot, r.wsRead))

	results, err = RunRequests(parsed.Requests, r, seeds[:1], nil)
	if err != nil {
		return results, nil, err.Error()
	}
	if len(results) == 0 {
		return results, nil, "it did not run"
	}
	source, _, _ := strings.Cut(label, "#")
	for i := range results {
		if results[i].RequestName == "" {
			results[i].RequestName = label
		}
		if results[i].Source == "" { // a deeper dependency keeps its own
			results[i].Source = strings.TrimSpace(source)
		}
	}
	last := results[len(results)-1]
	if last.Failed() {
		reason := last.Error
		if reason == "" && last.FailedAssertions() > 0 {
			reason = "an assertion failed"
		}
		if reason == "" {
			reason = last.StatusText
		}
		return results, nil, reason
	}
	return results, map[string]interface{}{"body": string(last.rawBody), "status": last.Status, "headers": last.Headers}, ""
}
