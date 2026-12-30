package cli

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type fixedSecret string

func (s fixedSecret) GetSecret(string, string) (string, error) { return string(s), nil }

// runCLI runs the command line in a folder with the given files.
func runCLI(t *testing.T, files map[string]string, args ...string) (code int, stdout string, dir string) {
	t.Helper()
	dir = t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = write
	done := make(chan string)
	go func() { data, _ := io.ReadAll(read); done <- string(data) }()
	opts := Parse(append([]string{"rawrequest"}, args...))
	opts.SecretResolver = fixedSecret("s3cr3t-value")
	code = Run(opts, "test")
	os.Stdout = old
	write.Close()
	return code, <-done, dir
}

func echoServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(500)
		}
		fmt.Fprintf(w, "%s %s", r.URL.RequestURI(), r.Header.Get("X-Key"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRunFolderWithDataAndReports(t *testing.T) {
	srv := echoServer(t)
	files := map[string]string{
		"tests/a.http":             "### ok\n@name ok\nGET " + srv.URL + "/u/{{user}}?k={{secret:key}}\nX-Key: {{secret:key}}\n\n> {\n  assert(response.status === 200, 'is <200>');\n  assert('{{user}}' !== 'x' && response.body.indexOf('bob') < 0, 'not bob');\n}\n",
		"tests/sub/b.rest":         "### bad\n@name bad\nGET " + srv.URL + "/fail\n\n### next\n@name next\n@depends bad\nGET " + srv.URL + "/n\n",
		"tests/.git/x.http":        "GET http://127.0.0.1:1/never",
		"tests/a.responses/x.http": "GET http://127.0.0.1:1/never",
		"tests/empty.http":         "# nothing\n",
		"rows.csv":                 "\ufeffuser,n\nann,1\nbob,2\n",
	}
	code, out, dir := runCLI(t, files, "run", "--data", "rows.csv", "tests", "--report-junit", "out/r.xml", "--report-html", "out/r.html")
	if code != 1 || !strings.Contains(out, "6 requests: 1 passed, 3 failed, 2 skipped. Assertions: 3 passed, 1 failed") {
		t.Fatalf("code %d, output:\n%s", code, out)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "out/r.xml"))
	var report junitSuites
	if err := xml.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if report.Tests != 10 || report.Failures != 3 || report.Skipped != 2 || len(report.Suites) != 4 {
		t.Errorf("junit: %+v", report)
	}
	html, _ := os.ReadFile(filepath.Join(dir, "out/r.html"))
	if !strings.Contains(string(html), "is &lt;200&gt;") || !strings.Contains(string(html), "/u/ann") {
		t.Errorf("html: %s", html)
	}
	for name, content := range map[string]string{"xml": string(data), "html": string(html)} {
		if strings.Contains(content, "s3cr3t") {
			t.Errorf("the %s report contains a secret", name)
		}
	}
}

func TestRunJSONShapes(t *testing.T) {
	srv := echoServer(t)
	files := map[string]string{"a.http": "### one\n@name one\nGET " + srv.URL + "/{{v}}\n", "rows.json": `[{"v": 1.0}, {"v": {"a": 1}}]`}
	_, out, _ := runCLI(t, files, "run", "a.http", "-o", "json", "-V", "v=x")
	var single ResponseResult
	if err := json.Unmarshal([]byte(out), &single); err != nil || single.Body != "/x " {
		t.Errorf("single: %v %s", err, out)
	}
	_, out, _ = runCLI(t, files, "run", "a.http", "-o", "json", "--data", "rows.json")
	var many []fileRun
	if err := json.Unmarshal([]byte(out), &many); err != nil || len(many) != 2 || many[0].Results[0].Body != "/1.0 " || many[1].Iteration != 2 {
		t.Errorf("iterations: %v %s", err, out)
	}
}

func TestRunBailStopsEverything(t *testing.T) {
	srv := echoServer(t)
	files := map[string]string{"a.http": "### a\nGET " + srv.URL + "/fail\n\n### b\nGET " + srv.URL + "/b\n", "b.http": "GET " + srv.URL + "/c\n"}
	code, out, _ := runCLI(t, files, "run", "a.http", "b.http", "--bail", "--iterations", "3")
	if code != 1 || !strings.Contains(out, "1 requests: 0 passed, 1 failed") {
		t.Errorf("code %d: %s", code, out)
	}
}

func TestCommandLineMistakes(t *testing.T) {
	files := map[string]string{"a.http": "GET http://x\n", "empty/readme.txt": "", "bad.csv": "a,b\n1\n", "none.csv": "a\n"}
	for _, args := range [][]string{
		{"nonsense"}, {"run"}, {"run", "missing.http"}, {"run", "empty"}, {"run", "a.http", "--nope"}, {"run", "a.http", "-o", "yaml"},
		{"run", "a.http", "-n", "other"}, {"run", "a.http", "--data", "bad.csv"}, {"run", "a.http", "--data", "none.csv"}, {"list", "a.http", "b.http"}, {"import", "a.http"},
	} {
		if code, _, _ := runCLI(t, files, args...); code == 0 {
			t.Errorf("%v succeeded", args)
		}
	}
	if Parse([]string{"app", "-psn_0_123"}) != nil || Parse([]string{"app"}) != nil {
		t.Error("launching from Finder should open the window")
	}
}

func TestImportCommand(t *testing.T) {
	files := map[string]string{"c.json": `{"info": {"name": "Shop"}, "item": [{"name": "A", "request": "https://a.test"}]}`}
	code, out, dir := runCLI(t, files, "import", "c.json", "--dir", "api")
	if code != 0 || !strings.Contains(out, "Shop.http: 1 requests") {
		t.Fatalf("code %d: %s", code, out)
	}
	files["api/Shop.http"] = "mine"
	if code, _, dir = runCLI(t, files, "import", "c.json", "--dir", "api"); code == 0 {
		t.Error("an existing file was replaced")
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "api/Shop.http")); string(data) != "mine" {
		t.Errorf("file now %q", data)
	}
	if code, _, dir = runCLI(t, files, "import", "--force", "c.json", "--dir", "api"); code != 0 {
		t.Error("--force did not replace the file")
	}
	if info, err := os.Stat(filepath.Join(dir, "api/Shop.http")); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("imported file: %v %v", info, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "api/.rawrequest-*")); len(left) != 0 {
		t.Errorf("left behind %v", left)
	}
}

