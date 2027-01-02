package secretproviders

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fake records the commands a Resolver runs and answers from a script.
type fake struct {
	mu     sync.Mutex
	calls  [][]string
	out    string
	err    error
	answer func(ctx context.Context, argv []string) ([]byte, error)
}

func (f *fake) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	argv := append([]string{name}, args...)
	f.mu.Lock()
	f.calls = append(f.calls, argv)
	f.mu.Unlock()
	if f.answer != nil {
		return f.answer(ctx, argv)
	}
	return []byte(f.out), f.err
}

func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func resolver(f *fake) *Resolver { return New(Options{Run: f.run}) }

func mustFail(t *testing.T, r *Resolver, ref string, wants ...string) error {
	t.Helper()
	got, err := r.Resolve(context.Background(), ref)
	if err == nil {
		t.Fatalf("%q: expected an error, got a value of %d bytes", ref, len(got))
	}
	if got != "" {
		t.Fatalf("%q: a failed lookup returned a value", ref)
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: error %q should mention %q", ref, err, want)
		}
	}
	return err
}

func TestIsReference(t *testing.T) {
	for s, want := range map[string]bool{
		"op://vault/item/field":     true,
		"op://":                     true, // malformed, but Resolve should say so
		"vault://secret/app#token":  true,
		"aws-sm://prod/db":          true,
		"aws-sm://prod/db#password": true,
		"env://HOME":                true,
		"file://./token":            true,
		"":                          false,
		"API_KEY":                   false,
		"https://example.com":       false,
		"OP://vault/item/field":     false,
		" op://vault/item/field":    false,
		"xop://vault/item/field":    false,
		"aws://x":                   false,
	} {
		if got := IsReference(s); got != want {
			t.Errorf("IsReference(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestProviderArgv(t *testing.T) {
	for _, tc := range []struct {
		ref, out, want string
		argv           []string
	}{
		{"op://Private/GitHub/token", "ghp_1\n", "ghp_1", []string{"op", "read", "op://Private/GitHub/token"}},
		{"op://Team Vault/My Item/section/pass word?attribute=otp", "123456\n", "123456",
			[]string{"op", "read", "op://Team Vault/My Item/section/pass word?attribute=otp"}},
		{"vault://secret/my-app/db#password", "hunter2\n", "hunter2", []string{"vault", "kv", "get", "-field=password", "secret/my-app/db"}},
		{"vault://kv/a#b#field", "v", "", nil},
		{"aws-sm://prod/db", "plain\r\n", "plain",
			[]string{"aws", "secretsmanager", "get-secret-value", "--secret-id", "prod/db", "--query", "SecretString", "--output", "text"}},
		{"aws-sm://arn:aws:secretsmanager:eu-west-1:123456789012:secret:prod/db-AbCdEf#password", `{"username":"app","password":"p#w"}` + "\n", "p#w",
			[]string{"aws", "secretsmanager", "get-secret-value", "--secret-id", "arn:aws:secretsmanager:eu-west-1:123456789012:secret:prod/db-AbCdEf", "--query", "SecretString", "--output", "text"}},
	} {
		f := &fake{out: tc.out}
		got, err := resolver(f).Resolve(context.Background(), tc.ref)
		if tc.argv == nil {
			if err == nil || f.count() != 0 {
				t.Errorf("%q: expected to be refused before running anything (err %v, calls %v)", tc.ref, err, f.calls)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%q = %q, %v; want %q", tc.ref, got, err, tc.want)
		}
		if len(f.calls) != 1 || !reflect.DeepEqual(f.calls[0], tc.argv) {
			t.Errorf("%q ran %q, want %q", tc.ref, f.calls, tc.argv)
		}
	}
}

// Shell syntax in a reference must stay inside one argument, or be refused.
func TestShellSyntaxNeverSplitsArguments(t *testing.T) {
	f := &fake{out: "v"}
	r := resolver(f)
	mustFail(t, r, "op://x; rm -rf", "1Password", "malformed")
	if f.count() != 0 {
		t.Fatalf("a malformed reference reached a command: %q", f.calls)
	}
	for ref, argc := range map[string]int{
		"op://v/i/f; rm -rf /":                 3,
		"op://v/i/$(touch pwned)":              3,
		"op://v/i/`id`":                        3,
		"op://v/i/f' || true '":                3,
		"vault://secret/a;id#f&&id":            5,
		"vault://secret/$(id)#field|cat":       5,
		"aws-sm://prod/db;id#key":              9,
		"aws-sm://prod/$(id)":                  9,
		`aws-sm://prod/"quoted"#k`:             9,
		"op://v/i/f?attribute=otp&x=$(id)":     3,
		"vault://secret/a#field -format=json":  5,
		"aws-sm://prod/db#key --profile admin": 9,
	} {
		f := &fake{out: `{"key":"v","k":"v","key --profile admin":"v"}`}
		if _, err := resolver(f).Resolve(context.Background(), ref); err != nil && f.count() == 0 {
			continue // refused outright is also fine
		}
		if f.count() != 1 || len(f.calls[0]) != argc {
			t.Fatalf("%q ran %q, want one command of %d arguments", ref, f.calls, argc)
		}
		joined := strings.Join(f.calls[0], "\x00")
		for _, piece := range []string{"rm -rf", "$(", "`id`", ";id", "&&id", "|cat", "|| true"} {
			if strings.Contains(ref, piece) && !strings.Contains(joined, piece) {
				t.Fatalf("%q: %q was split or altered: %q", ref, piece, f.calls[0])
			}
		}
		if f.calls[0][0] == "sh" || f.calls[0][0] == "bash" || strings.Contains(f.calls[0][0], " ") {
			t.Fatalf("%q ran through a shell: %q", ref, f.calls[0])
		}
	}
}

func TestMalformedReferences(t *testing.T) {
	for ref, provider := range map[string]string{
		"op://":                        "1Password",
		"op://vault":                   "1Password",
		"op://vault/item":              "1Password",
		"op://vault//field":            "1Password",
		"op://vault/item/":             "1Password",
		"op://a/b/c/d/e":               "1Password",
		"op://v/i/f\nextra":            "1Password",
		"op://v/i/f\x00":               "1Password",
		"op://v/i/f\r":                 "1Password",
		"op://v/i/f\ttab":              "1Password",
		"vault://":                     "HashiCorp Vault",
		"vault://secret/app":           "HashiCorp Vault",
		"vault://secret/app#":          "HashiCorp Vault",
		"vault://#field":               "HashiCorp Vault",
		"vault://-address=http://x#f":  "HashiCorp Vault",
		"vault://secret/a b#field":     "HashiCorp Vault",
		"vault://secret/app#f\nield":   "HashiCorp Vault",
		"aws-sm://":                    "AWS Secrets Manager",
		"aws-sm://#key":                "AWS Secrets Manager",
		"aws-sm://prod/db#":            "AWS Secrets Manager",
		"aws-sm://--endpoint-url=x":    "AWS Secrets Manager",
		"aws-sm://file:///etc/passwd":  "AWS Secrets Manager",
		"aws-sm://FILEB://x":           "AWS Secrets Manager",
		"aws-sm://https://evil.test/x": "AWS Secrets Manager",
		"aws-sm://prod db":             "AWS Secrets Manager",
		"aws-sm://prod/db\n#k":         "AWS Secrets Manager",
		"env://":                       "environment",
		"env://1ABC":                   "environment",
		"env://A B":                    "environment",
		"env://A=B":                    "environment",
		"env://$(id)":                  "environment",
		"file://":                      "file",
		"file://a\x00b":                "file",
	} {
		f := &fake{out: "SECRETVALUE"}
		err := mustFail(t, New(Options{Run: f.run, LookupEnv: func(string) (string, bool) { return "SECRETVALUE", true }}), ref, provider)
		if f.count() != 0 {
			t.Errorf("%q reached a command: %q", ref, f.calls)
		}
		if strings.Contains(err.Error(), "SECRETVALUE") {
			t.Errorf("%q: error leaks a value: %v", ref, err)
		}
	}
	if _, err := Resolve(context.Background(), "API_KEY"); err == nil || !strings.Contains(err.Error(), "not a secret reference") {
		t.Errorf("a plain name should not resolve: %v", err)
	}
}

func TestCacheCallsTheProviderOncePerReference(t *testing.T) {
	f := &fake{answer: func(_ context.Context, argv []string) ([]byte, error) {
		return []byte("value-of-" + argv[len(argv)-1] + "\n"), nil
	}}
	r := resolver(f)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, ref := range []string{"op://v/i/a", "op://v/i/b"} {
				if got, err := r.Resolve(context.Background(), ref); err != nil || got != "value-of-"+ref {
					t.Errorf("%s = %q, %v", ref, got, err)
				}
			}
		}()
	}
	wg.Wait()
	if f.count() != 2 {
		t.Fatalf("50 requests over 2 references ran %d commands", f.count())
	}

	r.Forget()
	if _, err := r.Resolve(context.Background(), "op://v/i/a"); err != nil || f.count() != 3 {
		t.Fatalf("Forget should make the next lookup ask again (calls %d, err %v)", f.count(), err)
	}

	// The package-level Resolve has no cache, and resolvers do not share one.
	other := resolver(f)
	if _, err := other.Resolve(context.Background(), "op://v/i/a"); err != nil || f.count() != 4 {
		t.Fatalf("a new Resolver should start empty (calls %d, err %v)", f.count(), err)
	}
}

func TestFailuresAreCachedButCancellationIsNot(t *testing.T) {
	f := &fake{err: &ExitError{Code: 1, Stderr: "[ERROR] 2026/01/01 you are not currently signed in"}}
	r := resolver(f)
	for i := 0; i < 5; i++ {
		mustFail(t, r, "op://v/i/f", "1Password", "op signin")
	}
	if f.count() != 1 {
		t.Fatalf("a signed-out provider was asked %d times", f.count())
	}

	started := make(chan struct{})
	var calls atomic.Int32
	f = &fake{answer: func(ctx context.Context, _ []string) ([]byte, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return []byte("ok"), nil
	}}
	r = resolver(f)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	if _, err := r.Resolve(ctx, "op://v/i/f"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if got, err := r.Resolve(context.Background(), "op://v/i/f"); err != nil || got != "ok" {
		t.Fatalf("a cancelled lookup must not be remembered: %q, %v", got, err)
	}
}

func TestTimeout(t *testing.T) {
	f := &fake{answer: func(ctx context.Context, _ []string) ([]byte, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Second):
			return []byte("late"), nil
		}
	}}
	r := New(Options{Run: f.run, Timeout: 30 * time.Millisecond})
	start := time.Now()
	mustFail(t, r, "vault://secret/app#token", "HashiCorp Vault", "`vault` did not answer within 30ms", "vault login")
	if time.Since(start) > 5*time.Second {
		t.Fatalf("timeout was not applied (took %s)", time.Since(start))
	}
	mustFail(t, r, "vault://secret/app#token", "did not answer")
	if f.count() != 1 {
		t.Fatalf("a timed-out provider should not be asked again in the same run (calls %d)", f.count())
	}

	// The default applies when none is set.
	var deadline time.Duration
	f = &fake{answer: func(ctx context.Context, _ []string) ([]byte, error) {
		d, _ := ctx.Deadline()
		deadline = time.Until(d)
		return []byte("v"), nil
	}}
	if _, err := resolver(f).Resolve(context.Background(), "op://v/i/f"); err != nil {
		t.Fatal(err)
	}
	if deadline < 9*time.Second || deadline > DefaultTimeout {
		t.Fatalf("default timeout = %s, want about %s", deadline, DefaultTimeout)
	}
}

func TestMissingBinaryNamesTheProviderAndWhatToInstall(t *testing.T) {
	for ref, wants := range map[string][]string{
		"op://v/i/f":          {"1Password", "`op` command was not found", "install the 1Password CLI"},
		"vault://secret/a#f":  {"HashiCorp Vault", "`vault` command was not found", "install the Vault CLI"},
		"aws-sm://prod/db#pw": {"AWS Secrets Manager", "`aws` command was not found", "install the AWS CLI"},
	} {
		name := strings.Fields(wants[1])[0]
		f := &fake{err: &exec.Error{Name: strings.Trim(name, "`"), Err: exec.ErrNotFound}}
		mustFail(t, resolver(f), ref, wants...)
	}
}

func TestStderrIsSurfacedWithoutLeaking(t *testing.T) {
	const secret = "s3cr3t-VALUE-9f8e7d"
	for _, tc := range []struct {
		ref, stdout, stderr string
		wants               []string
	}{
		{"op://v/i/f", "", "[ERROR] 2026/12/31 10:00:00 \"i\" isn't an item in the \"v\" vault\n",
			[]string{"1Password", `cannot read "op://v/i/f"`, "isn't an item"}},
		{"op://v/i/f", "", "[ERROR] no accounts configured for use with 1Password CLI", []string{"1Password", "op signin", "OP_SERVICE_ACCOUNT_TOKEN"}},
		{"vault://secret/a#f", "", "Error making API request.\n\nCode: 403. Errors:\n\n* permission denied\n", []string{"HashiCorp Vault", "vault login", "VAULT_ADDR", "permission denied"}},
		{"vault://secret/a#f", "", "Field \"f\" not present in secret", []string{"HashiCorp Vault", "not present in secret"}},
		{"aws-sm://prod/db", "", "\nUnable to locate credentials. You can configure credentials by running \"aws configure\".\n", []string{"AWS Secrets Manager", "aws sso login", "Unable to locate credentials"}},
		{"aws-sm://prod/db", "", "An error occurred (ResourceNotFoundException) when calling the GetSecretValue operation: Secrets Manager can't find the specified secret.",
			[]string{"AWS Secrets Manager", "can't find the specified secret"}},
		{"aws-sm://prod/db", "", "", []string{"AWS Secrets Manager", "`aws` failed with exit status 2", "aws sso login"}},
		// A CLI that echoes what it printed must not get the value into our error.
		{"op://v/i/f", secret + "\n", "warning: wrote " + secret + " before failing", []string{"1Password", "***"}},
		{"aws-sm://prod/db#k", `{"k":"` + secret + `"}`, "boom\x1b[31m red\x07", []string{"AWS Secrets Manager", "boom"}},
	} {
		f := &fake{out: tc.stdout, err: &ExitError{Code: 2, Stderr: tc.stderr}}
		err := mustFail(t, resolver(f), tc.ref, tc.wants...)
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%q: error leaks the value: %v", tc.ref, err)
		}
		if strings.ContainsAny(err.Error(), "\n\r\x1b\x07") {
			t.Errorf("%q: error carries control characters: %q", tc.ref, err)
		}
	}

	long := strings.Repeat("x", 5000)
	err := mustFail(t, resolver(&fake{err: &ExitError{Code: 1, Stderr: long}}), "op://v/i/f")
	if len(err.Error()) > 600 {
		t.Errorf("stderr was not bounded: %d bytes", len(err.Error()))
	}

	// An error that is not an exit status (for example "permission denied"
	// starting the program) is still attributed to the provider.
	mustFail(t, resolver(&fake{err: errors.New("fork/exec /usr/local/bin/op: permission denied")}), "op://v/i/f", "1Password", "cannot run `op`", "permission denied")
}

