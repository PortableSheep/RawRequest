package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEvalCondition(t *testing.T) {
	resp := &responseFacts{
		status: 201, timeMs: 42, size: 1500,
		headers: map[string]string{"content-type": "application/json; charset=utf-8"},
		body:    `{"state":"done","count":10,"items":[{"id":"a1","tags":["x"]}],"ok":true,"none":null,"big":12345678901234567890}`,
	}
	for text, want := range map[string]bool{
		"status == 201":                     true,
		"status != 201":                     false,
		"status >= 200":                     true,
		"status < 300":                      true,
		"status == 201.0":                   true, // numbers compare as numbers
		"time < 1000":                       true,
		"size > 1024":                       true,
		"header Content-Type contains json": true,
		"header content-type matches ^application/": true,
		"headers.X-Missing exists":                  false,
		"header X-Missing not exists":               true,
		"body contains done":                        true,
		"body not contains error":                   true,
		`body.state == "done"`:                      true,
		"body.state == done":                        true,
		"body.state == 'pending'":                   false,
		"body.count > 9":                            true,
		"body.count == 10":                          true,
		"$.items[0].id == a1":                       true,
		"body.items[0].tags[0] == x":                true,
		"json.items.0.id matches ^a\\d$":            true,
		"body.ok == true":                           true,
		"body.missing exists":                       false,
		"body.missing not exists":                   true,
		"body.missing == 1":                         false,
		"body.missing != 1":                         false, // nothing there is not "different", it is absent
		"body.big == 12345678901234567890":          true,
		"body.state not == pending":                 true,
	} {
		got, err := evalCondition(text, resp)
		if err != nil {
			t.Errorf("%s: %v", text, err)
		} else if got != want {
			t.Errorf("%s = %v, want %v", text, got, want)
		}
	}
	for _, text := range []string{"", "status", "status ==", "status is 200", "body matches [", "body exists now"} {
		if _, err := evalCondition(text, resp); err == nil {
			t.Errorf("%q should be rejected", text)
		}
	}
	// Without a response the subject is plain text (@if).
	for text, want := range map[string]bool{
		"prod != prod": false, "staging != prod": true, `"two words" == two words`: true,
		"{{unset}} exists": false, "{{unset}} not exists": true, "{{unset}} == x": false, "5 > 10": false, "10 > 5": true,
	} {
		if got, err := evalCondition(text, nil); err != nil || got != want {
			t.Errorf("@if %s = %v (%v), want %v", text, got, err, want)
		}
	}
}

func TestParseRetry(t *testing.T) {
	for text, want := range map[string]struct {
		n int
		d time.Duration
	}{
		"": {0, 0}, "3": {3, time.Second}, "5 2s": {5, 2 * time.Second}, "2 250ms": {2, 250 * time.Millisecond},
		"2 100": {2, 100 * time.Millisecond}, "x": {0, 0}, "-1": {0, 0}, "9999 1ms": {maxRetries, time.Millisecond},
	} {
		if n, d := parseRetry(text); n != want.n || d != want.d {
			t.Errorf("parseRetry(%q) = %d, %s", text, n, d)
		}
	}
}

func runText(t *testing.T, content string, opts *Options) ([]ResponseResult, *Runner) {
	t.Helper()
	if opts == nil {
		opts = &Options{}
	}
	parsed := ParseHttpFile(content)
	for _, d := range parsed.Diagnostics {
		if d.Severity == SeverityError {
			t.Fatalf("the test file has an error on line %d: %s", d.Line, d.Message)
		}
	}
	runner := NewRunner(opts, "test")
	runner.LoadFile(parsed)
	results, err := RunSelected(parsed, runner, nil)
	if err != nil {
		t.Fatal(err)
	}
	return results, runner
}

func TestRetryPollsUntilExpectationsPass(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state := "pending"
		if calls.Add(1) >= 3 {
			state = "done"
		}
		fmt.Fprintf(w, `{"state":%q}`, state)
	}))
	defer server.Close()

	results, _ := runText(t, "@name job\n@retry 5 1ms\n@expect status == 200\n@expect body.state == done\nGET "+server.URL+"\n", nil)
	got := results[0]
	if calls.Load() != 3 {
		t.Errorf("sent %d times, want 3", calls.Load())
	}
	if got.Failed() || len(got.Assertions) != 2 {
		t.Errorf("should end passing with the last attempt's two checks: %+v", got.Assertions)
	}
	if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "Sent 3 times") {
		t.Errorf("warnings = %v", got.Warnings)
	}
}

