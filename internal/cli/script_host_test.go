package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScriptsShareCodeWithRequire(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.Header.Get("X-Signature")))
	}))
	defer server.Close()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lib/signing.js": "const { prefix } = require('./config');\nlet loads = (globalThis.__loads || 0) + 1; globalThis.__loads = loads;\nmodule.exports = { sign: (s) => prefix + crypto.sha256(s).slice(0, 8), loads: () => loads };\n",
		"lib/config.js":  "exports.prefix = 'sig-';\n",
		"lib/data.json":  `{"tenant": "acme"}`,
		"lib/loop-a.js":  "require('./loop-b');\n",
		"lib/loop-b.js":  "require('./loop-a');\n",
		"api/a.http":     "GET " + server.URL + "\n\n< {\n  const { sign, loads } = require('../lib/signing.js');\n  const again = require('../lib/signing');\n  setHeader('X-Signature', sign('hello') + ':' + require('../lib/data.json').tenant + ':' + again.loads());\n}\n\n###\nGET " + server.URL + "\n\n< {\n  require('../lib/loop-a');\n}\n\n###\nGET " + server.URL + "\n\n< {\n  require('fs');\n}\n\n###\nGET " + server.URL + "\n\n< {\n  require('../lib/missing.js');\n}\n",
	})
	file := filepath.Join(dir, "api", "a.http")
	content, _ := os.ReadFile(file)
	results, _ := runText(t, string(content), &Options{File: file})

	if got := results[0].Body; got != "sig-2cf24dba:acme:1" {
		t.Errorf("body = %q (assertions %+v)", got, results[0].Assertions)
	}
	for i, want := range map[int]string{1: "circular", 2: "start the path with ./", 3: "cannot read"} {
		r := results[i]
		if !r.Failed() || len(r.Assertions) == 0 || !strings.Contains(r.Assertions[0].Message, want) {
			t.Errorf("request %d: want a script error containing %q, got %+v", i+1, want, r.Assertions)
		}
	}
}

func TestRequireHonoursFileRestrictions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"secret.js": "module.exports = 1;"})

	parsed := ParseHttpFile("GET " + server.URL + "\n\n< {\n  require('./secret.js');\n}\n")
	runner := NewRunner(&Options{File: filepath.Join(dir, "a.http")}, "test")
	in := runner.transport
	in.Options.ReadFile = func(string) ([]byte, error) { return nil, os.ErrPermission }
	runner.SetTransport(in)
	results, _ := RunSelected(parsed, runner, nil)
	if !results[0].Failed() {
		t.Error("a restricted host must not load the module")
	}
}

func TestScriptsCanSendTheirOwnRequests(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Type")+" "+string(body)+" "+r.Header.Get("Cookie"))
		switch r.URL.Path {
		case "/token":
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "s1", Path: "/"})
			_, _ = w.Write([]byte(`{"token":"t-9"}`))
		case "/fail":
			w.WriteHeader(500)
		default:
			_, _ = w.Write([]byte(r.Header.Get("Authorization")))
		}
	}))
	defer server.Close()

	content := "@base = " + server.URL + "\n\nGET {{base}}/data\n\n< {\n" +
		"  const res = sendRequest({ url: '{{base}}/token', body: { user: 'a' } });\n" +
		"  assert(res.status === 200, 'token status');\n" +
		"  setHeader('Authorization', 'Bearer ' + res.json.token);\n" +
		"  const bad = sendRequest('{{base}}/fail');\n" +
		"  assert(bad.status === 500, 'a 500 is a response, not an exception');\n" +
		"  let threw = false;\n  try { sendRequest({ url: '{{nowhere}}/x' }); } catch (e) { threw = true; }\n" +
		"  assert(threw, 'an unresolved URL throws');\n}\n"
	results, _ := runText(t, content, nil)
	r := results[0]
	if r.Failed() || r.Body != "Bearer t-9" || len(r.Assertions) != 3 {
		t.Fatalf("body=%q assertions=%+v error=%q", r.Body, r.Assertions, r.Error)
	}
	if len(seen) != 3 || seen[0] != `POST /token application/json {"user":"a"} ` {
		t.Errorf("seen = %q", seen)
	}
	if !strings.HasSuffix(seen[2], "sid=s1") {
		t.Errorf("the run's cookie jar should be shared: %q", seen[2])
	}
}

// A .json module is data. It must be parsed, not run as JavaScript.
func TestRequireParsesJSONAsData(t *testing.T) {
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Result")
	}))
	defer server.Close()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"proto.json":  `{"__proto__": {"polluted": true}, "ok": 1}`,
		"sloppy.json": `{ok: 1,}`,
		"code.json":   `(function(){ globalThis.ran = true; return {} })()`,
	})
	script := `
  const p = require('./proto.json');
  let sloppy = 'accepted', code = 'accepted';
  try { require('./sloppy.json'); } catch (e) { sloppy = 'refused'; }
  try { require('./code.json'); } catch (e) { code = 'refused'; }
  setHeader('X-Result', [Object.keys(p).sort().join('+'), String(p.polluted), sloppy, code, String(globalThis.ran)].join(','));
`
	results, _ := runText(t, "GET "+server.URL+"\n\n< {"+script+"}\n", &Options{File: filepath.Join(dir, "a.http")})
	if results[0].Error != "" {
		t.Fatal(results[0].Error)
	}
	if got != "__proto__+ok,undefined,refused,refused,undefined" {
		t.Errorf("got %q", got)
	}
}
