package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	sh "rawrequest/internal/scripthelpers"
	"strings"
	"testing"
	"time"
)

func TestExecuteRequest_SetsDefaultsAndReturnsResponse(t *testing.T) {
	var seenUA, seenContentType string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUA = r.Header.Get("User-Agent")
		seenContentType = r.Header.Get("Content-Type")
		w.Header().Set("X-Test", "ok")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("done"))
	}))
	t.Cleanup(srv.Close)

	runner := NewRunner(&Options{
		Variables: make(map[string]string),
		Timeout:   0,
	}, "test-version")
	result := runner.ExecuteRequest(Request{
		Name:   "req",
		Method: http.MethodPost,
		URL:    srv.URL,
		Body:   `{"a":1}`,
	})

	if result.Error != "" {
		t.Fatalf("unexpected error: %s", result.Error)
	}
	if result.Status != http.StatusAccepted {
		t.Fatalf("status = %d", result.Status)
	}
	if result.StatusText != "202 Accepted" {
		t.Fatalf("status text = %q", result.StatusText)
	}
	if result.Body != "done" {
		t.Fatalf("body = %q", result.Body)
	}
	if result.Headers["x-test"] != "ok" {
		t.Fatalf("headers = %#v", result.Headers)
	}
	if seenUA != "RawRequest/test-version" {
		t.Fatalf("user-agent = %q", seenUA)
	}
	if seenContentType != "application/json" {
		t.Fatalf("content-type = %q", seenContentType)
	}
	if result.Timing.Total < 0 {
		t.Fatalf("timing = %#v", result.Timing)
	}
}

func TestExecuteRequest_TimeoutError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(1500 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	runner := NewRunner(&Options{
		Variables: make(map[string]string),
		Timeout:   1,
	}, "test-version")
	result := runner.ExecuteRequest(Request{
		Method: http.MethodGet,
		URL:    srv.URL,
	})

	if !strings.HasPrefix(result.Error, "Request failed: ") {
		t.Fatalf("error = %q", result.Error)
	}
}

func TestExecuteRequest_UsesPerRequestTimeoutWhenPresent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	runner := NewRunner(&Options{
		Variables: make(map[string]string),
		Timeout:   10,
	}, "test-version")
	result := runner.ExecuteRequest(Request{
		Method:  http.MethodGet,
		URL:     srv.URL,
		Timeout: 100,
	})

	if !strings.HasPrefix(result.Error, "Request failed: ") {
		t.Fatalf("error = %q", result.Error)
	}
}

func TestExecuteRequest_PreScriptSetsVariable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Token") != "from-script" {
			t.Errorf("expected X-Token header 'from-script', got %q", r.Header.Get("X-Token"))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)

	runner := NewRunner(&Options{
		Variables: make(map[string]string),
	}, "test")
	result := runner.ExecuteRequest(Request{
		Name:   "test",
		Method: http.MethodGet,
		URL:    srv.URL,
		Headers: map[string]string{
			"X-Token": "{{token}}",
		},
		PreScript: `< {
  setVar('token', 'from-script');
  setHeader('X-Token', 'from-script');
  console.log('pre-script ran');
}`,
	})

	if result.Error != "" {
		t.Fatalf("unexpected error: %s", result.Error)
	}
	if len(result.ScriptLogs) == 0 {
		t.Fatal("expected script logs from pre-script")
	}
	if result.ScriptLogs[0].Message != "pre-script ran" {
		t.Errorf("expected log message 'pre-script ran', got %q", result.ScriptLogs[0].Message)
	}
	if result.ScriptLogs[0].Source != "pre:test" {
		t.Errorf("expected log source 'pre:test', got %q", result.ScriptLogs[0].Source)
	}
	// Verify setVar persisted
	if runner.GetVariables()["token"] != "from-script" {
		t.Errorf("expected variable 'token'='from-script', got %q", runner.GetVariables()["token"])
	}
}

