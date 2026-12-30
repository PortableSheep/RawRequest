package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rawrequest/internal/cli"

	"github.com/mark3labs/mcp-go/mcp"
)

const testHTTPFile = `
@baseUrl = https://api.example.com
@token = test-token-123

@env.dev.baseUrl = https://dev.example.com
@env.prod.baseUrl = https://prod.example.com

###

@name listUsers
GET {{baseUrl}}/users
Authorization: Bearer {{token}}

###

@name createUser
POST {{baseUrl}}/users
Content-Type: application/json

{"name": "John", "email": "john@example.com"}

###

@name secretTest
GET {{baseUrl}}/secret
Authorization: Bearer {{secret:apiKey}}
`

// mockSecretResolver implements cli.SecretResolver for testing.
type mockSecretResolver struct {
	secrets map[string]map[string]string
}

func (m *mockSecretResolver) GetSecret(env, key string) (string, error) {
	if envSecrets, ok := m.secrets[env]; ok {
		if val, exists := envSecrets[key]; exists {
			return val, nil
		}
	}
	return "", fmt.Errorf("secret %s not found in %s", key, env)
}

func writeTestFile(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "test.http")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}
	return path
}

func TestHandleListRequests(t *testing.T) {
	filePath := writeTestFile(t, testHTTPFile)

	h := &handlers{
		workspace:   "/",
		defaultEnv:  "default",
		version:     "test",
		sessionVars: make(map[string]string),
	}

	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]interface{}{
		"file": filePath,
	}

	result, err := h.handleListRequests(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %v", result.Content)
	}

	// Parse the JSON response
	text := result.Content[0].(mcp.TextContent).Text
	var summaries []cli.RequestSummary
	if err := json.Unmarshal([]byte(text), &summaries); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if len(summaries) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(summaries))
	}

	// Verify request details
	if summaries[0].Name != "listUsers" {
		t.Errorf("expected first request name 'listUsers', got '%s'", summaries[0].Name)
	}
	if summaries[0].Method != "GET" {
		t.Errorf("expected GET method, got '%s'", summaries[0].Method)
	}
	if summaries[1].Name != "createUser" {
		t.Errorf("expected second request name 'createUser', got '%s'", summaries[1].Name)
	}
	if summaries[1].Method != "POST" {
		t.Errorf("expected POST method, got '%s'", summaries[1].Method)
	}
}

func TestHandleListRequestsFileNotFound(t *testing.T) {
	h := &handlers{
		workspace:   "/",
		defaultEnv:  "default",
		version:     "test",
		sessionVars: make(map[string]string),
	}

	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]interface{}{
		"file": "/nonexistent/file.http",
	}

	result, err := h.handleListRequests(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error for missing file")
	}
}

func TestHandleListEnvironments(t *testing.T) {
	filePath := writeTestFile(t, testHTTPFile)

	h := &handlers{
		workspace:   "/",
		defaultEnv:  "default",
		version:     "test",
		sessionVars: make(map[string]string),
	}

	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]interface{}{
		"file": filePath,
	}

	result, err := h.handleListEnvironments(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %v", result.Content)
	}

	text := result.Content[0].(mcp.TextContent).Text
	type envInfo struct {
		Name      string            `json:"name"`
		Variables map[string]string `json:"variables"`
	}
	var envs []envInfo
	if err := json.Unmarshal([]byte(text), &envs); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if len(envs) != 2 {
		t.Fatalf("expected 2 environments, got %d", len(envs))
	}

	// Check that dev and prod are present (order may vary)
	envMap := make(map[string]envInfo)
	for _, e := range envs {
		envMap[e.Name] = e
	}
	if _, ok := envMap["dev"]; !ok {
		t.Error("expected 'dev' environment")
	}
	if _, ok := envMap["prod"]; !ok {
		t.Error("expected 'prod' environment")
	}
	if envMap["dev"].Variables["baseUrl"] != "https://dev.example.com" {
		t.Errorf("expected dev baseUrl, got '%s'", envMap["dev"].Variables["baseUrl"])
	}
}