func TestRetryGivesUpAndReportsTheLastFailure(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(503)
	}))
	defer server.Close()

	results, _ := runText(t, "@retry 2 1ms\nGET "+server.URL+"\n", nil)
	if calls.Load() != 3 {
		t.Errorf("sent %d times, want the first try plus 2", calls.Load())
	}
	if !results[0].Failed() || results[0].Status != 503 {
		t.Errorf("%+v", results[0])
	}
}

func TestRetryStopsWhenCancelled(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(500)
	}))
	defer server.Close()

	parsed := ParseHttpFile("@retry 50 10s\nGET " + server.URL + "\n")
	runner := NewRunner(&Options{}, "test")
	ctx, cancel := context.WithCancel(context.Background())
	runner.SetContext(ctx)
	time.AfterFunc(100*time.Millisecond, cancel)
	done := make(chan struct{})
	go func() {
		_, _ = RunSelected(parsed, runner, nil)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a cancelled run must not wait out its retries")
	}
	if calls.Load() != 1 {
		t.Errorf("sent %d times", calls.Load())
	}
}

func TestIfAndSkipDoNotSendOrFail(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer server.Close()

	content := "@target = prod\n\n" +
		"### a\n@name a\n@if {{target}} != prod\nDELETE " + server.URL + "/a\n\n" +
		"### b\n@name b\n@skip\nGET " + server.URL + "/b\n\n" +
		"### c\n@name c\n@if {{target}} == prod\nGET " + server.URL + "/c\n\n" +
		"### d\n@name d\n@if {{nothing}} exists\nGET " + server.URL + "/d\n"
	results, _ := runText(t, content, nil)
	if calls.Load() != 1 {
		t.Errorf("sent %d requests, want only c", calls.Load())
	}
	for i, wantSkipped := range []bool{true, true, false, true} {
		r := results[i]
		if r.Skipped != wantSkipped || r.Failed() {
			t.Errorf("%s: skipped=%v failed=%v error=%q", r.RequestName, r.Skipped, r.Failed(), r.Error)
		}
	}
}

func TestExpectFailureFailsTheRunAndShowsWhatWasThere(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"total":3}`))
	}))
	defer server.Close()

	results, _ := runText(t, "@name first\n@expect body.total == 4\n@expect status == 200\nGET "+server.URL+"\n\n###\n@name second\n@depends first\nGET "+server.URL+"\n", nil)
	first := results[0]
	if !first.Failed() || first.FailedAssertions() != 1 {
		t.Fatalf("%+v", first.Assertions)
	}
	if msg := first.Assertions[0].Message; !strings.Contains(msg, "was 3") {
		t.Errorf("message should say what was found: %q", msg)
	}
	if !results[1].Skipped {
		t.Error("a request depending on a failed check must not run")
	}
}

func TestSaveWritesTheBodyBesideTheFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G', 0, 1, 2})
	}))
	defer server.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "a.http")

	results, _ := runText(t, "@out = img\n@save ./{{out}}/logo.png\nGET "+server.URL+"\n", &Options{File: file})
	if len(results[0].Warnings) != 0 {
		t.Fatalf("warnings: %v", results[0].Warnings)
	}
	data, err := os.ReadFile(filepath.Join(dir, "img", "logo.png"))
	if err != nil || len(data) != 7 || data[0] != 0x89 {
		t.Errorf("saved %v, %v", data, err)
	}
}

func TestSaveIsRefusedWhereFilesAreRestricted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	dir := t.TempDir()
	parsed := ParseHttpFile("@save ./x.txt\nGET " + server.URL + "\n")
	runner := NewRunner(&Options{File: filepath.Join(dir, "a.http")}, "test")
	in := runner.transport
	in.Options.ReadFile = func(string) ([]byte, error) { return nil, os.ErrPermission }
	runner.SetTransport(in)
	results, _ := RunSelected(parsed, runner, nil)
	if len(results[0].Warnings) != 1 || !strings.Contains(results[0].Warnings[0], "not available") {
		t.Errorf("warnings = %v", results[0].Warnings)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.txt")); err == nil {
		t.Error("nothing may be written")
	}
}

func TestDelayWaitsBeforeSending(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	start := time.Now()
	runText(t, "@delay 120ms\nGET "+server.URL+"\n", nil)
	if time.Since(start) < 120*time.Millisecond {
		t.Error("the request went out too early")
	}
}

func TestOpenAPIDirectiveChecksTheResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/pets/1" {
			_, _ = w.Write([]byte(`{"id":1,"name":"Rex"}`))
		} else {
			_, _ = w.Write([]byte(`{"id":"two"}`))
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"openapi.yaml": `openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /pets/{id}:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                required: [id, name]
                properties:
                  id: {type: integer}
                  name: {type: string}
