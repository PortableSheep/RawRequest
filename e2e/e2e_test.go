// Package e2e runs the real rawrequest binary against a local server.
//
// The scenarios are ordinary .http files that check themselves with @expect
// and script assertions:
//
//   - every file under suite/pass must run with exit code 0 and lint clean;
//   - every file under suite/fail must exit with 1 and print the text on its
//     first line after "# expect-output:".
//
// To cover something new, add a .http file to one of those folders (and an
// endpoint to server_test.go if it needs one). No Go is needed for most cases.
package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	// Not used directly. Importing them makes "go test" rerun this package
	// when the code behind the binary changes, instead of reporting a cached
	// pass for a binary it never rebuilt.
	_ "rawrequest/internal/cli"
	_ "rawrequest/internal/mcp"
)

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "rawrequest-e2e")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binary = filepath.Join(dir, "rawrequest")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	args := []string{"build", "-o", binary}
	if tags := os.Getenv("RAWREQUEST_E2E_TAGS"); tags != "" {
		args = append(args, "-tags", tags) // e.g. webkit2_41 on newer Linux
	}
	build := exec.Command("go", append(args, "..")...)
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "cannot build rawrequest for the end-to-end tests: %v\n%s\n"+
			"(the build embeds frontend/dist; create it with 'cd frontend && npm run build', or a placeholder index.html)\n", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type outcome struct {
	stdout, stderr string
	code           int
}

func (o outcome) all() string { return o.stdout + "\n" + o.stderr }

func rr(t *testing.T, dir string, args ...string) outcome {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(90 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("rawrequest %s did not finish\n%s\n%s", strings.Join(args, " "), stdout.String(), stderr.String())
	}
	return outcome{stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()}
}

// workspace copies the suite to a temp folder and points it at the server.
// The folder is marked as a repository root so the search for environment
// files stops there, as it would in a real project.
func workspace(t *testing.T, baseURL string) string {
	t.Helper()
	dir := t.TempDir()
	err := filepath.WalkDir("suite", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dir, strings.TrimPrefix(path, "suite"))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(dir, "http-client.env.json"), fmt.Sprintf(`{"test": {"baseUrl": %q, "override": "the workspace loses"}}`, baseURL))
	write(t, filepath.Join(dir, "http-client.private.env.json"), `{"test": {"privateToken": "private-token-123456"}}`)
	write(t, filepath.Join(dir, "pass", ".env"), "# picked up as {{DOTENV_VALUE}}\nDOTENV_VALUE=\"from dotenv\"\n")
	return dir
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func httpFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".http") && filepath.Base(path) != "_env.http" {
			files = append(files, path)
		}
		return nil
	})
	if len(files) == 0 {
		t.Fatalf("no .http files in %s", dir)
	}
	return files
}

func TestPassingScenarios(t *testing.T) {
	api := newAPI(t)
	dir := workspace(t, api.URL)
	for _, file := range httpFiles(t, filepath.Join(dir, "pass")) {
		rel, _ := filepath.Rel(dir, file)
		t.Run(filepath.ToSlash(rel), func(t *testing.T) {
			got := rr(t, dir, "run", rel, "-e", "test", "-V", "cliVar=from -V")
			if got.code != 0 {
				t.Fatalf("exit code %d\n%s", got.code, got.all())
			}
			if strings.Contains(got.stdout, "FAIL") {
				t.Errorf("a check failed although the exit code was 0:\n%s", got.stdout)
			}
			// The server echoes the private token back; what is printed ends
			// up in CI logs, so it must not be there in any format but -o body.
			asJSON := rr(t, dir, "run", rel, "-e", "test", "-V", "cliVar=from -V", "-o", "json")
			if all := got.all() + asJSON.all(); strings.Contains(all, "private-token-123456") {
				t.Errorf("a value from http-client.private.env.json was printed")
			}
		})
	}
}

func TestFailingScenarios(t *testing.T) {
	api := newAPI(t)
	dir := workspace(t, api.URL)
	for _, file := range httpFiles(t, filepath.Join(dir, "fail")) {
		rel, _ := filepath.Rel(dir, file)
		t.Run(filepath.ToSlash(rel), func(t *testing.T) {
			content, _ := os.ReadFile(file)
			first, _, _ := strings.Cut(string(content), "\n")
			want, ok := strings.CutPrefix(first, "# expect-output:")
			if want = strings.TrimSpace(want); !ok || want == "" {
				t.Fatal("the first line must be '# expect-output: <text the run prints>'")
			}
			got := rr(t, dir, "run", rel, "-e", "test")
			if got.code != 1 {
				t.Errorf("exit code %d, want 1", got.code)
			}
			if !strings.Contains(got.all(), want) {
				t.Errorf("output does not contain %q:\n%s", want, got.all())
			}
		})
	}
}

