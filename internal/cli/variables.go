package cli

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"rawrequest/internal/secretproviders"
	"rawrequest/internal/secretvaultlogic"
	tpl "rawrequest/internal/templating"
)

const maxExpansionDepth = 10

// Variable precedence, highest first: values set while running (scripts, -V,
// MCP set_variable), the active environment, file-level @variables, and
// finally top-level fields of earlier JSON responses in the same run.
//
// Only values written by the user (-V and the file) may contain further
// placeholders. Script-set and response values are inserted literally, so a
// server cannot smuggle "{{secret:prod_key}}" into a later request.

// LoadFile makes a parsed file's variables available to the runner.
func (r *Runner) LoadFile(parsed *ParsedHttpFile) {
	r.fileVars = parsed.Variables
	r.envProfiles = parsed.Environments
	r.envVars = parsed.Environments[r.environment]
}

func (r *Runner) resolveVariables(input string) string {
	return r.resolve(input, nil)
}

func (r *Runner) resolve(input string, responses map[string]map[string]interface{}) string {
	return r.expand(input, responses, 0)
}

func (r *Runner) expand(input string, responses map[string]map[string]interface{}, depth int) string {
	return tpl.Replace(input, func(expr string) (string, bool) {
		if key, ok := strings.CutPrefix(expr, "secret:"); ok {
			if key = strings.TrimSpace(key); secretproviders.IsReference(key) {
				return r.lookupExternalSecret(key)
			}
			return r.lookupSecret(key)
		}
		value, trusted, ok := r.lookup(expr, responses)
		if ok && trusted && depth < maxExpansionDepth {
			value = r.expand(value, responses, depth+1)
		}
		return value, ok
	})
}

func (r *Runner) lookup(expr string, responses map[string]map[string]interface{}) (value string, trusted, ok bool) {
	key := strings.TrimPrefix(expr, "variables.")
	if v, ok := r.variables[key]; ok {
		return v, !r.scriptSet[key], true
	}
	if v, ok := r.envVars[key]; ok {
		return v, true, true
	}
	if v, ok := r.fileVars[key]; ok {
		return v, true, true
	}
	if v, ok := tpl.LookupResponse(expr, responses); ok {
		return v, false, true
	}
	if rest, isEnv := strings.CutPrefix(expr, "env."); isEnv {
		if v, ok := r.envVars[rest]; ok {
			return v, true, true
		}
		if profile, name, ok := strings.Cut(rest, "."); ok {
			if v, ok := r.envProfiles[profile][name]; ok {
				return v, true, true
			}
		}
		if v, ok := os.LookupEnv(rest); ok {
			return v, false, true
		}
	}
	if v, ok := r.responseVars[key]; ok {
		return v, false, true
	}
	return "", false, false
}

// lookupSecret tries secrets scoped to the running .http file (active env,
// then file default), then the active environment, then "default".
func (r *Runner) lookupSecret(key string) (string, bool) {
	if r.secretResolver == nil {
		return "", false
	}
	env := r.environment
	if env == "" {
		env = "default"
	}
	err := errors.New("no such secret")
	for _, bucket := range secretvaultlogic.SecretLookupChain(r.secretFile, env) {
		var val string
		if val, err = r.secretResolver.GetSecret(bucket, key); err == nil {
			r.usedSecrets[val] = true
			return val, true
		}
	}
	r.warn(fmt.Sprintf("secret '%s' not found: %s", key, err))
	return "", false
}