func TestExecuteRequest_PostScriptAccessesResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"token":"abc123"}`))
	}))
	t.Cleanup(srv.Close)

	runner := NewRunner(&Options{
		Variables: make(map[string]string),
	}, "test")
	result := runner.ExecuteRequest(Request{
		Name:   "login",
		Method: http.MethodGet,
		URL:    srv.URL,
		PostScript: `> {
  console.log('status: ' + response.status);
  setVar('authToken', response.json.token);
}`,
	})

	if result.Error != "" {
		t.Fatalf("unexpected error: %s", result.Error)
	}
	if len(result.ScriptLogs) == 0 {
		t.Fatal("expected script logs from post-script")
	}
	if result.ScriptLogs[0].Message != "status: 200" {
		t.Errorf("expected 'status: 200', got %q", result.ScriptLogs[0].Message)
	}
	if runner.GetVariables()["authToken"] != "abc123" {
		t.Errorf("expected authToken='abc123', got %q", runner.GetVariables()["authToken"])
	}
}

func TestExecuteRequest_NoScriptsFlag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)

	runner := NewRunner(&Options{
		Variables: make(map[string]string),
		NoScripts: true,
	}, "test")
	result := runner.ExecuteRequest(Request{
		Name:   "test",
		Method: http.MethodGet,
		URL:    srv.URL,
		PreScript: `< {
  console.log('should not appear');
}`,
		PostScript: `> {
  console.log('should not appear');
}`,
	})

	if result.Error != "" {
		t.Fatalf("unexpected error: %s", result.Error)
	}
	if len(result.ScriptLogs) != 0 {
		t.Errorf("expected no script logs with noScripts=true, got %d", len(result.ScriptLogs))
	}
}

func TestResolveForTest_ExternalSecretURI(t *testing.T) {
	runner := NewRunner(&Options{
		Variables: make(map[string]string),
	}, "test")
	runner.SetSecretResolver(secretResolverFunc(func(env, key string) (string, error) {
		if env != "default" || key != "custom://api-token" {
			t.Fatalf("unexpected secret lookup env=%q key=%q", env, key)
		}
		return "external-api-token", nil
	}))

	got := runner.ResolveForTest("Authorization: Bearer {{secret:custom://api-token}}")
	if got != "Authorization: Bearer external-api-token" {
		t.Fatalf("ResolveForTest() = %q", got)
	}
}

type secretResolverFunc func(env, key string) (string, error)

func (f secretResolverFunc) GetSecret(env, key string) (string, error) {
	return f(env, key)
}

func TestVariablePrecedence(t *testing.T) {
	runner := NewRunner(&Options{Variables: map[string]string{"a": "cli"}, Environment: "dev"}, "test")
	runner.LoadFile(&ParsedHttpFile{
		Variables:    map[string]string{"a": "file", "b": "file", "c": "file", "nested": "{{b}}/x"},
		Environments: map[string]map[string]string{"dev": {"a": "env", "b": "env"}, "prod": {"b": "prod"}},
	})
	if got := runner.ResolveForTest("{{a}} {{b}} {{c}} {{nested}} {{env.prod.b}} {{variables.c}}"); got != "cli env file env/x prod file" {
		t.Fatalf("got %q", got)
	}
}

// Text that did not come from the user must never be expanded, or a server
// could read vault secrets by returning a placeholder.
func TestUntrustedValuesAreNotExpanded(t *testing.T) {
	runner := NewRunner(&Options{Variables: map[string]string{}}, "test")
	runner.SetSecretResolver(staticSecrets{"k": "hunter22"})
	runner.setFromScript("s", "{{secret:k}}")
	responses := map[string]map[string]interface{}{"login": {"status": 200, "body": `{"x":"{{secret:k}}"}`}}
	if got := runner.resolve("{{s}} {{login.response.body.x}} {{secret:k}}", responses); got != "{{secret:k}} {{secret:k}} hunter22" {
		t.Fatalf("got %q", got)
	}
}

type staticSecrets map[string]string

func (s staticSecrets) GetSecret(_, key string) (string, error) {
	if v, ok := s[key]; ok {
		return v, nil
	}
	return "", os.ErrNotExist
}

func TestUnresolvedVariablesStopTheRequest(t *testing.T) {
	sent := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { sent++ }))
	defer srv.Close()
	runner := NewRunner(&Options{}, "test")
	res := runner.ExecuteRequest(Request{Method: "GET", URL: srv.URL, Headers: map[string]string{"X": "{{nope}}"}})
	if sent != 0 || !strings.Contains(res.Error, "{{nope}}") {
		t.Fatalf("sent=%d error=%q", sent, res.Error)
	}
	res = runner.ExecuteRequest(Request{Method: "POST", URL: srv.URL, Body: "Hi {{name}}"})
	if sent != 1 || len(res.Warnings) != 1 {
		t.Fatalf("sent=%d warnings=%v", sent, res.Warnings)
	}
}

func TestRunawayScriptIsStopped(t *testing.T) {
	runner := NewRunner(&Options{Timeout: 5}, "test")
	runner.scriptTimeout = 100 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	start := time.Now()
	res := runner.ExecuteRequest(Request{Method: "GET", URL: srv.URL, PostScript: "while (true) {}"})
	if time.Since(start) > 3*time.Second || len(res.ScriptLogs) == 0 {
		t.Fatalf("took %s, logs %v", time.Since(start), res.ScriptLogs)
	}
}

func TestChainSkipsAfterFailedAssertionAndMissingDependency(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"id":[7]}`)) }))
	defer srv.Close()
	parsed := ParseHttpFile("### a\n@name a\nGET " + srv.URL + "\n\n> {\n  assert(false, 'no');\n}\n### b\n@name b\n@depends a\nGET " + srv.URL +
		"\n### c\n@name c\n@depends gone\nGET " + srv.URL + "\n### ok\n@name ok\nGET " + srv.URL + "\n### d\n@name d\n@depends ok, ok2\nGET " + srv.URL + "?id={{ok.response.body.id[0]}}\n### ok2\n@name ok2\nGET " + srv.URL)
	results, err := RunSelected(parsed, NewRunner(&Options{Timeout: 5}, "test"), nil)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]ResponseResult{}
	for _, r := range results {
		by[r.RequestName] = r
	}
	if !by["b"].Skipped || !strings.Contains(by["c"].Error, "gone") {
		t.Errorf("b=%+v c=%+v", by["b"], by["c"])
	}
	if by["d"].Status != 200 || !strings.HasSuffix(by["d"].URL, "?id=7") {
		t.Errorf("d=%+v", by["d"])
	}
}