func TestEmptyOutputIsAnError(t *testing.T) {
	mustFail(t, resolver(&fake{out: "\n"}), "op://v/i/f", "1Password", "is empty")
	mustFail(t, resolver(&fake{out: "None\n"}), "aws-sm://prod/binary", "AWS Secrets Manager", "no text value")
	// Inner whitespace and leading spaces belong to the value.
	if got, err := resolver(&fake{out: "  a b \n"}).Resolve(context.Background(), "op://v/i/f"); err != nil || got != "  a b " {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestAWSJSONKeyExtraction(t *testing.T) {
	const doc = `{"username":"app","password":"p\"w\n2","port":5432,"tls":true,"nested":{"a": [1, 2]},"none":null,"":"blank","ünï":"u"}`
	for key, want := range map[string]string{
		"username": "app",
		"password": "p\"w\n2",
		"port":     "5432",
		"tls":      "true",
		"nested":   `{"a":[1,2]}`,
		"ünï":      "u",
	} {
		got, err := resolver(&fake{out: doc + "\n"}).Resolve(context.Background(), "aws-sm://prod/db#"+key)
		if err != nil || got != want {
			t.Errorf("key %q = %q, %v; want %q", key, got, err, want)
		}
	}
	// Without a key the whole document comes back untouched.
	if got, err := resolver(&fake{out: doc + "\n"}).Resolve(context.Background(), "aws-sm://prod/db"); err != nil || got != doc {
		t.Errorf("whole secret = %q, %v", got, err)
	}

	err := mustFail(t, resolver(&fake{out: doc}), "aws-sm://prod/db#missing", "AWS Secrets Manager", `no key "missing"`, "password, port, tls, username")
	for _, value := range []string{"5432", `p\"w`, "app,", "app)"} {
		if strings.Contains(err.Error(), value) {
			t.Errorf("missing-key error leaks a value: %v", err)
		}
	}
	mustFail(t, resolver(&fake{out: doc}), "aws-sm://prod/db#none", "AWS Secrets Manager", "is null")
	for _, notObject := range []string{"plain-SECRET-text", `["SECRET"]`, `"SECRET"`, `{"k":"SECRET"`, "null"} {
		err := mustFail(t, resolver(&fake{out: notObject}), "aws-sm://prod/db#k", "AWS Secrets Manager", "not a JSON object")
		if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("error leaks the secret: %v", err)
		}
	}
}

func TestEnv(t *testing.T) {
	t.Setenv("RAWREQUEST_TEST_SECRET", " spaced value ")
	if got, err := Resolve(context.Background(), "env://RAWREQUEST_TEST_SECRET"); err != nil || got != " spaced value " {
		t.Fatalf("got %q, %v", got, err)
	}
	mustFail(t, New(Options{}), "env://RAWREQUEST_TEST_SURELY_UNSET_VARIABLE", "environment", "RAWREQUEST_TEST_SURELY_UNSET_VARIABLE is not set")

	r := New(Options{LookupEnv: func(name string) (string, bool) { return "from-" + name, name == "A" }})
	if got, err := r.Resolve(context.Background(), "env://A"); err != nil || got != "from-A" {
		t.Fatalf("got %q, %v", got, err)
	}
	mustFail(t, r, "env://B", "B is not set")
}

func TestFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	abs := write("secrets/token.txt", "\n  tok en\r\n\n")
	write("empty", " \n")
	write("big", strings.Repeat("x", maxFileSize+1))

	r := New(Options{BaseDir: dir})
	for _, ref := range []string{"file://secrets/token.txt", "file://./secrets/token.txt", "file://" + abs} {
		if got, err := r.Resolve(context.Background(), ref); err != nil || got != "tok en" {
			t.Errorf("%s = %q, %v", ref, got, err)
		}
	}
	// An absolute path ignores the base directory; a relative one needs it.
	if got, err := New(Options{BaseDir: "/nonexistent"}).Resolve(context.Background(), "file://"+abs); err != nil || got != "tok en" {
		t.Errorf("absolute path = %q, %v", got, err)
	}
	mustFail(t, r, "file://missing.txt", "file", filepath.Join(dir, "missing.txt"), "does not exist")
	mustFail(t, r, "file://empty", "file", "is empty")
	mustFail(t, r, "file://big", "file", "larger than 1 MB")
	mustFail(t, r, "file://secrets", "file", "cannot be read")

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.WriteFile(filepath.Join(home, "tok"), []byte("home-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Resolve(context.Background(), "file://~/tok"); err != nil || got != "home-value" {
		t.Errorf("~ = %q, %v", got, err)
	}

	// A host can confine file:// with its own reader.
	var asked string
	guarded := New(Options{BaseDir: "/work", ReadFile: func(p string) ([]byte, error) {
		asked = p
		return nil, os.ErrPermission
	}})
	mustFail(t, guarded, "file://../etc/passwd", "file", "not readable")
	if asked != filepath.Join("/work", "../etc/passwd") {
		t.Errorf("reader was asked for %q", asked)
	}
}

func TestProvidersCanBeRestricted(t *testing.T) {
	f := &fake{out: "v"}
	r := New(Options{Run: f.run, Providers: []string{"op", "vault"}, LookupEnv: func(string) (string, bool) { return "x", true }})
	if _, err := r.Resolve(context.Background(), "op://v/i/f"); err != nil {
		t.Fatal(err)
	}
	mustFail(t, r, "env://HOME", "environment", "not allowed")
	mustFail(t, r, "file:///etc/passwd", "file", "not allowed")
	mustFail(t, r, "aws-sm://prod/db", "AWS Secrets Manager", "not allowed")
	if f.count() != 1 {
		t.Fatalf("a disallowed provider ran a command: %q", f.calls)
	}
	mustFail(t, New(Options{Run: f.run, Providers: []string{}}), "op://v/i/f", "not allowed")
}

// The tests below run real processes: scripts named op, vault and aws on a
// private PATH stand in for the CLIs, which proves the default runner passes
// arguments through untouched and reads stdout and stderr separately.

func fakeCLI(t *testing.T, name, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as stand-in CLIs")
	}
	dir := t.TempDir()
	body := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\" >> \"" + filepath.Join(dir, "argv") + "\"; done\n" + script + "\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	return dir
}

