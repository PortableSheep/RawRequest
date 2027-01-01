// Package secretproviders resolves references to secrets kept outside
// RawRequest, so a team can commit request files that name a secret without
// ever holding its value:
//
//	op://vault/item/field          1Password CLI
//	vault://path#field             HashiCorp Vault CLI (KV)
//	aws-sm://secret-id[#json-key]  AWS Secrets Manager via the AWS CLI
//	env://NAME                     an environment variable
//	file://path                    the trimmed contents of a file
//
// Commands run directly with an argument vector, never through a shell, and
// no error produced here contains a secret value.
package secretproviders

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultTimeout bounds one provider command.
const DefaultTimeout = 10 * time.Second

// maxFileSize bounds file:// so a wrong path cannot load a huge file.
const maxFileSize = 1 << 20

// Runner runs a command and returns its standard output. Report a failed
// command with *ExitError so its standard error can be explained, and a
// missing program with an error wrapping exec.ErrNotFound.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// ExitError is a command that ran and failed.
type ExitError struct {
	Code   int
	Stderr string
}

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// Options configure a Resolver. The zero value is ready to use.
type Options struct {
	// Timeout bounds each provider command. Zero means DefaultTimeout.
	Timeout time.Duration
	// BaseDir anchors relative file:// paths (the .http file's directory).
	BaseDir string
	// Run replaces the command runner, for tests.
	Run Runner
	// LookupEnv replaces os.LookupEnv.
	LookupEnv func(string) (string, bool)
	// ReadFile replaces os.ReadFile, so a host can restrict file://.
	ReadFile func(path string) ([]byte, error)
	// Providers, when not nil, lists the schemes that may be used ("op",
	// "vault", "aws-sm", "env", "file"). A host that runs untrusted request
	// files can leave out env and file.
	Providers []string
}

// Resolver resolves references and remembers the answers for as long as it
// lives, so a run of many requests asks a provider once per reference.
// A Resolver is safe for concurrent use.
type Resolver struct {
	Options

	mu    sync.Mutex
	cache map[string]*entry
}

type entry struct {
	done  chan struct{}
	value string
	err   error
	keep  bool
}

// New returns a Resolver with an empty cache.
func New(opts Options) *Resolver { return &Resolver{Options: opts} }

// Resolve resolves ref once, without a cache. Use a Resolver to share answers
// across the requests of a run.
func Resolve(ctx context.Context, ref string) (string, error) {
	return New(Options{}).Resolve(ctx, ref)
}

var schemes = []struct{ prefix, name, label string }{
	{"op://", "op", "1Password"},
	{"vault://", "vault", "HashiCorp Vault"},
	{"aws-sm://", "aws-sm", "AWS Secrets Manager"},
	{"env://", "env", "environment"},
	{"file://", "file", "file"},
}

// IsReference reports whether s names a secret in an external provider. It
// looks at the scheme only: a malformed reference is still a reference, and
// Resolve explains what is wrong with it.
func IsReference(s string) bool {
	_, _, ok := split(s)
	return ok
}

func split(ref string) (scheme, rest string, ok bool) {
	for _, s := range schemes {
		if strings.HasPrefix(ref, s.prefix) {
			return s.name, ref[len(s.prefix):], true
		}
	}
	return "", "", false
}

func label(scheme string) string {
	for _, s := range schemes {
		if s.name == scheme {
			return s.label
		}
	}
	return scheme
}

// Forget empties the cache, for example after the user signs in.
func (r *Resolver) Forget() {
	r.mu.Lock()
	r.cache = nil
	r.mu.Unlock()
}