func TestHandleSetVariable(t *testing.T) {
	h := &handlers{
		workspace:   "/",
		defaultEnv:  "default",
		version:     "test",
		sessionVars: make(map[string]string),
	}

	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]interface{}{
		"key":   "myVar",
		"value": "myValue",
	}

	result, err := h.handleSetVariable(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %v", result.Content)
	}

	// Verify the variable is stored
	if h.sessionVars["myVar"] != "myValue" {
		t.Errorf("expected session var 'myVar'='myValue', got '%s'", h.sessionVars["myVar"])
	}
}

func TestHandleSetVariablePersistsAcrossCalls(t *testing.T) {
	h := &handlers{
		workspace:   "/",
		defaultEnv:  "default",
		version:     "test",
		sessionVars: make(map[string]string),
	}

	// Set two variables
	for _, pair := range [][2]string{{"a", "1"}, {"b", "2"}} {
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]interface{}{
			"key":   pair[0],
			"value": pair[1],
		}
		if _, err := h.handleSetVariable(context.Background(), req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	if h.sessionVars["a"] != "1" || h.sessionVars["b"] != "2" {
		t.Errorf("expected a=1, b=2; got a=%s, b=%s", h.sessionVars["a"], h.sessionVars["b"])
	}
}

func TestHandleRunRequestNotFound(t *testing.T) {
	filePath := writeTestFile(t, testHTTPFile)

	h := &handlers{
		workspace:   "/",
		defaultEnv:  "default",
		version:     "test",
		sessionVars: make(map[string]string),
	}

	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]interface{}{
		"file": filePath,
		"name": "nonExistent",
	}

	result, err := h.handleRunRequest(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected tool error for missing request")
	}
	text := result.Content[0].(mcp.TextContent).Text
	if !contains(text, "nonExistent") {
		t.Errorf("error message should mention request name, got: %s", text)
	}
}

// TestHandleRunRequest_SingleRequestWithoutDependsReturnsSingleObject locks
// in the backward-compatible JSON shape: run_request historically returned
// one JSON object (not an array) since it only ever ran a single request.
// Now that it runs the full @depends chain via cli.RunSelected, a request
// with no dependencies must still expand to a one-element chain and keep
// returning a single object, so existing callers/integrations are
// unaffected.
func TestHandleRunRequest_SingleRequestWithoutDependsReturnsSingleObject(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)

	content := fmt.Sprintf(`
###

@name solo
GET %s
`, srv.URL)
	filePath := writeTestFile(t, content)

	h := &handlers{
		workspace:   "/",
		defaultEnv:  "default",
		version:     "test",
		sessionVars: make(map[string]string),
	}

	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]interface{}{
		"file": filePath,
		"name": "solo",
	}

	result, err := h.handleRunRequest(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %v", result.Content)
	}

	text := result.Content[0].(mcp.TextContent).Text
	var single cli.ResponseResult
	if err := json.Unmarshal([]byte(text), &single); err != nil {
		t.Fatalf("expected a single JSON object for a request with no @depends, got %s (%v)", text, err)
	}
	if single.RequestName != "solo" || single.Status != http.StatusOK {
		t.Fatalf("unexpected result: %+v", single)
	}
}

// TestHandleRunRequest_ExecutesDependencyChainAndResolvesResponse is a
// characterization test for the fix to a real MCP gap: run_request
// previously executed only the single named request (requests[0]),
// completely ignoring @depends. This locks in the new behavior: running a
// request that @depends on another now executes the dependency first,
// shares a positional response store so the dependent can reference the
// dependency's response via {{requestN.response...}} (matching Desktop's
// requestchain.Execute / templating.Resolve conventions), and returns the
// full chain as a JSON array in execution order.
func TestHandleRunRequest_ExecutesDependencyChainAndResolvesResponse(t *testing.T) {
	loginSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"token":"mcp-chain-token"}`))
	}))
	t.Cleanup(loginSrv.Close)

	var gotAuth string
	userSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(userSrv.Close)

	content := fmt.Sprintf(`
