package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rawrequest/internal/engine"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadWorkspaceEnvLayersFilesNearestLast(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".env":                            "API_KEY=from-dotenv\nexport QUOTED=\"a b\" # note\nPLAIN=x # trailing\n",
		"_env.http":                       "@company = acme\n@env.dev.baseUrl = http://root-dev\n@env.prod.baseUrl = https://root-prod\n",
		"http-client.env.json":            `{"$shared":{"version":2},"dev":{"baseUrl":"http://json-dev","debug":true,"Security":{"Auth":{}}}}`,
		"http-client.private.env.json":    `{"dev":{"token":"private-token-value"}}`,
		"orders/http-client.env.json":     `{"dev":{"baseUrl":"http://orders-dev"}}`,
		"orders/checkout.http":            "GET {{baseUrl}}\n",
		"catalog/products.http":           "GET {{baseUrl}}\n",
		"../outside-http-client.env.json": `{"dev":{"leak":"x"}}`,
	})

	ws := LoadWorkspaceEnv(filepath.Join(root, "orders", "checkout.http"), root, nil)
	if len(ws.Problem) != 0 {
		t.Fatalf("problems: %v", ws.Problem)
	}
	want := map[string]string{"baseUrl": "http://orders-dev", "debug": "true", "token": "private-token-value"}
	for k, v := range want {
		if got := ws.Environments["dev"][k]; got != v {
			t.Errorf("dev.%s = %q, want %q", k, got, v)
		}
	}
	if _, ok := ws.Environments["dev"]["Security"]; ok {
		t.Error("JetBrains Security settings must not become a variable")
	}
	if got := ws.Environments["prod"]["baseUrl"]; got != "https://root-prod" {
		t.Errorf("prod.baseUrl = %q", got)
	}
	for k, v := range map[string]string{"API_KEY": "from-dotenv", "QUOTED": "a b", "PLAIN": "x", "company": "acme", "version": "2"} {
		if got := ws.Variables[k]; got != v {
			t.Errorf("shared %s = %q, want %q", k, got, v)
		}
	}
	if len(ws.Files) != 5 {
		t.Errorf("files read = %v", ws.Files)
	}

	sibling := LoadWorkspaceEnv(filepath.Join(root, "catalog", "products.http"), root, nil)
	if got := sibling.Environments["dev"]["baseUrl"]; got != "http://json-dev" {
		t.Errorf("a sibling folder must not see orders' override, got %q", got)
	}
}

func TestLoadWorkspaceEnvStopsAtTheBoundary(t *testing.T) {
	outer := t.TempDir()
	writeFiles(t, outer, map[string]string{
		"http-client.env.json":            `{"dev":{"outer":"1"}}`,
		"repo/.git/HEAD":                  "ref: refs/heads/main\n",
		"repo/http-client.env.json":       `{"dev":{"repo":"1"}}`,
		"repo/api/users.http":             "GET http://x\n",
		"loose/deep/http-client.env.json": `{"dev":{"deep":"1"}}`,
		"loose/deep/a.http":               "GET http://x\n",
	})

	inRepo := LoadWorkspaceEnv(filepath.Join(outer, "repo", "api", "users.http"), "", nil)
	if inRepo.Environments["dev"]["repo"] != "1" {
		t.Error("the repository root's file should apply")
	}
	if _, ok := inRepo.Environments["dev"]["outer"]; ok {
		t.Error("files above the repository must not apply")
	}

	loose := LoadWorkspaceEnv(filepath.Join(outer, "loose", "deep", "a.http"), "", nil)
	if loose.Environments["dev"]["deep"] != "1" {
		t.Error("the file's own folder should apply")
	}
	if _, ok := loose.Environments["dev"]["outer"]; ok {
		t.Error("without a repository only the file's own folder applies")
	}

	// A root that does not contain the file is ignored rather than trusted.
	elsewhere := LoadWorkspaceEnv(filepath.Join(outer, "repo", "api", "users.http"), filepath.Join(outer, "loose"), nil)
	if _, ok := elsewhere.Environments["dev"]["outer"]; ok {
		t.Error("an unrelated root must not widen the search")
	}
}