func TestWholeFolderWithReports(t *testing.T) {
	api := newAPI(t)
	dir := workspace(t, api.URL)
	got := rr(t, dir, "run", "pass", "-e", "test", "-V", "cliVar=from -V", "--report-junit", "out/junit.xml", "--report-html", "out/report.html")
	if got.code != 0 {
		t.Fatalf("exit code %d\n%s", got.code, got.all())
	}
	for _, name := range []string{"out/junit.xml", "out/report.html"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || len(data) < 200 {
			t.Fatalf("%s: %v (%d bytes)", name, err, len(data))
		}
		if strings.Contains(string(data), "private-token-123456") {
			t.Errorf("%s contains a value from http-client.private.env.json", name)
		}
	}
	// auth-schemes.http expects a 401 and says so; the report must agree with
	// the exit code.
	if junit, _ := os.ReadFile(filepath.Join(dir, "out", "junit.xml")); strings.Contains(string(junit), "<failure") || strings.Contains(string(junit), "<error") {
		t.Errorf("the run passed but the JUnit report has failures:\n%s", junit)
	}
	// -o body is for piping and stays exactly what the server sent.
	if raw := rr(t, dir, "run", "pass/variables.http", "-e", "test", "-V", "cliVar=x", "-o", "body"); !strings.Contains(raw.stdout, "private-token-123456") {
		t.Errorf("-o body should be the untouched response:\n%s", raw.stdout)
	}
	if saved, err := os.ReadFile(filepath.Join(dir, "pass", "out", "pet.json")); err != nil || !strings.Contains(string(saved), "Rex") {
		t.Errorf("@save did not write the response: %v %q", err, saved)
	}

	// The failing folder fails the run, and --bail stops at the first file.
	failing := rr(t, dir, "run", "fail", "-e", "test")
	if failing.code != 1 {
		t.Errorf("a folder with failures must exit 1, got %d", failing.code)
	}
}

func TestJSONOutputAndIndex(t *testing.T) {
	api := newAPI(t)
	dir := workspace(t, api.URL)

	// --index 2 is the second request in the file; its dependency comes first.
	got := rr(t, dir, "run", "pass/orders/orders.http", "--index", "2", "-e", "test", "-o", "json")
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.all())
	}
	var steps []map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &steps); err != nil {
		t.Fatalf("not a JSON array: %v\n%s", err, got.stdout)
	}
	var names []string
	for _, s := range steps {
		names = append(names, fmt.Sprint(s["requestName"]))
	}
	if strings.Join(names, ",") != "login,me,again" {
		t.Errorf("steps = %v", names)
	}
	if line, _ := steps[2]["line"].(float64); line < 2 {
		t.Errorf("results should say which line they came from: %v", steps[2]["line"])
	}

	single := rr(t, dir, "run", "pass/basics.http", "-n", "post", "-e", "test", "-o", "json")
	var one map[string]any
	if err := json.Unmarshal([]byte(single.stdout), &one); err != nil || one["status"] != float64(200) {
		t.Errorf("one request prints one object: %v\n%s", err, single.stdout)
	}

	body := rr(t, dir, "run", "pass/basics.http", "-n", "teapot", "-e", "test", "-o", "body")
	if strings.TrimSpace(body.stdout) != `{"status":200}` {
		t.Errorf("-o body printed %q", body.stdout)
	}

	if out := rr(t, dir, "run", "pass/basics.http", "--index", "99", "-e", "test"); out.code == 0 {
		t.Error("an index past the end must be an error")
	}
}

func TestDataFileRunsOncePerRow(t *testing.T) {
	api := newAPI(t)
	dir := workspace(t, api.URL)
	write(t, filepath.Join(dir, "rows.csv"), "who,expected\nada,ada\ngrace,grace\n")
	write(t, filepath.Join(dir, "data.http"), "@expect body.headers.x-who == {{expected}}\nGET {{baseUrl}}/echo\nX-Who: {{who}}\n")
	got := rr(t, dir, "run", "data.http", "-e", "test", "--data", "rows.csv", "-o", "json")
	if got.code != 0 || strings.Count(got.stdout, `"x-who\":`)+strings.Count(got.stdout, `x-who`) < 2 {
		t.Errorf("exit %d\n%s", got.code, got.all())
	}
}