###

@name login
GET %s

###

@name getUser
@depends login
GET %s
Authorization: Bearer {{request1.response.body.token}}
`, loginSrv.URL, userSrv.URL)

	filePath := writeTestFile(t, content)

	h := &handlers{
		workspace:   "/",
		defaultEnv:  "default",
		version:     "test",
		sessionVars: make(map[string]string),
	}

	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]interface{}{
		"file": filePath,
		"name": "getUser",
	}

	result, err := h.handleRunRequest(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %v", result.Content)
	}
	if gotAuth != "Bearer mcp-chain-token" {
		t.Fatalf("expected getUser to resolve login's response via responseStore, got Authorization=%q", gotAuth)
	}

	text := result.Content[0].(mcp.TextContent).Text
	var chain []cli.ResponseResult
	if err := json.Unmarshal([]byte(text), &chain); err != nil {
		t.Fatalf("expected run_request to return a JSON array for a multi-step chain, got %s (%v)", text, err)
	}
	if len(chain) != 2 {
		t.Fatalf("expected 2 chain results (login + getUser), got %d", len(chain))
	}
	if chain[0].RequestName != "login" || chain[1].RequestName != "getUser" {
		t.Fatalf("expected [login, getUser] execution order, got %+v", chain)
	}
}

func TestResolveSecrets(t *testing.T) {
	mock := &mockSecretResolver{
		secrets: map[string]map[string]string{
			"default": {"apiKey": "secret-123", "dbPass": "pass-456"},
			"dev":     {"apiKey": "dev-secret"},
		},
	}

	runner := cli.NewRunner(&cli.Options{
		Variables:   make(map[string]string),
		Environment: "dev",
	}, "test")
	runner.SetSecretResolver(mock)

	// Test that ResolveSecrets works via the exported method
	// We test indirectly through the runner's variable resolution
	tests := []struct {
		name     string
		input    string
		env      string
		expected string
	}{
		{
			name:     "resolve from specific env",
			input:    "Bearer {{secret:apiKey}}",
			env:      "dev",
			expected: "Bearer dev-secret",
		},
		{
			name:     "fallback to default env",
			input:    "pass: {{secret:dbPass}}",
			env:      "dev",
			expected: "pass: pass-456",
		},
		{
			name:     "resolve from default",
			input:    "key={{secret:apiKey}}",
			env:      "default",
			expected: "key=secret-123",
		},
		{
			name:     "unresolved secret stays as-is",
			input:    "{{secret:unknown}}",
			env:      "default",
			expected: "{{secret:unknown}}",
		},
		{
			name:     "no secret placeholder",
			input:    "plain text",
			env:      "default",
			expected: "plain text",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := cli.NewRunner(&cli.Options{
				Variables:   make(map[string]string),
				Environment: tt.env,
			}, "test")
			r.SetSecretResolver(mock)
			// Use ResolveForTest to exercise the resolve path
			got := r.ResolveForTest(tt.input)
			if got != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, got)
			}
		})
	}
}

// The active environment overrides file-level variables, as in the CLI and app.
func TestHandleRunRequest_EnvironmentOverridesFileVariable(t *testing.T) {
	const httpFile = `
@apiKey = fileValue

@env.default.apiKey = envValue

###