func TestLoadWorkspaceEnvReportsBrokenFiles(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"http-client.env.json": `{"dev": {"a": "1"`,
		"a.http":               "GET http://x\n",
	})
	ws := LoadWorkspaceEnv(filepath.Join(root, "a.http"), root, nil)
	if len(ws.Problem) != 1 || !strings.Contains(ws.Problem[0], "http-client.env.json") {
		t.Fatalf("problems = %v", ws.Problem)
	}
}

func TestLoadWorkspaceEnvUsesTheGivenReader(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"http-client.env.json": `{"dev":{"a":"1"}}`})
	var asked []string
	ws := LoadWorkspaceEnv(filepath.Join(root, "a.http"), root, func(path string) ([]byte, error) {
		asked = append(asked, filepath.Base(path))
		return nil, os.ErrPermission
	})
	if len(ws.Files) != 0 || len(ws.Environments) != 0 {
		t.Error("nothing may be read behind the reader's back")
	}
	if len(asked) != len(WorkspaceEnvFiles) {
		t.Errorf("asked for %v", asked)
	}
}

func TestMaskedHidesOnlyPrivateValues(t *testing.T) {
	ws := newWorkspaceEnv()
	if err := ws.apply(EnvJSONFile, []byte(`{"dev":{"baseUrl":"http://dev","token":"public-placeholder"}}`)); err != nil {
		t.Fatal(err)
	}
	if err := ws.apply(PrivateEnvFile, []byte(`{"$shared":{"org":"secret-org-id"},"dev":{"token":"real-token-value"}}`)); err != nil {
		t.Fatal(err)
	}
	masked := ws.Masked()
	if masked.Environments["dev"]["baseUrl"] != "http://dev" {
		t.Error("public values stay readable")
	}
	if masked.Environments["dev"]["token"] != redactedText || masked.Variables["org"] != redactedText {
		t.Errorf("private values must be masked: %v %v", masked.Environments, masked.Variables)
	}
	if ws.Environments["dev"]["token"] != "real-token-value" {
		t.Error("masking must not change the original")
	}
}

func TestRunnerPrefersTheFileOverTheWorkspace(t *testing.T) {
	ws := newWorkspaceEnv()
	_ = ws.apply(EnvJSONFile, []byte(`{"$shared":{"shared":"ws","both":"ws"},"dev":{"baseUrl":"http://ws-dev","only":"ws-only"},"prod":{"baseUrl":"http://ws-prod"}}`))
	parsed := ParseHttpFile("@both = file\n@baseUrl = http://file-global\n@env.dev.only = file-only\n\nGET {{baseUrl}}\n")

	runner := NewRunner(&Options{Environment: "dev"}, "test")
	runner.LoadFile(parsed)
	runner.LoadWorkspace(ws)

	for expr, want := range map[string]string{
		"{{baseUrl}}": "http://ws-dev", // an environment beats a file global
		"{{only}}":    "file-only",     // the file's environment beats the workspace's
		"{{both}}":    "file",
		"{{shared}}":  "ws",
	} {
		if got := runner.resolveVariables(expr); got != want {
			t.Errorf("%s = %q, want %q", expr, got, want)
		}
	}
	runner.SetEnvironment("prod")
	if got := runner.resolveVariables("{{baseUrl}}"); got != "http://ws-prod" {
		t.Errorf("after switching: %q", got)
	}
	if len(parsed.Environments["dev"]) != 1 || len(parsed.Variables) != 2 {
		t.Error("the parsed file must not be modified")
	}
}

func TestPrivateValuesAreRedactedFromResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"echo":"` + r.Header.Get("X-Token") + `"}`))
	}))
	defer server.Close()

	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"http-client.env.json":         `{"dev":{"baseUrl":"` + server.URL + `"}}`,
		"http-client.private.env.json": `{"dev":{"token":"super-private-token"}}`,
		"api/echo.http":                "### echo\n# @name echo\nGET {{baseUrl}}/echo\nX-Token: {{token}}\n",
	})
	file := filepath.Join(root, "api", "echo.http")
	content, _ := os.ReadFile(file)
	parsed := ParseHttpFile(string(content))

	runner := NewRunner(&Options{File: file, Environment: "dev"}, "test")
	runner.LoadFile(parsed)
	runner.LoadWorkspace(LoadWorkspaceEnv(file, root, nil))
	results, err := RunSelected(parsed, runner, nil)
	if err != nil || len(results) != 1 {
		t.Fatalf("results=%v err=%v", results, err)
	}
	got := results[0]
	if got.Status != 200 || !strings.Contains(got.Body, "super-private-token") {
		t.Fatalf("the request should have carried the token: %+v", got)
	}
	if strings.Contains(got.Request.Headers["X-Token"], "super-private-token") {
		t.Error("the sent request shown to the user must not contain the private value")
	}
	if redacted := runner.RedactResult(got); strings.Contains(redacted.Body, "super-private-token") {
		t.Error("a report must not contain the private value")
	}
}

func TestParseDotEnv(t *testing.T) {
	got := parseDotEnv("# comment\nA=1\n B = two words \nexport C='single # kept'\nD=\"line\\nbreak\"\nE=\nbad line\n1X Y=z\nF=a=b\n")
	want := map[string]string{"A": "1", "B": "two words", "C": "single # kept", "D": "line\nbreak", "E": "", "F": "a=b"}
	if len(got) != len(want) {
		t.Errorf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestDependsOnARequestInAnotherFile(t *testing.T) {
	logins := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			logins++
			_, _ = w.Write([]byte(`{"token":"tok-123"}`))
		case "/broken":
			w.WriteHeader(500)
		default:
			_, _ = w.Write([]byte(`{"auth":"` + r.Header.Get("Authorization") + `","via":"` + r.Header.Get("X-Via") + `"}`))
		}
	}))
	defer server.Close()

	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"http-client.env.json": `{"dev":{"baseUrl":"` + server.URL + `"}}`,
		"auth/login.http":      "@loginPath = /login\n\n### \n# @name login\nPOST {{baseUrl}}{{loginPath}}\n\n> {\n  setVar('viaScript', 'yes');\n}\n\n###\n# @name broken\nGET {{baseUrl}}/broken\n",
		"orders/list.http":     "# @name first\n@depends ../auth/login.http#login\nGET {{baseUrl}}/orders\nAuthorization: Bearer {{login.response.body.token}}\nX-Via: {{viaScript}}\n\n###\n# @name second\n@depends ../auth/login.http#login\nGET {{baseUrl}}/orders/2\nAuthorization: Bearer {{login.response.body.token}}\n\n###\n# @name doomed\n@depends ../auth/login.http#broken\nGET {{baseUrl}}/never\n\n###\n# @name lost\n@depends ../auth/login.http#nope\nGET {{baseUrl}}/never\n\n###\n# @name loop\n@depends ../orders/list.http#loop\nGET {{baseUrl}}/never\n",
	})
	file := filepath.Join(root, "orders", "list.http")
	content, _ := os.ReadFile(file)
	parsed := ParseHttpFile(string(content))
	runner := NewRunner(&Options{File: file, Environment: "dev"}, "test")
	runner.LoadFile(parsed)
	runner.UseWorkspace(root, nil)

	results, err := RunSelected(parsed, runner, nil)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]ResponseResult{}
	for _, r := range results {
		byName[r.RequestName] = r
	}
	if logins != 1 {
		t.Errorf("the shared login ran %d times, want once", logins)
	}
	for _, name := range []string{"first", "second"} {
		if got := byName[name]; got.Status != 200 || !strings.Contains(got.Body, "Bearer tok-123") {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if !strings.Contains(byName["first"].Body, `"via":"yes"`) {
		t.Errorf("a variable set by the other file's script should be visible: %s", byName["first"].Body)
	}
	if got := byName["login"]; got.Status != 200 {
		t.Errorf("the imported request's result should be reported: %+v", got)
	}
	for name, want := range map[string]string{"doomed": "did not succeed", "lost": `no request named "nope"`, "loop": "leads back to itself"} {
		if got := byName[name]; !got.Skipped || !strings.Contains(got.Error, want) {
			t.Errorf("%s: skipped=%v error=%q, want %q", name, got.Skipped, got.Error, want)
		}
	}
	// The other file's variables must not leak into this one afterwards.
	if got := runner.resolveVariables("{{loginPath}}"); got != "{{loginPath}}" {
		t.Errorf("loginPath leaked: %q", got)
	}
}

// A runner whose file access is confined (the MCP server) runs files someone
// else may have written, so it must not hand them a password manager.
func TestConfinedRunnerRefusesSecretStores(t *testing.T) {
	confined := NewRunner(&Options{}, "test")
	confined.SetTransport(engine.Input{Options: engine.Options{ReadFile: func(string) ([]byte, error) { return []byte("from-file-1234"), nil }}})
	if _, ok := confined.lookupExternalSecret("op://Private/bank/password"); ok || !strings.Contains(confined.secretProblem, "not allowed") {
		t.Errorf("op:// should be refused, got ok=%v problem=%q", ok, confined.secretProblem)
	}
	for _, ref := range []string{"vault://secret/data/x#y", "aws-sm://prod/db"} {
		if _, ok := confined.lookupExternalSecret(ref); ok {
			t.Errorf("%s should be refused", ref)
		}
	}
	if v, ok := confined.lookupExternalSecret("file://token.txt"); !ok || v != "from-file-1234" {
		t.Errorf("file:// goes through the confined reader and stays available: %q %v", v, ok)
	}

	// With the flag nothing is filtered. (No op:// lookup here: that would
	// start the real 1Password CLI on a developer's machine.)
	allowed := NewRunner(&Options{}, "test")
	allowed.SetTransport(engine.Input{Options: engine.Options{ReadFile: func(string) ([]byte, error) { return []byte("x"), nil }}})
	allowed.AllowSecretStores = true
	allowed.lookupExternalSecret("file://token.txt")
	if allowed.secretStore.Providers != nil {
		t.Errorf("providers = %v, want no filter", allowed.secretStore.Providers)
	}
}

// A relative file:// secret belongs to the folder of the request file in use,
// which changes while a dependency from another folder runs.
func TestFileSecretsFollowTheRequestFolder(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"a/token.txt": "token-of-folder-a", "b/token.txt": "token-of-folder-b"})
	runner := NewRunner(&Options{File: filepath.Join(root, "a", "x.http")}, "test")
	if got := runner.ResolveForTest("{{secret:file://token.txt}}"); got != "token-of-folder-a" {
		t.Fatalf("got %q", got)
	}
	runner.baseDir = filepath.Join(root, "b")
	if got := runner.ResolveForTest("{{secret:file://token.txt}}"); got != "token-of-folder-b" {
		t.Errorf("the second folder got the first folder's secret: %q", got)
	}
}

// The desktop app builds what it shows from the step callback alone.
func TestStepsFromAnotherFileReachTheCallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"token":"abc"}`))
	}))
	defer server.Close()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"auth/login.http": "# @name login\nGET " + server.URL + "/login\n",
		"api/me.http":     "@name me\n@depends ../auth/login.http#login\nGET " + server.URL + "/me\n",
	})
	file := filepath.Join(root, "api", "me.http")
	content, _ := os.ReadFile(file)
	parsed := ParseHttpFile(string(content))
	runner := NewRunner(&Options{File: file}, "test")
	runner.LoadFile(parsed)
	type step struct {
		index        int
		name, source string
	}
	var seen []step
	if _, err := RunRequests(parsed.Requests, runner, []int{0}, func(i int, r ResponseResult) {
		seen = append(seen, step{i, r.RequestName, r.Source})
	}); err != nil {
		t.Fatal(err)
	}
	want := []step{{-1, "login", "../auth/login.http"}, {0, "me", ""}}
	if len(seen) != 2 || seen[0] != want[0] || seen[1] != want[1] {
		t.Errorf("steps = %+v, want %+v", seen, want)
	}
}