func TestCompatibilityScripts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-A", "1")
		_, _ = w.Write([]byte(`{"id":7,"tags":["x"]}`))
	}))
	defer srv.Close()
	runner := NewRunner(&Options{Timeout: 5}, "test")
	res := runner.ExecuteRequest(Request{Method: "GET", URL: srv.URL, PostScript: `
pm.test('postman', () => {
  pm.response.to.have.status(200);
  pm.expect(pm.response.json().tags).to.include('x').and.to.have.lengthOf(1);
  pm.expect(pm.response.headers.get('x-a')).to.eql('1');
  pm.environment.set('id', pm.response.json().id);
});
test('bruno', function () { expect(res.getStatus()).to.equal(200); expect(res.body.id).to.not.equal(8); });
client.test('jetbrains', () => client.assert(response.status === 200, 'status'));
pm.test('fails', () => pm.expect(1).to.be.above(2));`})
	if len(res.Assertions) != 4 || res.FailedAssertions() != 1 || res.Assertions[3].Passed {
		t.Fatalf("assertions %+v logs %+v", res.Assertions, res.ScriptLogs)
	}
	if got := runner.ScriptVariables()["id"]; got != "7" {
		t.Fatalf("id = %q", got)
	}
}

func TestResolveForTest_SystemEnvVar(t *testing.T) {
	t.Setenv("RAWREQUEST_RUNNER_TEST_VAR", "from-os-env")
	runner := NewRunner(&Options{Variables: make(map[string]string)}, "test")

	got := runner.ResolveForTest("v={{env.RAWREQUEST_RUNNER_TEST_VAR}}")
	if got != "v=from-os-env" {
		t.Fatalf("expected system env var to resolve, got %q", got)
	}
}