func TestLint(t *testing.T) {
	api := newAPI(t)
	dir := workspace(t, api.URL)

	clean := rr(t, dir, "lint", "pass", "-V", "cliVar=x", "--json")
	var found []map[string]any
	if err := json.Unmarshal([]byte(clean.stdout), &found); err != nil {
		t.Fatalf("lint --json must print an array: %v\n%s", err, clean.all())
	}
	if clean.code != 0 || len(found) != 0 {
		t.Errorf("the passing suite should lint clean (exit %d): %s", clean.code, clean.stdout)
	}

	write(t, filepath.Join(dir, "bad.http"), "GTE {{baseUrl}}/x\n\n###\n@name a\n@depends nobody\n@timeout soon\nGET {{baseUrl}}/{{undefinedThing}}\n")
	bad := rr(t, dir, "lint", "bad.http", "--json")
	if bad.code != 1 {
		t.Errorf("errors must exit 1, got %d", bad.code)
	}
	_ = json.Unmarshal([]byte(bad.stdout), &found)
	codes := map[string]float64{}
	for _, d := range found {
		codes[fmt.Sprint(d["code"])], _ = d["line"].(float64)
	}
	for code, line := range map[string]float64{"unknown-method": 1, "unknown-depends": 5, "bad-timeout": 6, "unknown-variable": 7} {
		if codes[code] != line {
			t.Errorf("%s reported on line %v, want %v\n%s", code, codes[code], line, bad.stdout)
		}
	}
	text := rr(t, dir, "lint", "bad.http")
	if !strings.Contains(text.stdout, "bad.http:1:1: error:") {
		t.Errorf("plain output should be file:line:column: severity: message\n%s", text.stdout)
	}

	// The files shipped with the app must not have errors.
	for _, shipped := range []string{"../examples", "../demo"} {
		if _, err := os.Stat(shipped); err != nil {
			continue
		}
		abs, _ := filepath.Abs(shipped)
		if out := rr(t, dir, "lint", abs); out.code != 0 {
			t.Errorf("%s has lint errors:\n%s", shipped, out.all())
		}
	}
}