// lookupExternalSecret asks a password manager or secret store, as in
// {{secret:op://vault/item/field}}. See package secretproviders.
func (r *Runner) lookupExternalSecret(ref string) (string, bool) {
	if r.secretStore == nil {
		opts := secretproviders.Options{BaseDir: r.baseDir, ReadFile: r.transport.Options.ReadFile}
		if opts.ReadFile != nil && !r.AllowSecretStores {
			// A host that confines file access (the MCP server) runs files it
			// did not write. Those may not pull from a password manager and
			// send the value somewhere unless the person starting it agreed.
			opts.Providers = []string{"env", "file"}
		}
		r.secretStore = secretproviders.New(opts)
	}
	// A relative file:// path belongs to the request file in use right now,
	// which changes while a dependency in another folder runs. Making it
	// absolute here also keeps the resolver's cache from mixing folders.
	if rest, ok := strings.CutPrefix(ref, "file://"); ok && rest != "" && rest != "~" &&
		!strings.HasPrefix(rest, "~/") && !filepath.IsAbs(rest) {
		ref = "file://" + filepath.Join(absClean(r.baseDir), rest)
	}
	value, err := r.secretStore.Resolve(r.ctx, ref)
	if err != nil {
		r.secretProblem = err.Error() // written to be shown; never contains the value
		r.warn(r.secretProblem)
		return "", false
	}
	r.usedSecrets[value] = true
	return value, true
}

const redactedText = "••••••"

// Redact removes the value of every secret this runner has resolved.
func (r *Runner) Redact(text string) string {
	values := make([]string, 0, len(r.usedSecrets))
	for v := range r.usedSecrets {
		if len(v) >= 4 { // shorter values would mangle unrelated text
			values = append(values, v)
		}
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	for _, v := range values {
		text = strings.ReplaceAll(text, v, redactedText)
		if escaped := url.QueryEscape(v); escaped != v {
			text = strings.ReplaceAll(text, escaped, redactedText)
		}
	}
	return text
}

// SetEnvironment sets the active environment name.
func (r *Runner) SetEnvironment(env string) {
	r.environment = env
	if r.envProfiles != nil {
		r.envVars = r.envProfiles[env]
	}
}

// SetEnvVars replaces the active environment's variables.
func (r *Runner) SetEnvVars(vars map[string]string) { r.envVars = vars }

// SetVariable sets a runtime variable, overriding environment and file values.
func (r *Runner) SetVariable(key, value string) {
	r.variables[key] = value
	delete(r.scriptSet, key)
	delete(r.assigned, key)
}

func (r *Runner) setFromScript(key, value string) {
	r.variables[key] = value
	r.scriptSet[key] = true
	r.assigned[key] = true
}

// AssignedVariables returns the variables scripts assigned during this run.
func (r *Runner) AssignedVariables() map[string]string {
	out := make(map[string]string, len(r.assigned))
	for k := range r.assigned {
		out[k] = r.variables[k]
	}
	return out
}

// ScriptVariables returns every script-set variable, restored ones included.
func (r *Runner) ScriptVariables() map[string]string {
	out := make(map[string]string, len(r.scriptSet))
	for k := range r.scriptSet {
		out[k] = r.variables[k]
	}
	return out
}

// RestoreScriptVariables seeds values earlier runs captured from scripts.
// They stay literal, as if set during this run.
func (r *Runner) RestoreScriptVariables(vars map[string]string) {
	for k, v := range vars {
		r.variables[k] = v
		r.scriptSet[k] = true
	}
}

func (r *Runner) variablesSnapshot() map[string]string {
	snap := map[string]string{}
	for _, layer := range []map[string]string{r.responseVars, r.fileVars, r.envVars, r.variables} {
		for k := range layer {
			snap[k], _ = r.getVariable(k)
		}
	}
	return snap
}

// getVariable is what scripts see. Nested variables are expanded, but secret
// placeholders stay unexpanded.
func (r *Runner) getVariable(key string) (string, bool) {
	value, trusted, ok := r.lookup(key, nil)
	for depth := 0; ok && trusted && depth < maxExpansionDepth && strings.Contains(value, "{{"); depth++ {
		next := tpl.Replace(value, func(expr string) (string, bool) {
			v, _, found := r.lookup(expr, nil)
			return v, found
		})
		if next == value {
			break
		}
		value = next
	}
	return value, ok
}

// GetVariables returns the current runtime variables.
func (r *Runner) GetVariables() map[string]string { return r.variables }

// ResolveForTest exposes resolveVariables for testing.
func (r *Runner) ResolveForTest(input string) string { return r.resolveVariables(input) }