`})
	content := "@openapi ./openapi.yaml\nGET " + server.URL + "/pets/1\n\n###\n@openapi ./openapi.yaml\nGET " + server.URL + "/pets/2\n\n###\n@openapi ./missing.yaml\nGET " + server.URL + "/pets/1\n"
	results, _ := runText(t, content, &Options{File: filepath.Join(dir, "a.http")})
	if results[0].Failed() || len(results[0].Assertions) != 1 {
		t.Errorf("a matching response should pass with one check: %+v", results[0].Assertions)
	}
	if !results[1].Failed() || results[1].FailedAssertions() < 2 {
		t.Errorf("wrong type and missing field should both be reported: %+v", results[1].Assertions)
	}
	if !results[2].Failed() {
		t.Error("a document that cannot be read must fail the request, not pass silently")
	}
}

func TestFlowDirectivesRejectTrailingComments(t *testing.T) {
	for _, line := range []string{"@if {{a}} == b # why", "@retry 5 2s # why", "@retry 5 2s extra", "@save ./out.json # why", "@delay 1s #"} {
		parsed := ParseHttpFile("@a = b\n" + line + "\nGET https://example.com\n")
		found := false
		for _, d := range parsed.Diagnostics {
			found = found || d.Line == 2 && d.Severity == SeverityError
		}
		if !found {
			t.Errorf("%q should be reported: %+v", line, parsed.Diagnostics)
		}
	}
	if d := ParseHttpFile("@expect body.tag == #1\nGET https://example.com/a#b\n").Diagnostics; len(d) != 0 {
		t.Errorf("a # inside a value is fine: %+v", d)
	}
}

// @save paths can contain values from a response, and request files are
// shared, so nothing may be written outside the workspace.
func TestSaveStaysInsideTheWorkspace(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"../../escaped.txt"}`))
	}))
	defer server.Close()
	root := t.TempDir()
	dir := filepath.Join(root, "ws", "api")
	outsideDir := filepath.Join(root, "elsewhere")
	for _, d := range []string{dir, outsideDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "a.http")
	linked := os.Symlink(outsideDir, filepath.Join(dir, "link")) == nil

	content := "@name first\nGET " + server.URL + "\n\n###\n@depends first\n@save ./{{first.response.body.name}}\nGET " + server.URL +
		"\n\n###\n@save " + filepath.Join(outsideDir, "abs.txt") + "\nGET " + server.URL +
		"\n\n###\n@save ./link/through-link.txt\nGET " + server.URL +
		"\n\n###\n@save ../shared/ok.json\nGET " + server.URL + "\n"

	// Without a workspace, only the file's own folder is allowed.
	results, _ := runText(t, content, &Options{File: file})
	for i, r := range results[1:] {
		if len(r.Warnings) == 0 || !strings.Contains(strings.Join(r.Warnings, " "), "must be inside") {
			t.Errorf("request %d should have been refused: %v", i+2, r.Warnings)
		}
	}
	for _, p := range []string{filepath.Join(root, "ws", "escaped.txt"), filepath.Join(root, "escaped.txt"), filepath.Join(outsideDir, "abs.txt"), filepath.Join(outsideDir, "through-link.txt"), filepath.Join(root, "ws", "shared", "ok.json")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s was written", p)
		}
	}
	if !linked {
		t.Log("symlinks are not available here; the link case only checked the refusal message")
	}

	// With the workspace as the root, a sibling folder inside it is fine.
	parsed := ParseHttpFile(content)
	runner := NewRunner(&Options{File: file}, "test")
	runner.LoadFile(parsed)
	runner.UseWorkspace(filepath.Join(root, "ws"), nil)
	if _, err := RunRequests(parsed.Requests, runner, []int{4}, nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "ws", "shared", "ok.json")); err != nil || !strings.Contains(string(data), "escaped") {
		t.Errorf("a path inside the workspace should be written: %v", err)
	}
}