// Resolve returns the secret ref points to. Failures are remembered too, so
// a provider that is signed out is asked (and may prompt) only once; a
// cancelled call is not remembered.
func (r *Resolver) Resolve(ctx context.Context, ref string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		r.mu.Lock()
		e, found := r.cache[ref]
		if !found {
			e = &entry{done: make(chan struct{})}
			if r.cache == nil {
				r.cache = map[string]*entry{}
			}
			r.cache[ref] = e
		}
		r.mu.Unlock()

		if !found {
			e.value, e.err = r.resolve(ctx, ref)
			e.keep = ctx.Err() == nil
			if !e.keep {
				r.mu.Lock()
				if r.cache[ref] == e {
					delete(r.cache, ref)
				}
				r.mu.Unlock()
			}
			close(e.done)
			return e.value, e.err
		}
		select {
		case <-e.done:
			if e.keep {
				return e.value, e.err
			}
			// The caller that was resolving it gave up; try ourselves.
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

func (r *Resolver) resolve(ctx context.Context, ref string) (string, error) {
	scheme, rest, ok := split(ref)
	if !ok {
		return "", errors.New("not a secret reference: expected op://, vault://, aws-sm://, env:// or file://")
	}
	name := label(scheme)
	// Control characters never belong in a reference; refusing them keeps a
	// value pasted with a trailing line from reaching a command.
	for _, c := range ref {
		if c < 0x20 || c == 0x7f { // includes NUL, CR and LF
			return "", fmt.Errorf("%s: the secret reference contains a line break or control character", name)
		}
	}
	if r.Providers != nil && !contains(r.Providers, scheme) {
		return "", fmt.Errorf("%s: %s:// references are not allowed here", name, scheme)
	}
	switch scheme {
	case "op":
		return r.onePassword(ctx, ref, rest)
	case "vault":
		return r.vault(ctx, ref, rest)
	case "aws-sm":
		return r.aws(ctx, ref, rest)
	case "env":
		return r.env(ref, rest)
	}
	return r.file(ref, rest)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func malformed(scheme, ref, want string) error {
	return fmt.Errorf("%s: malformed reference %q: expected %s", label(scheme), ref, want)
}

func (r *Resolver) onePassword(ctx context.Context, ref, rest string) (string, error) {
	const want = "op://vault/item/field"
	path, _, _ := strings.Cut(rest, "?") // ?attribute=otp and the like
	parts := strings.Split(path, "/")
	if len(parts) < 3 || len(parts) > 4 {
		return "", malformed("op", ref, want)
	}
	for _, p := range parts {
		if strings.TrimSpace(p) == "" {
			return "", malformed("op", ref, want)
		}
	}
	return r.command(ctx, provider{
		scheme:  "op",
		ref:     ref,
		install: "install the 1Password CLI (https://developer.1password.com/docs/cli/get-started) and make sure `op` is on your PATH",
		signIn:  "run `op signin`, turn on the CLI integration in the 1Password app, or set OP_SERVICE_ACCOUNT_TOKEN",
		unauthenticated: []string{"not currently signed in", "not signed in", "no accounts configured", "session expired",
			"authorization prompt dismissed", "authorization timeout", "signin", "sign in", "invalid session", "service account token"},
	}, "op", "read", ref)
}

func (r *Resolver) vault(ctx context.Context, ref, rest string) (string, error) {
	const want = "vault://path/to/secret#field"
	i := strings.LastIndex(rest, "#")
	if i <= 0 || i == len(rest)-1 {
		return "", malformed("vault", ref, want)
	}
	path, field := rest[:i], rest[i+1:]
	// A leading dash would be read as an option by the vault CLI.
	if strings.HasPrefix(path, "-") || strings.ContainsAny(path, "# ") || strings.TrimSpace(field) != field {
		return "", malformed("vault", ref, want)
	}
	return r.command(ctx, provider{
		scheme:  "vault",
		ref:     ref,
		install: "install the Vault CLI (https://developer.hashicorp.com/vault/install) and make sure `vault` is on your PATH",
		signIn:  "run `vault login` and check that VAULT_ADDR points at your server",
		unauthenticated: []string{"permission denied", "missing client token", "invalid token", "token expired",
			"vault_addr", "vault login", "connection refused", "no such host"},
	}, "vault", "kv", "get", "-field="+field, path)
}

var awsURLParam = regexp.MustCompile(`(?i)^(file|fileb|https?)://`)

func (r *Resolver) aws(ctx context.Context, ref, rest string) (string, error) {
	const want = "aws-sm://secret-id or aws-sm://secret-id#json-key"
	id, key, keyed := strings.Cut(rest, "#")
	// The AWS CLI treats a leading dash as an option and loads a value that
	// starts with file:// or http:// from that location.
	if id == "" || (keyed && key == "") || strings.HasPrefix(id, "-") || strings.Contains(id, " ") || awsURLParam.MatchString(id) {
		return "", malformed("aws-sm", ref, want)
	}
	out, err := r.command(ctx, provider{
		scheme:  "aws-sm",
		ref:     ref,
		install: "install the AWS CLI (https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html) and make sure `aws` is on your PATH",
		signIn:  "run `aws sso login` (or `aws configure`) and check AWS_PROFILE and AWS_REGION",
		unauthenticated: []string{"unable to locate credentials", "expiredtoken", "token has expired", "token included in the request is expired",
			"sso session", "aws sso login", "aws configure", "invalidclienttokenid", "unrecognizedclient", "accessdenied",
			"not authorized", "must specify a region", "could not be found"},
	}, "aws", "secretsmanager", "get-secret-value", "--secret-id", id, "--query", "SecretString", "--output", "text")
	if err != nil {
		return "", err
	}
	if out == "None" {
		return "", fmt.Errorf("AWS Secrets Manager: %q has no text value (binary secrets are not supported)", ref)
	}
	if !keyed {
		return out, nil
	}
	return jsonKey(ref, out, key)
}

// jsonKey extracts one top-level key. Its errors name keys, never values.
func jsonKey(ref, document, key string) (string, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(document), &fields) != nil || fields == nil {
		return "", fmt.Errorf("AWS Secrets Manager: %q asks for the key %q, but the secret is not a JSON object", ref, key)
	}
	raw, ok := fields[key]
	if !ok {
		names := make([]string, 0, len(fields))
		for name := range fields {
			names = append(names, name)
		}
		sort.Strings(names)
		return "", fmt.Errorf("AWS Secrets Manager: %q has no key %q (it has: %s)", ref, key, strings.Join(names, ", "))
	}
	if string(raw) == "null" {
		return "", fmt.Errorf("AWS Secrets Manager: the key %q of %q is null", key, ref)
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	var compact bytes.Buffer // numbers, booleans and nested values as written
	if json.Compact(&compact, raw) != nil {
		return string(raw), nil
	}
	return compact.String(), nil
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (r *Resolver) env(ref, name string) (string, error) {
	if !envName.MatchString(name) {
		return "", malformed("env", ref, "env://NAME")
	}
	lookup := r.LookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	value, ok := lookup(name)
	if !ok {
		return "", fmt.Errorf("environment: %s is not set; export it before starting RawRequest", name)
	}
	return value, nil
}

func (r *Resolver) file(ref, path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", malformed("file", ref, "file://path")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("file: cannot find the home directory for %q", ref)
		}
		path = filepath.Join(home, path[1:])
	} else if !filepath.IsAbs(path) && r.BaseDir != "" {
		path = filepath.Join(r.BaseDir, path)
	}
	read := r.ReadFile
	if read == nil {
		read = readLimited
	}
	data, err := read(path)
	if err != nil {
		reason := "cannot be read"
		switch {
		case errors.Is(err, os.ErrNotExist):
			reason = "does not exist"
		case errors.Is(err, os.ErrPermission):
			reason = "is not readable (permission denied)"
		case errors.Is(err, errTooLarge):
			reason = "is larger than 1 MB, which is not a secret file"
		}
		return "", fmt.Errorf("file: %s %s", path, reason)
	}
	value := strings.TrimSpace(string(data))
	if value == "" {
		return "", fmt.Errorf("file: %s is empty", path)
	}
	return value, nil
}

var errTooLarge = errors.New("file too large")

func readLimited(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s is a directory", path)
	}
	if info.Size() > maxFileSize {
		return nil, errTooLarge
	}
	return os.ReadFile(path)
}

type provider struct {
	scheme, ref     string
	install, signIn string
	// unauthenticated are lower-case fragments of the messages the CLI
	// prints when the user has to sign in.
	unauthenticated []string
}

// command runs a provider CLI and turns its failures into advice.
func (r *Resolver) command(ctx context.Context, p provider, name string, args ...string) (string, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	run := r.Run
	if run == nil {
		run = execRunner
	}
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := run(cmdCtx, name, args...)

	who := label(p.scheme)
	if err == nil {
		value := strings.TrimRight(string(out), "\r\n")
		if value == "" {
			return "", fmt.Errorf("%s: %q is empty", who, p.ref)
		}
		return value, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	var exit *ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", fmt.Errorf("%s: the `%s` command was not found; %s", who, name, p.install)
	case errors.Is(err, context.DeadlineExceeded) || cmdCtx.Err() != nil:
		return "", fmt.Errorf("%s: `%s` did not answer within %s; it may be waiting for you to unlock or sign in (%s)", who, name, timeout, p.signIn)
	case errors.As(err, &exit):
		said := cleanStderr(exit.Stderr, out)
		lower := strings.ToLower(said)
		for _, fragment := range p.unauthenticated {
			if strings.Contains(lower, fragment) {
				return "", fmt.Errorf("%s: not signed in or not allowed to read %q; %s (`%s` said: %s)", who, p.ref, p.signIn, name, said)
			}
		}
		if said == "" {
			return "", fmt.Errorf("%s: `%s` failed with exit status %d for %q; if you are not signed in, %s", who, name, exit.Code, p.ref, p.signIn)
		}
		return "", fmt.Errorf("%s: cannot read %q: %s", who, p.ref, said)
	}
	// An error from the runner itself (cannot start, not executable...). It
	// describes the program, not its output.
	return "", fmt.Errorf("%s: cannot run `%s`: %s", who, name, cleanStderr(err.Error(), out))
}

// cleanStderr makes a CLI's error output fit in one line of ours: no control
// characters, bounded, and with anything the command printed to standard
// output (where the secret goes) removed.
func cleanStderr(stderr string, stdout []byte) string {
	if printed := strings.TrimSpace(string(stdout)); printed != "" {
		stderr = strings.ReplaceAll(stderr, printed, "***")
		for _, line := range strings.Split(printed, "\n") {
			if line = strings.TrimSpace(line); len(line) >= 4 {
				stderr = strings.ReplaceAll(stderr, line, "***")
			}
		}
	}
	var lines []string
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(strings.Map(func(c rune) rune {
			if c < 0x20 || c == 0x7f {
				return ' '
			}
			return c
		}, line))
		if line != "" {
			lines = append(lines, line)
		}
	}
	const maxLines, maxLen = 3, 400
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	said := strings.Join(lines, "; ")
	if r := []rune(said); len(r) > maxLen {
		said = string(r[:maxLen]) + "..."
	}
	return said
}

// execRunner runs the program directly. Arguments are passed as they are;
// there is no shell to interpret them.
func execRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second // do not wait on a child that kept the pipes
	err := cmd.Run()
	if err == nil {
		return stdout.Bytes(), nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return stdout.Bytes(), &ExitError{Code: exit.ExitCode(), Stderr: stderr.String()}
	}
	return nil, err
}