func TestRealProcessReceivesOneArgumentPerReference(t *testing.T) {
	dir := fakeCLI(t, "op", `printf 'real-value\n'`)
	t.Chdir(dir) // so a stray "touch pwned" would land where we look
	marker := filepath.Join(dir, "pwned")
	ref := "op://v/i/f; touch pwned $(touch pwned) `touch pwned` && touch pwned"
	got, err := Resolve(context.Background(), ref)
	if err != nil || got != "real-value" {
		t.Fatalf("got %q, %v", got, err)
	}
	argv, _ := os.ReadFile(filepath.Join(dir, "argv"))
	if string(argv) != "read\n"+ref+"\n" {
		t.Fatalf("the CLI received %q", argv)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("shell syntax in the reference was executed")
	}
}

func TestRealProcessFailureAndStderr(t *testing.T) {
	fakeCLI(t, "vault", `printf 'partial-SECRET-output'; echo 'Error: permission denied' >&2; exit 2`)
	err := mustFail(t, New(Options{}), "vault://secret/app#token", "HashiCorp Vault", "permission denied", "vault login")
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("stdout leaked into the error: %v", err)
	}
}

func TestRealProcessAWSJSON(t *testing.T) {
	dir := fakeCLI(t, "aws", `printf '{"user":"app","password":"pw-1"}\n'`)
	got, err := Resolve(context.Background(), "aws-sm://prod/db#password")
	if err != nil || got != "pw-1" {
		t.Fatalf("got %q, %v", got, err)
	}
	argv, _ := os.ReadFile(filepath.Join(dir, "argv"))
	if want := "secretsmanager\nget-secret-value\n--secret-id\nprod/db\n--query\nSecretString\n--output\ntext\n"; string(argv) != want {
		t.Fatalf("the CLI received %q", argv)
	}
}

func TestRealProcessMissingBinary(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	mustFail(t, New(Options{}), "op://v/i/f", "1Password", "`op` command was not found", "install the 1Password CLI")
	mustFail(t, New(Options{}), "vault://a/b#c", "HashiCorp Vault", "install the Vault CLI")
	mustFail(t, New(Options{}), "aws-sm://x", "AWS Secrets Manager", "install the AWS CLI")
}

func TestRealProcessTimeoutKillsTheCommand(t *testing.T) {
	fakeCLI(t, "op", `exec sleep 30`)
	start := time.Now()
	mustFail(t, New(Options{Timeout: 200 * time.Millisecond}), "op://v/i/f", "1Password", "did not answer within 200ms")
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("the command was not stopped (took %s)", took)
	}
}

func ExampleResolver() {
	r := New(Options{Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		return []byte("token-from-" + name + "\n"), nil
	}})
	value, _ := r.Resolve(context.Background(), "op://Engineering/GitHub/token")
	fmt.Println(value)
	// Output: token-from-op
}