func TestExecuteRequest_LogCallbackInvoked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)

	var callbackLogs []string
	runner := NewRunner(&Options{
		Variables: make(map[string]string),
	}, "test")
	runner.SetLogCallback(func(level, source, message string) {
		callbackLogs = append(callbackLogs, message)
	})

	result := runner.ExecuteRequest(Request{
		Name:   "test",
		Method: http.MethodGet,
		URL:    srv.URL,
		PostScript: `> {
  console.log('hello from callback');
  console.warn('warning msg');
}`,
	})

	if result.Error != "" {
		t.Fatalf("unexpected error: %s", result.Error)
	}
	if len(callbackLogs) != 2 {
		t.Fatalf("expected 2 callback invocations, got %d", len(callbackLogs))
	}
	if callbackLogs[0] != "hello from callback" {
		t.Errorf("expected 'hello from callback', got %q", callbackLogs[0])
	}
	// Also verify they appear in the result
	if len(result.ScriptLogs) != 2 {
		t.Fatalf("expected 2 script log entries, got %d", len(result.ScriptLogs))
	}
	if result.ScriptLogs[1].Level != "warn" {
		t.Errorf("expected level 'warn', got %q", result.ScriptLogs[1].Level)
	}
}

func TestCleanScript(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{"pre-script block", "< {\n  console.log('hi');\n}", "  console.log('hi');"},
		{"post-script block", "> {\n  setVar('a', '1');\n}", "  setVar('a', '1');"},
		{"empty script", "< {\n}", ""},
		{"no markers", "console.log('raw');", "console.log('raw');"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := sh.CleanScript(tt.input)
			if got != tt.expected {
				t.Errorf("CleanScript(%q) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

func TestExecuteRequest_CollectsAssertionsAcrossFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	t.Cleanup(srv.Close)

	runner := NewRunner(&Options{Variables: map[string]string{}}, "test")
	result := runner.ExecuteRequest(Request{
		Method: http.MethodGet,
		URL:    srv.URL,
		PostScript: `> {
  assert(response.status === 201, 'created');
  assert(response.json.id === 1, 'has id');
}`,
	})

	if len(result.Assertions) != 2 {
		t.Fatalf("assertions=%+v", result.Assertions)
	}
	if result.Assertions[0].Passed || !result.Assertions[1].Passed {
		t.Fatalf("assertions=%+v", result.Assertions)
	}
	if result.FailedAssertions() != 1 {
		t.Fatalf("FailedAssertions=%d want 1", result.FailedAssertions())
	}
}

func TestRunRequests_FailedAssertionExitsNonZero(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	write := func(script string) string {
		path := filepath.Join(t.TempDir(), "a.http")
		content := "GET " + srv.URL + "\n\n> {\n" + script + "\n}\n"
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	run := func(path string) int {
		return runRequests(&Options{
			Command:     CommandRun,
			File:        path,
			Output:      OutputQuiet,
			Environment: "default",
			Variables:   map[string]string{},
		}, "test")
	}

	if code := run(write("assert(response.status === 200, 'ok');")); code != 0 {
		t.Fatalf("passing assertion exit=%d want 0", code)
	}
	if code := run(write("assert(response.status === 404, 'not found');")); code != 1 {
		t.Fatalf("failing assertion exit=%d want 1", code)
	}
}