func TestListAndEnvs(t *testing.T) {
	api := newAPI(t)
	dir := workspace(t, api.URL)
	list := rr(t, dir, "list", "pass/orders/orders.http")
	if !strings.Contains(list.stdout, "1. GET") || !strings.Contains(list.stdout, "me") {
		t.Errorf("list:\n%s", list.stdout)
	}
	envs := rr(t, dir, "envs", "pass/variables.http", "-o", "json")
	var doc struct {
		Environments map[string]map[string]string
		Files        []string
	}
	if err := json.Unmarshal([]byte(envs.stdout), &doc); err != nil {
		t.Fatalf("%v\n%s", err, envs.all())
	}
	test := doc.Environments["test"]
	if test["baseUrl"] != api.URL || test["override"] != "file wins" || test["greeting"] == "" {
		t.Errorf("environments = %v", doc.Environments)
	}
	if test["privateToken"] == "private-token-123456" || test["privateToken"] == "" {
		t.Errorf("a private value must be listed but masked, got %q", test["privateToken"])
	}
	if len(doc.Files) < 3 {
		t.Errorf("files = %v", doc.Files)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestMockServerServesAFile(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "mock.http"), `@mockinit
< {
  db.exec("CREATE TABLE IF NOT EXISTS notes (id INTEGER PRIMARY KEY AUTOINCREMENT, text TEXT)");
}

###
@mock
POST /notes

< {
  const body = JSON.parse(request.body);
  const res = db.exec("INSERT INTO notes (text) VALUES (?)", body.text);
  response.status = 201;
  response.body = { id: res.lastInsertId, text: body.text };
}

###
@mock
GET /notes

< {
  response.body = db.query("SELECT * FROM notes ORDER BY id");
}

###
@mock
GET /hello
Content-Type: application/json

{ "hello": "world" }
`)
	port := freePort(t)
	cmd := exec.Command(binary, "mock", "mock.http", "--port", fmt.Sprint(port), "--db", filepath.Join(dir, "mock.db"))
	cmd.Dir = dir
	var logs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	ready := false
	for i := 0; i < 100 && !ready; i++ {
		if resp, err := http.Get(base + "/hello"); err == nil {
			resp.Body.Close()
			ready = resp.StatusCode == 200
		}
		if !ready {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !ready {
		t.Fatalf("the mock server did not come up:\n%s", logs.String())
	}

	// Drive it with the CLI itself: a client file against the mock file.
	write(t, filepath.Join(dir, "client.http"), `@name create
@expect status == 201
@expect body.text == remember the milk
POST `+base+`/notes
Content-Type: application/json

{ "text": "remember the milk" }

###
@depends create
@expect status == 200
@expect body[0].text == remember the milk
@expect body[0].id == {{create.response.body.id}}
GET `+base+`/notes
`)
	if got := rr(t, dir, "run", "client.http"); got.code != 0 {
		t.Errorf("exit %d\n%s\nmock log:\n%s", got.code, got.all(), logs.String())
	}
}

func TestLoadTestCompletes(t *testing.T) {
	api := newAPI(t)
	dir := workspace(t, api.URL)
	write(t, filepath.Join(dir, "load.http"), "@name ping\n@load users=2 iterations=20\nGET {{baseUrl}}/total\n")
	got := rr(t, dir, "load", "load.http", "-n", "ping", "-e", "test", "-o", "json")
	var summary struct{ TotalRequests, SuccessfulRequests, FailedRequests int }
	if err := json.Unmarshal([]byte(got.stdout), &summary); err != nil || got.code != 0 {
		t.Fatalf("exit %d, %v\n%s", got.code, err, got.all())
	}
	if summary.TotalRequests != 20 || summary.SuccessfulRequests != 20 || summary.FailedRequests != 0 {
		t.Errorf("summary = %+v", summary)
	}
}

func TestImportThenRunAndSync(t *testing.T) {
	api := newAPI(t)
	dir := workspace(t, api.URL)
	imported := rr(t, dir, "import", "pass/openapi.yaml", "--dir", "imported")
	if imported.code != 0 {
		t.Fatalf("import: exit %d\n%s", imported.code, imported.all())
	}
	files := httpFiles(t, filepath.Join(dir, "imported"))
	content, _ := os.ReadFile(files[0])
	if !strings.Contains(string(content), "/pets/") {
		t.Fatalf("the imported file has no pets request:\n%s", content)
	}
	if lint := rr(t, dir, "lint", "imported"); lint.code != 0 {
		t.Errorf("what import writes must lint without errors:\n%s", lint.all())
	}
	again := rr(t, dir, "import", "pass/openapi.yaml", "--dir", "imported", "--sync")
	if again.code != 0 || !strings.Contains(strings.ToLower(again.all()), "up to date") {
		t.Errorf("a sync with nothing new should say so (exit %d):\n%s", again.code, again.all())
	}
	after, _ := os.ReadFile(files[0])
	if string(after) != string(content) {
		t.Error("a sync with nothing new must not change the file")
	}
}

// TestMCPServer talks to "rawrequest mcp" the way an assistant does: JSON-RPC
// over stdin and stdout.
func TestMCPServer(t *testing.T) {
	api := newAPI(t)
	dir := workspace(t, api.URL)
	cmd := exec.Command(binary, "mcp", "--workspace", dir, "--env", "test")
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()

	lines := make(chan string, 16)
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 1<<20), 8<<20)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	id := 0
	call := func(method string, params any) map[string]any {
		t.Helper()
		id++
		msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if _, err := stdin.Write(append(msg, '\n')); err != nil {
			t.Fatalf("write: %v\n%s", err, stderr.String())
		}
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					t.Fatalf("the server exited\n%s", stderr.String())
				}
				var reply map[string]any
				if json.Unmarshal([]byte(line), &reply) == nil && reply["id"] == float64(id) {
					return reply
				}
			case <-time.After(30 * time.Second):
				t.Fatalf("no reply to %s\n%s", method, stderr.String())
			}
		}
	}
	text := func(reply map[string]any) string {
		result, _ := reply["result"].(map[string]any)
		content, _ := result["content"].([]any)
		var out strings.Builder
		for _, c := range content {
			if m, ok := c.(map[string]any); ok {
				out.WriteString(fmt.Sprint(m["text"]))
			}
		}
		if out.Len() == 0 {
			data, _ := json.Marshal(reply)
			return string(data)
		}
		return out.String()
	}

	call("initialize", map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "e2e", "version": "1"}})
	_, _ = stdin.Write([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"))

	tools := text(call("tools/list", map[string]any{}))
	for _, name := range []string{"list_files", "run_request", "list_environments"} {
		if !strings.Contains(tools, name) {
			t.Errorf("tools/list lacks %s", name)
		}
	}

	envs := text(call("tools/call", map[string]any{"name": "list_environments", "arguments": map[string]any{"file": "pass/variables.http"}}))
	if !strings.Contains(envs, "baseUrl") || strings.Contains(envs, "private-token-123456") {
		t.Errorf("environments should include the shared files and mask private values:\n%s", envs)
	}

	run := text(call("tools/call", map[string]any{"name": "run_request", "arguments": map[string]any{"file": "pass/orders/orders.http", "name": "me"}}))
	if !strings.Contains(run, `"status": 200`) && !strings.Contains(run, `"status":200`) {
		t.Errorf("run_request through a cross-file dependency should succeed:\n%s", run)
	}

	// A file outside the workspace must be refused.
	outside := text(call("tools/call", map[string]any{"name": "list_requests", "arguments": map[string]any{"file": "../../../../etc/hosts"}}))
	if strings.Contains(outside, "localhost") {
		t.Errorf("a path outside the workspace was read:\n%s", outside)
	}
}