func TestImportRefusesNameClashesBeforeWriting(t *testing.T) {
	collection := func(name string) string {
		return `{"info": {"name": "` + name + `"}, "item": [{"name": "A", "request": "https://a.test"}]}`
	}
	files := map[string]string{"first.json": collection("Other"), "a.json": collection("Shop"), "b.json": collection("shop")}
	for _, extra := range [][]string{nil, {"--force"}} {
		code, _, dir := runCLI(t, files, append([]string{"import", "first.json", "a.json", "b.json", "--dir", "api"}, extra...)...)
		if _, err := os.Stat(filepath.Join(dir, "api")); code == 0 || err == nil {
			t.Errorf("%v: code %d, folder error %v", extra, code, err)
		}
	}
}

func TestReportsHideSecretsInAssertionsAndRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/from" {
			http.Redirect(w, r, "/to", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, r.Header.Get("X-Key"))
	}))
	defer srv.Close()
	files := map[string]string{"a.http": "### r\n@name r\nGET " + srv.URL + "/from?k={{secret:key}}\nX-Key: {{secret:key}}\n\n> {\n  assert(false, 'got ' + response.body);\n}\n"}
	_, out, dir := runCLI(t, files, "run", "a.http", "-o", "json", "--report-junit", "r.xml", "--report-html", "r.html")
	for _, name := range []string{"r.xml", "r.html"} {
		data, _ := os.ReadFile(filepath.Join(dir, name))
		if !strings.Contains(string(data), "got ") || strings.Contains(string(data), "s3cr3t") {
			t.Errorf("%s: %s", name, data)
		}
	}
	var result ResponseResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Redirects) != 1 || strings.Contains(result.Redirects[0].URL, "s3cr3t") {
		t.Errorf("%v %+v", err, result.Redirects)
	}
}

func TestFileErrorsAreNotCountedAsRequests(t *testing.T) {
	runs := []fileRun{{File: "a.http", Error: "@depends loop"}, {File: "b.http", Results: []ResponseResult{{Status: 200}}}}
	if got := count(runs); got.Failed != 0 || got.Errors != 1 || got.Requests != got.Passed+got.Failed+got.Skipped {
		t.Errorf("%+v", got)
	}
	html, err := htmlReport(runs)
	if err != nil || strings.Contains(string(html), "All passed") || !strings.Contains(string(html), "File errors: 1") {
		t.Errorf("%v %s", err, html)
	}
}