@name getThing
GET {{baseUrl}}/thing?key={{apiKey}}
`
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.URL.Query().Get("key")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	content := "@baseUrl = " + srv.URL + "\n" + httpFile
	filePath := writeTestFile(t, content)

	h := &handlers{
		workspace:   "/",
		defaultEnv:  "default",
		version:     "test",
		sessionVars: make(map[string]string),
	}

	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]interface{}{
		"file": filePath,
		"name": "getThing",
	}

	result, err := h.handleRunRequest(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %v", result.Content)
	}
	if gotKey != "envValue" {
		t.Fatalf("expected the environment to override the file-level variable, got key=%q", gotKey)
	}
}

func TestHandleGuideResource(t *testing.T) {
	h := &handlers{
		workspace:   "/",
		defaultEnv:  "default",
		version:     "test",
		sessionVars: make(map[string]string),
	}

	result, err := h.handleGuideResource(context.Background(), mcp.ReadResourceRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("expected 1 resource content, got %d", len(result))
	}

	text := result[0].(mcp.TextResourceContents).Text
	if !contains(text, "RawRequest") {
		t.Error("guide should mention RawRequest")
	}
	if !contains(text, "list_requests") {
		t.Error("guide should mention list_requests tool")
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && searchString(s, substr)
}

func searchString(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestRunRequestKeepsVariablesInTheirFile(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Query().Get("t"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"a.http": "@token = from-a\n### r\n@name r\nGET " + srv.URL + "?t={{token}}\n\n> {\n  setVar('captured', 'a-only');\n}\n",
		"b.http": "@token = from-b\n### r\n@name r\nGET " + srv.URL + "?t={{token}}\n### c\n@name c\nGET " + srv.URL + "?t={{captured}}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := &handlers{workspace: dir, sessionVars: map[string]string{}}
	run := func(file, name string) string {
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]interface{}{"file": file, "name": name}
		res, err := h.handleRunRequest(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].(mcp.TextContent).Text
	}
	run("a.http", "r")
	run("b.http", "r")
	if out := run("b.http", "c"); !strings.Contains(out, "no value for {{captured}}") {
		t.Errorf("a script variable leaked between files: %s", out)
	}
	if len(got) != 2 || got[0] != "from-a" || got[1] != "from-b" {
		t.Fatalf("sent tokens %v", got)
	}

	h.allowHosts = []string{"api.example.com"}
	if out := run("a.http", "r"); !strings.Contains(out, "--allow-host") || len(got) != 2 {
		t.Errorf("host allowlist not applied: %s", out)
	}
}

func TestRunRequestRedactsSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.Header.Get("X-Token")))
	}))
	defer srv.Close()
	path := writeTestFile(t, "### r\n@name r\nGET "+srv.URL+"\nX-Token: {{secret:k}}\n")
	h := &handlers{workspace: filepath.Dir(path), sessionVars: map[string]string{}, secretResolver: &mockSecretResolver{secrets: map[string]map[string]string{"default": {"k": "hunter22"}}}}
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]interface{}{"name": "r"}
	res, err := h.handleRunRequest(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if out := res.Content[0].(mcp.TextContent).Text; strings.Contains(out, "hunter22") || !strings.Contains(out, `"status": 200`) {
		t.Fatalf("secret leaked or request failed: %s", out)
	}
}

func TestResolveFilePathIsConfined(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "x.http"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skip("symlinks unavailable")
	}
	for _, bad := range []string{"../x.http", filepath.Join(outside, "x.http"), "link/x.http", "notes.txt"} {
		if got, err := ResolveFilePath(dir, bad); err == nil {
			t.Errorf("%s resolved to %s", bad, got)
		}
	}
	if _, err := ResolveFilePath(dir, "new.http"); err != nil {
		t.Error(err)
	}
}

func callRun(t *testing.T, h *handlers, name string) string {
	t.Helper()
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]interface{}{"file": "a.http", "name": name}
	res, err := h.handleRunRequest(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return res.Content[0].(mcp.TextContent).Text
}

func TestBrokenLinkCannotCreateFilesOutside(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "made.http")
	if err := os.Symlink(target, filepath.Join(dir, "a.http")); err != nil {
		t.Skip("symlinks unavailable")
	}
	h := &handlers{workspace: dir, sessionVars: map[string]string{}}
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]interface{}{"file": "a.http", "name": "x", "method": "GET", "url": "https://x.test", "key": "k", "value": "v"}
	for name, call := range map[string]func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error){"create": h.handleCreateRequest, "save": h.handleSaveVariable} {
		if res, err := call(context.Background(), req); err != nil || !res.IsError {
			t.Errorf("%s through a broken link: %v %v", name, res, err)
		}
	}
	if _, err := os.Lstat(target); err == nil {
		t.Error("a file was created outside the workspace")
	}

	// The same boundary holds for whoever skips the path check.
	if err := os.WriteFile(target, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := root.ReadFile("a.http"); err == nil {
		t.Error("os.Root followed a link out of the workspace")
	}
}

func TestRequestsCannotSendFilesFromOutside(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(data))
	}))
	defer srv.Close()
	parent := t.TempDir()
	dir := filepath.Join(parent, "work")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "private.txt")
	content := "### in\n@name in\nPOST " + srv.URL + "\n\n< ./in.txt\n" +
		"### up\n@name up\nPOST " + srv.URL + "\n\n< ../private.txt\n" +
		"### abs\n@name abs\nPOST " + srv.URL + "\n\n< " + outside + "\n" +
		"### ca\n@name ca\n@ca ../private.txt\nPOST " + srv.URL + "\n"
	for path, text := range map[string]string{outside: "top secret", filepath.Join(dir, "in.txt"): "fine", filepath.Join(dir, "a.http"): content} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := &handlers{workspace: dir, sessionVars: map[string]string{}}
	callRun(t, h, "in")
	for _, name := range []string{"up", "abs", "ca"} {
		if out := callRun(t, h, name); !strings.Contains(out, "outside the workspace") {
			t.Errorf("%s: %s", name, out)
		}
	}
	if len(bodies) != 1 || bodies[0] != "fine" {
		t.Errorf("sent %q", bodies)
	}
}

func TestAllowHostCoversProxy(t *testing.T) {
	hits := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer proxy.Close()
	path := writeTestFile(t, "### r\n@name r\n@proxy "+proxy.URL+"\nGET http://api.example.com/\n")
	if err := os.Rename(path, filepath.Join(filepath.Dir(path), "a.http")); err != nil {
		t.Fatal(err)
	}
	h := &handlers{workspace: filepath.Dir(path), sessionVars: map[string]string{}, allowHosts: []string{"api.example.com"}}
	if out := callRun(t, h, "r"); !strings.Contains(out, "--allow-host") || hits != 0 {
		t.Errorf("proxy reached %d times: %s", hits, out)
	}
	h.allowHosts = append(h.allowHosts, "127.0.0.1")
	if out := callRun(t, h, "r"); hits != 1 {
		t.Errorf("an allowed proxy was not used: %s", out)
	}
}

func TestRunKeepsOnlyItsOwnAssignments(t *testing.T) {
	h := &handlers{sessionVars: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		// Another tool call replaces the value while this run is under way.
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]interface{}{"key": "token", "value": "new"}
		_, _ = h.handleSetVariable(context.Background(), req)
	}))
	defer srv.Close()
	path := writeTestFile(t, "### r\n@name r\nGET "+srv.URL+"/{{token}}\n\n> {\n  setVar('seen', 'yes');\n}\n")
	if err := os.Rename(path, filepath.Join(filepath.Dir(path), "a.http")); err != nil {
		t.Fatal(err)
	}
	h.workspace = filepath.Dir(path)
	file, err := ResolveFilePath(h.workspace, "a.http")
	if err != nil {
		t.Fatal(err)
	}
	h.scriptVars = map[string]map[string]string{file: {"token": "old"}}
	callRun(t, h, "r")
	if vars := h.scriptVars[file]; len(vars) != 1 || vars["seen"] != "yes" {
		t.Errorf("kept %v", vars)
	}
}
